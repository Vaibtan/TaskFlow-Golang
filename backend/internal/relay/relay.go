// Package relay drains the transactional outbox and republishes committed
// events onto the channel bus. It is the single publisher between the API
// write path and the collab gateways, so a relayed event reaches every
// gateway instance subscribed to the aggregate's channel.
package relay

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// defaultBatch bounds how many outbox rows a single drain claims so one
// slow batch cannot monopolise the worker.
const defaultBatch = 200

// Channel is the bus channel an aggregate's events are published on. The
// collab gateway subscribes with the same construction.
func Channel(aggregateType string, aggregateID uuid.UUID) string {
	return aggregateType + "." + aggregateID.String()
}

// Envelope is the JSON shape published onto the bus. It is the transport
// contract shared with the collab gateway: event_id enables client-side
// dedupe, payload is the domain event body.
type Envelope struct {
	EventID       uuid.UUID       `json:"event_id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   uuid.UUID       `json:"aggregate_id"`
	EventType     string          `json:"event_type"`
	Sequence      *int64          `json:"sequence,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

// Observer receives the outcome of each drain so the worker binary can
// turn it into metrics without the relay depending on Prometheus.
type Observer interface {
	DrainCompleted(published int)
	DrainFailed()
}

type Option func(*Relay)

// WithObserver attaches a metrics observer.
func WithObserver(o Observer) Option {
	return func(r *Relay) { r.observer = o }
}

type Relay struct {
	db        *pgxpool.Pool
	bus       redisbus.Bus
	batchSize int
	observer  Observer
}

func New(db *pgxpool.Pool, bus redisbus.Bus, opts ...Option) *Relay {
	r := &Relay{db: db, bus: bus, batchSize: defaultBatch}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

type outboxRow struct {
	id            uuid.UUID
	eventID       uuid.UUID
	aggregateType string
	aggregateID   uuid.UUID
	eventType     string
	sequence      *int64
	payload       json.RawMessage
}

// DrainOnce publishes the currently-unpublished outbox events in commit
// order and marks them published. Rows are locked SKIP LOCKED so a second
// relay (or an overlapping tick) never double-publishes the same row.
// Publishing stops at the first publish failure so per-aggregate order is
// preserved; the failed row's attempt count is bumped for visibility and
// it is retried on the next drain.
func (r *Relay) DrainOnce(ctx context.Context) (published int, err error) {
	if r.observer != nil {
		defer func() {
			if err != nil {
				r.observer.DrainFailed()
				return
			}
			r.observer.DrainCompleted(published)
		}()
	}

	tx, err := r.db.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin drain tx: %w", err)
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		select o.id, o.event_id, o.aggregate_type, o.aggregate_id, o.event_type, o.payload, pe.sequence
		from outbox_events o
		left join project_events pe on pe.id = o.event_id
		where o.published_at is null
		order by o.created_at, o.id
		limit $1
		for update of o skip locked
	`, r.batchSize)
	if err != nil {
		return 0, fmt.Errorf("select unpublished outbox: %w", err)
	}

	pending := make([]outboxRow, 0)
	for rows.Next() {
		var row outboxRow
		var sequence sql.NullInt64
		if err := rows.Scan(
			&row.id,
			&row.eventID,
			&row.aggregateType,
			&row.aggregateID,
			&row.eventType,
			&row.payload,
			&sequence,
		); err != nil {
			rows.Close()
			return 0, fmt.Errorf("scan outbox row: %w", err)
		}
		if sequence.Valid {
			value := sequence.Int64
			row.sequence = &value
		}
		pending = append(pending, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate outbox rows: %w", err)
	}

	published = 0
	for _, row := range pending {
		envelope, err := json.Marshal(Envelope{
			EventID:       row.eventID,
			AggregateType: row.aggregateType,
			AggregateID:   row.aggregateID,
			EventType:     row.eventType,
			Sequence:      row.sequence,
			Payload:       row.payload,
		})
		if err != nil {
			return published, fmt.Errorf("marshal envelope: %w", err)
		}

		if err := r.bus.Publish(ctx, Channel(row.aggregateType, row.aggregateID), envelope); err != nil { //nolint:nestif // failure path is intentionally explicit
			if _, bumpErr := tx.Exec(ctx,
				`update outbox_events set attempts = attempts + 1 where id = $1`, row.id); bumpErr != nil {
				return published, fmt.Errorf("bump attempts after publish failure: %w", bumpErr)
			}
			if commitErr := tx.Commit(ctx); commitErr != nil {
				return published, fmt.Errorf("commit partial drain: %w", commitErr)
			}
			return published, fmt.Errorf("publish outbox event %s: %w", row.eventID, err)
		}

		if _, err := tx.Exec(ctx,
			`update outbox_events set published_at = now() where id = $1`, row.id); err != nil {
			return published, fmt.Errorf("mark outbox published: %w", err)
		}
		published++
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit drain: %w", err)
	}
	return published, nil
}

// Run drains on an interval until the context is cancelled.
func (r *Relay) Run(ctx context.Context, interval time.Duration, onError func(error)) error {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := r.DrainOnce(ctx); err != nil && onError != nil {
				onError(err)
			}
		}
	}
}
