package collab

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/google/uuid"
)

type selectiveBlockingBus struct {
	base         *redisbus.MemoryBus
	blockChannel string
	started      chan struct{}
	release      chan struct{}
}

func newSelectiveBlockingBus(blockChannel string) *selectiveBlockingBus {
	return &selectiveBlockingBus{
		base:         redisbus.NewMemoryBus(),
		blockChannel: blockChannel,
		started:      make(chan struct{}),
		release:      make(chan struct{}),
	}
}

func (b *selectiveBlockingBus) Publish(ctx context.Context, channel string, payload []byte) error {
	return b.base.Publish(ctx, channel, payload)
}

func (b *selectiveBlockingBus) Subscribe(ctx context.Context, channel string) (redisbus.Subscription, error) {
	if channel != b.blockChannel {
		return b.base.Subscribe(ctx, channel)
	}

	close(b.started)
	select {
	case <-b.release:
		return b.base.Subscribe(ctx, channel)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestHubSubscribeDoesNotHoldGlobalLockDuringBusSubscribe(t *testing.T) {
	blockedProject := uuid.New().String()
	existingProject := uuid.New().String()
	bus := newSelectiveBlockingBus("project." + blockedProject)
	h := newHub(bus, nil)

	existingConn := newConn(nil, 1)
	if err := h.subscribe(context.Background(), existingProject, existingConn); err != nil {
		t.Fatalf("seed existing subscription: %v", err)
	}
	t.Cleanup(func() { h.removeAll(existingConn) })

	blockedConn := newConn(nil, 1)
	errs := make(chan error, 1)
	go func() {
		errs <- h.subscribe(context.Background(), blockedProject, blockedConn)
	}()

	select {
	case <-bus.started:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for blocking subscribe to start")
	}

	existingConn2 := newConn(nil, 1)
	done := make(chan error, 1)
	go func() {
		done <- h.subscribe(context.Background(), existingProject, existingConn2)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("subscribe to existing fanout failed: %v", err)
		}
	case <-time.After(250 * time.Millisecond):
		t.Fatal("subscribe to existing fanout blocked behind Redis subscribe")
	}

	close(bus.release)
	select {
	case err := <-errs:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("blocking subscribe returned unexpected error: %v", err)
		}
		h.removeAll(blockedConn)
		h.removeAll(existingConn2)
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for blocked subscribe to finish")
	}
}
