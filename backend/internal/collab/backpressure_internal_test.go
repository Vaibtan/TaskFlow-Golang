package collab

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/relay"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// blockingWS is a wsConn whose Write blocks forever, modelling a client
// that has stopped reading. It records the Close code/reason.
type blockingWS struct {
	mu          sync.Mutex
	closeCode   websocket.StatusCode
	closeReason string
	closed      chan struct{}
}

func newBlockingWS() *blockingWS {
	return &blockingWS{closed: make(chan struct{})}
}

func (b *blockingWS) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	<-ctx.Done()
	return 0, nil, ctx.Err()
}

func (b *blockingWS) Write(ctx context.Context, _ websocket.MessageType, _ []byte) error {
	<-ctx.Done() // never accepts: a permanently slow client
	return ctx.Err()
}

func (b *blockingWS) Close(code websocket.StatusCode, reason string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-b.closed:
	default:
		b.closeCode = code
		b.closeReason = reason
		close(b.closed)
	}
	return nil
}

func (b *blockingWS) CloseNow() error { return nil }

func TestSlowSubscriberIsDisconnectedWithBackpressure(t *testing.T) {
	bus := redisbus.NewMemoryBus()
	h := newHub(bus, slog.Default())

	ws := newBlockingWS()
	c := newConn(ws, 1) // tiny bounded queue

	go c.writeLoop(t.Context())

	projectUUID := uuid.New()
	if err := h.subscribe(t.Context(), projectUUID.String(), c); err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	envelope, _ := json.Marshal(relay.Envelope{
		EventID:       uuid.New(),
		AggregateType: events.AggregateProject,
		AggregateID:   projectUUID,
		EventType:     events.TypeTaskCreated,
		Payload:       json.RawMessage(`{}`),
	})
	channel := relay.Channel(events.AggregateProject, projectUUID)

	// The writer is permanently blocked, so total absorb capacity is the
	// in-flight write plus the size-1 queue. Publishing well past that
	// must overflow and trip backpressure.
	for range 20 {
		if err := bus.Publish(context.Background(), channel, envelope); err != nil {
			t.Fatalf("publish: %v", err)
		}
	}

	select {
	case <-ws.closed:
	case <-time.After(3 * time.Second):
		t.Fatal("expected slow subscriber to be disconnected for backpressure")
	}

	ws.mu.Lock()
	defer ws.mu.Unlock()
	if ws.closeCode != websocket.StatusPolicyViolation {
		t.Fatalf("expected StatusPolicyViolation, got %v", ws.closeCode)
	}
	if ws.closeReason != CodeBackpressure {
		t.Fatalf("expected close reason %q, got %q", CodeBackpressure, ws.closeReason)
	}
}
