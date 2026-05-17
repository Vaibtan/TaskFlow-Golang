package collab

import (
	"context"
	"log/slog"
	"sync"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
)

// docChannel is the Redis pub/sub channel a task's persisted document
// updates fan out on (decision #61: the gateway publishes here directly
// after persisting, and also consumes it for cross-gateway delivery).
func docChannel(taskID uuid.UUID) string {
	return "doc." + taskID.String()
}

// presenceChannel carries ephemeral presence/cursor/typing frames for a
// task. It is deliberately a distinct channel from docChannel (#61):
// durable document traffic and never-persisted ephemeral traffic stay
// operationally separable even though one fanout serves both.
func presenceChannel(taskID uuid.UUID) string {
	return "presence." + taskID.String()
}

// docHub fans persisted document updates out to locally-subscribed
// connections. One bus subscription per task is shared by every local
// subscriber, mirroring the project event hub. Frames published to the
// channel are already-encoded doc.update outbound bytes, so the pump
// forwards them verbatim.
type docHub struct {
	bus redisbus.Bus
	log *slog.Logger

	mu      sync.Mutex
	fanouts map[string]*docFanout
}

type docFanout struct {
	taskID string
	subs   []redisbus.Subscription
	cancel context.CancelFunc
	conns  map[*conn]struct{}
}

func newDocHub(bus redisbus.Bus, log *slog.Logger) *docHub {
	return &docHub{bus: bus, log: log, fanouts: make(map[string]*docFanout)}
}

// subscribe attaches c to the task's update fanout, lazily creating the
// shared bus subscription. It returns once the subscription is live so a
// subsequent publish is guaranteed to be delivered.
func (h *docHub) subscribe(ctx context.Context, taskID uuid.UUID, c *conn) error {
	key := taskID.String()

	h.mu.Lock()
	if f := h.fanouts[key]; f != nil {
		f.conns[c] = struct{}{}
		c.trackDoc(key)
		h.mu.Unlock()
		return nil
	}
	h.mu.Unlock()

	subCtx, cancelSubscribe := context.WithTimeout(ctx, subscribeTimeout)
	channels := []string{docChannel(taskID), presenceChannel(taskID)}
	subs := make([]redisbus.Subscription, 0, len(channels))
	for _, ch := range channels {
		sub, err := h.bus.Subscribe(subCtx, ch)
		if err != nil {
			for _, s := range subs {
				_ = s.Close()
			}
			cancelSubscribe()
			return NewProtocolError(CodeInternalError, "could not subscribe to document stream")
		}
		subs = append(subs, sub)
	}
	cancelSubscribe()

	pumpCtx, cancelPump := context.WithCancel(context.Background())
	f := &docFanout{
		taskID: key,
		subs:   subs,
		cancel: cancelPump,
		conns:  make(map[*conn]struct{}),
	}

	h.mu.Lock()
	if existing := h.fanouts[key]; existing != nil {
		existing.conns[c] = struct{}{}
		c.trackDoc(key)
		h.mu.Unlock()
		cancelPump()
		for _, s := range subs {
			_ = s.Close()
		}
		return nil
	}
	h.fanouts[key] = f
	f.conns[c] = struct{}{}
	c.trackDoc(key)
	h.mu.Unlock()

	for _, s := range subs {
		go h.pump(pumpCtx, f, s)
	}
	return nil
}

func (h *docHub) unsubscribe(taskID string, c *conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.detachLocked(taskID, c)
	c.untrackDoc(taskID)
}

func (h *docHub) removeAll(c *conn) {
	for _, taskID := range c.trackedDocs() {
		h.mu.Lock()
		h.detachLocked(taskID, c)
		h.mu.Unlock()
		c.untrackDoc(taskID)
	}
}

// detachLocked removes c from a task fanout and tears the fanout down
// once it has no local subscribers. Caller holds h.mu.
func (h *docHub) detachLocked(taskID string, c *conn) {
	f := h.fanouts[taskID]
	if f == nil {
		return
	}
	delete(f.conns, c)
	if len(f.conns) == 0 {
		f.cancel()
		for _, s := range f.subs {
			_ = s.Close()
		}
		delete(h.fanouts, taskID)
	}
}

func (h *docHub) pump(ctx context.Context, f *docFanout, sub redisbus.Subscription) {
	for {
		select {
		case <-ctx.Done():
			return
		case raw, ok := <-sub.C():
			if !ok {
				return
			}
			h.mu.Lock()
			targets := make([]*conn, 0, len(f.conns))
			for c := range f.conns {
				targets = append(targets, c)
			}
			h.mu.Unlock()

			for _, c := range targets {
				if !c.enqueue(raw) {
					c.closeWithBackpressure()
				}
			}
		}
	}
}
