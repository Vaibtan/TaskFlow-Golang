//go:build integration
// +build integration

package redisbus_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
)

func testRedisURL() string {
	if v := os.Getenv("TASKFLOW_TEST_REDIS_URL"); v != "" {
		return v
	}
	return "redis://127.0.0.1:6379/0"
}

func TestRedisBusDeliversPublishedMessage(t *testing.T) {
	bus, err := redisbus.NewRedisBus(testRedisURL())
	if err != nil {
		t.Fatalf("new redis bus: %v", err)
	}
	defer bus.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sub, err := bus.Subscribe(ctx, "project.redis.delivery")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Close()

	if err := bus.Publish(ctx, "project.redis.delivery", []byte("via-redis")); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case got := <-sub.C():
		if string(got) != "via-redis" {
			t.Fatalf("expected %q, got %q", "via-redis", string(got))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for redis-delivered message")
	}
}

func TestRedisBusScopesMessagesToTheirChannel(t *testing.T) {
	bus, err := redisbus.NewRedisBus(testRedisURL())
	if err != nil {
		t.Fatalf("new redis bus: %v", err)
	}
	defer bus.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	other, err := bus.Subscribe(ctx, "project.redis.other")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer other.Close()

	if err := bus.Publish(ctx, "project.redis.target", []byte("scoped")); err != nil {
		t.Fatalf("publish: %v", err)
	}

	select {
	case payload := <-other.C():
		t.Fatalf("unrelated channel received message: %q", string(payload))
	case <-time.After(300 * time.Millisecond):
	}
}
