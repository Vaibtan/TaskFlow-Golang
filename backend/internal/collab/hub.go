package collab

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/relay"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// wsConn is the slice of *websocket.Conn the gateway uses. The seam keeps
// the backpressure contract unit-testable without a live socket.
type wsConn interface {
	Read(ctx context.Context) (websocket.MessageType, []byte, error)
	Write(ctx context.Context, typ websocket.MessageType, p []byte) error
	Close(code websocket.StatusCode, reason string) error
	CloseNow() error
}

// conn is one WebSocket connection with a bounded outbound queue. The
// reader goroutine handles client frames; writeLoop drains send to the
// socket. enqueue is non-blocking so a slow client never blocks fanout.
type conn struct {
	ws   wsConn
	id   string
	send chan []byte

	mu        sync.Mutex
	subs      map[string]struct{}
	docSubs   map[string]struct{}
	closeOnce sync.Once
	done      chan struct{}
}

func newConn(ws wsConn, queue int) *conn {
	return &conn{
		ws:      ws,
		id:      uuid.NewString(),
		send:    make(chan []byte, queue),
		subs:    make(map[string]struct{}),
		docSubs: make(map[string]struct{}),
		done:    make(chan struct{}),
	}
}

func (c *conn) enqueue(b []byte) bool {
	select {
	case c.send <- b:
		return true
	case <-c.done:
		return false
	default:
		return false
	}
}

func (c *conn) writeLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case b := <-c.send:
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(writeCtx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

// closeWithBackpressure disconnects a client that fell behind its queue.
// Missed durable events are recoverable via replay on reconnect.
func (c *conn) closeWithBackpressure() {
	c.closeOnce.Do(func() {
		close(c.done)
		_ = c.ws.Close(websocket.StatusPolicyViolation, CodeBackpressure)
	})
}

func (c *conn) track(projectID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.subs[projectID] = struct{}{}
}

func (c *conn) untrack(projectID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.subs, projectID)
}

func (c *conn) trackedProjects() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.subs))
	for id := range c.subs {
		ids = append(ids, id)
	}
	return ids
}

func (c *conn) trackDoc(taskID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.docSubs[taskID] = struct{}{}
}

func (c *conn) untrackDoc(taskID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.docSubs, taskID)
}

func (c *conn) isTrackingDoc(taskID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.docSubs[taskID]
	return ok
}

func (c *conn) trackedDocs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	ids := make([]string, 0, len(c.docSubs))
	for id := range c.docSubs {
		ids = append(ids, id)
	}
	return ids
}

// hub fans relayed bus events out to locally-subscribed connections. One
// bus subscription per project is shared by every local subscriber.
type hub struct {
	bus redisbus.Bus
	log *slog.Logger

	mu      sync.Mutex
	fanouts map[string]*fanout
}

type fanout struct {
	projectID string
	sub       redisbus.Subscription
	cancel    context.CancelFunc
	conns     map[*conn]struct{}
}

const subscribeTimeout = 5 * time.Second

func newHub(bus redisbus.Bus, log *slog.Logger) *hub {
	return &hub{bus: bus, log: log, fanouts: make(map[string]*fanout)}
}

func (h *hub) subscribe(ctx context.Context, projectID string, c *conn) error {
	pid, err := uuid.Parse(projectID)
	if err != nil {
		return NewProtocolError(CodeNotFound, "unknown project")
	}

	h.mu.Lock()
	f := h.fanouts[projectID]
	if f != nil {
		f.conns[c] = struct{}{}
		c.track(projectID)
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()

	subCtx, cancelSubscribe := context.WithTimeout(ctx, subscribeTimeout)
	sub, err := h.bus.Subscribe(subCtx, relay.Channel(events.AggregateProject, pid))
	cancelSubscribe()
	if err != nil {
		return NewProtocolError(CodeInternalError, "could not subscribe to project stream")
	}

	pumpCtx, cancelPump := context.WithCancel(context.Background())
	f = &fanout{
		projectID: projectID,
		sub:       sub,
		cancel:    cancelPump,
		conns:     make(map[*conn]struct{}),
	}

	h.mu.Lock()
	if existing := h.fanouts[projectID]; existing != nil {
		existing.conns[c] = struct{}{}
		c.track(projectID)
		h.mu.Unlock()
		cancelPump()
		_ = sub.Close()
		return nil
	}
	h.fanouts[projectID] = f
	f.conns[c] = struct{}{}
	c.track(projectID)
	h.mu.Unlock()

	go h.pump(pumpCtx, f)
	return nil
}

func (h *hub) unsubscribe(projectID string, c *conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.detachLocked(projectID, c)
	c.untrack(projectID)
}

func (h *hub) removeAll(c *conn) {
	for _, projectID := range c.trackedProjects() {
		h.mu.Lock()
		h.detachLocked(projectID, c)
		h.mu.Unlock()
		c.untrack(projectID)
	}
}

// detachLocked removes c from a project fanout and tears the fanout down
// once it has no local subscribers. Caller holds h.mu.
func (h *hub) detachLocked(projectID string, c *conn) {
	f := h.fanouts[projectID]
	if f == nil {
		return
	}
	delete(f.conns, c)
	if len(f.conns) == 0 {
		f.cancel()
		_ = f.sub.Close()
		delete(h.fanouts, projectID)
	}
}

func (h *hub) pump(ctx context.Context, f *fanout) {
	for {
		select {
		case <-ctx.Done():
			return
		case raw, ok := <-f.sub.C():
			if !ok {
				return
			}
			encoded, err := json.Marshal(eventOutbound(f.projectID, raw))
			if err != nil {
				continue
			}

			h.mu.Lock()
			targets := make([]*conn, 0, len(f.conns))
			for c := range f.conns {
				targets = append(targets, c)
			}
			h.mu.Unlock()

			for _, c := range targets {
				if !c.enqueue(encoded) {
					c.closeWithBackpressure()
				}
			}
		}
	}
}
