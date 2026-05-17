package collab

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// presenceTTL bounds how long a presence entry survives without a
// refresh. It is the safety net for an unexpected disconnect (#14): a
// crashed client's cursor self-expires even if no clean teardown ran.
const presenceTTL = 30 * time.Second

func presenceKey(taskID uuid.UUID, connID string) string {
	return "presence:" + taskID.String() + ":" + connID
}

// PresenceStore holds ephemeral per-connection presence/cursor/typing
// state with a TTL (#14). It is never Postgres-backed. A nil store keeps
// presence purely broadcast (used by in-process unit tests).
type PresenceStore interface {
	Set(ctx context.Context, taskID uuid.UUID, connID string, payload []byte, ttl time.Duration) error
	Clear(ctx context.Context, taskID uuid.UUID, connID string) error
}

// WithPresence wires the Redis-backed presence store. Without it the
// gateway still broadcasts presence but does not persist it for
// cross-gateway visibility or TTL-based crash cleanup.
func WithPresence(store PresenceStore) ServerOption {
	return func(s *Server) {
		if store != nil {
			s.presence = store
		}
	}
}

// RedisPresence is the deployed PresenceStore, a thin wrapper over Redis
// SET-with-TTL / DEL. Redis (not the bus pub/sub) gives cross-gateway
// presence visibility and automatic expiry (#14, #15).
type RedisPresence struct {
	client *redis.Client
}

func NewRedisPresence(url string) (*RedisPresence, error) {
	opt, err := redis.ParseURL(url)
	if err != nil {
		return nil, fmt.Errorf("parse redis url: %w", err)
	}
	return &RedisPresence{client: redis.NewClient(opt)}, nil
}

func (p *RedisPresence) Set(ctx context.Context, taskID uuid.UUID, connID string, payload []byte, ttl time.Duration) error {
	if err := p.client.Set(ctx, presenceKey(taskID, connID), payload, ttl).Err(); err != nil {
		return fmt.Errorf("redis presence set: %w", err)
	}
	return nil
}

func (p *RedisPresence) Clear(ctx context.Context, taskID uuid.UUID, connID string) error {
	if err := p.client.Del(ctx, presenceKey(taskID, connID)).Err(); err != nil {
		return fmt.Errorf("redis presence del: %w", err)
	}
	return nil
}

func (p *RedisPresence) Close() error { return p.client.Close() }
