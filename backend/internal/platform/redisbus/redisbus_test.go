package redisbus_test

import (
	"context"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
)

func TestMemoryBusDeliversPublishedMessageToSubscriber(t *testing.T) {
	bus := redisbus.NewMemoryBus()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	sub, err := bus.Subscribe(ctx, "project.abc")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Close()

	if err := bus.Publish(ctx, "project.abc", []byte("hello")); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case got := <-sub.C():
		if string(got) != "hello" {
			t.Fatalf("expected payload %q, got %q", "hello", string(got))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for delivered message")
	}
}

func TestMemoryBusScopesMessagesToTheirChannel(t *testing.T) {
	bus := redisbus.NewMemoryBus()
	ctx := context.Background()

	other, err := bus.Subscribe(ctx, "project.other")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer other.Close()

	if err := bus.Publish(ctx, "project.target", []byte("scoped")); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case payload, ok := <-other.C():
		t.Fatalf("unrelated channel received message: payload=%q ok=%v", string(payload), ok)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestMemoryBusCloseClosesSubscriptionChannel(t *testing.T) {
	bus := redisbus.NewMemoryBus()
	sub, err := bus.Subscribe(context.Background(), "project.abc")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}

	if err := sub.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	select {
	case _, ok := <-sub.C():
		if ok {
			t.Fatal("expected channel to be closed, received a value")
		}
	case <-time.After(time.Second):
		t.Fatal("closed subscription channel did not unblock readers")
	}
}
