// Package redisbus is the channel pub/sub abstraction the collab gateway
// and outbox relay share. It hides the transport behind a small Bus
// interface so unit tests run against an in-memory implementation while
// the deployed binaries use Redis.
package redisbus

import (
	"context"
	"sync"
)

// memoryBuffer is the per-subscription delivery buffer for MemoryBus. It
// smooths short bursts; a subscriber slower than this loses messages, the
// same fire-and-forget contract Redis pub/sub gives.
const memoryBuffer = 64

// Bus is fire-and-forget channel pub/sub. Delivery to slow subscribers is
// best-effort: recovery of missed durable events comes from event replay,
// not from the bus.
type Bus interface {
	Publish(ctx context.Context, channel string, payload []byte) error
	Subscribe(ctx context.Context, channel string) (Subscription, error)
}

// Subscription is a single channel subscription. C is closed when the
// subscription is closed.
type Subscription interface {
	C() <-chan []byte
	Close() error
}

// MemoryBus is an in-process Bus used by unit tests.
type MemoryBus struct {
	mu   sync.Mutex
	subs map[string]map[*memorySubscription]struct{}
}

func NewMemoryBus() *MemoryBus {
	return &MemoryBus{subs: make(map[string]map[*memorySubscription]struct{})}
}

func (b *MemoryBus) Subscribe(_ context.Context, channel string) (Subscription, error) {
	sub := &memorySubscription{bus: b, channel: channel, ch: make(chan []byte, memoryBuffer)}

	b.mu.Lock()
	if b.subs[channel] == nil {
		b.subs[channel] = make(map[*memorySubscription]struct{})
	}
	b.subs[channel][sub] = struct{}{}
	b.mu.Unlock()

	return sub, nil
}

func (b *MemoryBus) Publish(_ context.Context, channel string, payload []byte) error {
	b.mu.Lock()
	targets := make([]*memorySubscription, 0, len(b.subs[channel]))
	for sub := range b.subs[channel] {
		targets = append(targets, sub)
	}
	b.mu.Unlock()

	for _, sub := range targets {
		sub.deliver(payload)
	}
	return nil
}

func (b *MemoryBus) remove(sub *memorySubscription) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.subs[sub.channel], sub)
	if len(b.subs[sub.channel]) == 0 {
		delete(b.subs, sub.channel)
	}
}

type memorySubscription struct {
	bus     *MemoryBus
	channel string

	mu     sync.Mutex
	ch     chan []byte
	closed bool
}

func (s *memorySubscription) C() <-chan []byte { return s.ch }

func (s *memorySubscription) deliver(payload []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- payload:
	default: // subscriber slower than the buffer: drop, mirroring Redis
	}
}

func (s *memorySubscription) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.bus.remove(s)
	close(s.ch)
	return nil
}
