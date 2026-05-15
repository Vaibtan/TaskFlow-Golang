// Package events records the durable project replay stream and the
// transactional outbox. All functions take a Querier so callers run them
// inside the same transaction as the domain write, giving atomic
// "state change + event" semantics.
package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Querier is the subset of pgx behaviour shared by *pgxpool.Pool and pgx.Tx.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const (
	AggregateProject   = "project"
	AggregateWorkspace = "workspace"
)

// ProjectEvent is one entry in a project's ordered replay stream.
type ProjectEvent struct {
	ProjectID uuid.UUID
	Type      string
	ActorID   *uuid.UUID
	Payload   map[string]any
}

func marshalPayload(payload map[string]any) ([]byte, error) {
	if payload == nil {
		return []byte("{}"), nil
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal event payload: %w", err)
	}
	return encoded, nil
}

// RecordProjectEvent allocates the next per-project sequence, appends a
// project_events row, and mirrors the event into outbox_events — all on the
// supplied transaction. Returns the assigned sequence and event id.
func RecordProjectEvent(ctx context.Context, db Querier, ev ProjectEvent) (int64, uuid.UUID, error) {
	payload, err := marshalPayload(ev.Payload)
	if err != nil {
		return 0, uuid.Nil, err
	}

	var sequence int64
	if err := db.QueryRow(ctx, `
		update projects set event_seq = event_seq + 1 where id = $1 returning event_seq
	`, ev.ProjectID).Scan(&sequence); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, uuid.Nil, fmt.Errorf("record project event: project %s not found", ev.ProjectID)
		}
		return 0, uuid.Nil, fmt.Errorf("allocate project sequence: %w", err)
	}

	eventID := uuid.New()
	if _, err := db.Exec(ctx, `
		insert into project_events (id, project_id, sequence, event_type, actor_id, payload)
		values ($1, $2, $3, $4, $5, $6)
	`, eventID, ev.ProjectID, sequence, ev.Type, ev.ActorID, payload); err != nil {
		return 0, uuid.Nil, fmt.Errorf("insert project event: %w", err)
	}

	if _, err := db.Exec(ctx, `
		insert into outbox_events (event_id, aggregate_type, aggregate_id, event_type, payload)
		values ($1, $2, $3, $4, $5)
	`, eventID, AggregateProject, ev.ProjectID, ev.Type, payload); err != nil {
		return 0, uuid.Nil, fmt.Errorf("insert outbox event: %w", err)
	}

	return sequence, eventID, nil
}

// RecordOutboxOnly appends a relayable outbox event with no sequenced
// replay stream — used for lifecycle and workspace/membership changes.
func RecordOutboxOnly(ctx context.Context, db Querier, aggregateType string, aggregateID uuid.UUID, eventType string, payload map[string]any) error {
	encoded, err := marshalPayload(payload)
	if err != nil {
		return err
	}

	if _, err := db.Exec(ctx, `
		insert into outbox_events (event_id, aggregate_type, aggregate_id, event_type, payload)
		values ($1, $2, $3, $4, $5)
	`, uuid.New(), aggregateType, aggregateID, eventType, encoded); err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	return nil
}
