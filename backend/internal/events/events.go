// Package events owns the durable project replay stream and the
// transactional outbox. It exposes typed constructors so event-type
// strings and payload shapes (the event contract) live in one place,
// and recorders that take a Querier so callers run them inside the same
// transaction as the domain write, giving atomic "state + event"
// semantics.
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

// Aggregate kinds for outbox routing.
const (
	AggregateProject   = "project"
	AggregateWorkspace = "workspace"
)

// Event type contract. These strings are part of the realtime/relay
// contract; change them deliberately.
const (
	TypeTaskCreated            = "task.created"
	TypeTaskUpdated            = "task.updated"
	TypeTaskMoved              = "task.moved"
	TypeTaskDeleted            = "task.deleted"
	TypeProjectCreated         = "project.created"
	TypeProjectUpdated         = "project.updated"
	TypeProjectDeleted         = "project.deleted"
	TypeWorkspaceMemberAdded   = "workspace.member_added"
	TypeWorkspaceInviteCreated = "workspace.invite_created"
)

// ProjectEvent is one entry in a project's ordered replay stream.
type ProjectEvent struct {
	ProjectID uuid.UUID
	Type      string
	ActorID   *uuid.UUID
	Payload   map[string]any
}

// OutboxEvent is a relayable event with no sequenced replay stream.
type OutboxEvent struct {
	AggregateType string
	AggregateID   uuid.UUID
	Type          string
	Payload       map[string]any
}

// TaskSnapshot is the neutral task shape used to build task event
// payloads. The events package owns this shape so payload keys are
// defined in exactly one place.
type TaskSnapshot struct {
	ID         uuid.UUID
	Title      string
	Status     string
	Priority   string
	AssigneeID *uuid.UUID
	DueDate    *string
	Rank       string
}

func (s TaskSnapshot) payload() map[string]any {
	var assignee any
	if s.AssigneeID != nil {
		assignee = s.AssigneeID.String()
	}
	var dueDate any
	if s.DueDate != nil {
		dueDate = *s.DueDate
	}
	return map[string]any{
		"task_id":     s.ID.String(),
		"title":       s.Title,
		"status":      s.Status,
		"priority":    s.Priority,
		"assignee_id": assignee,
		"due_date":    dueDate,
		"rank":        s.Rank,
	}
}

func actorPtr(actor uuid.UUID) *uuid.UUID {
	a := actor
	return &a
}

// --- Typed project (replay-stream) event constructors ---

func TaskCreated(projectID, actor uuid.UUID, task TaskSnapshot) ProjectEvent {
	return ProjectEvent{ProjectID: projectID, Type: TypeTaskCreated, ActorID: actorPtr(actor), Payload: task.payload()}
}

func TaskUpdated(projectID, actor uuid.UUID, task TaskSnapshot) ProjectEvent {
	return ProjectEvent{ProjectID: projectID, Type: TypeTaskUpdated, ActorID: actorPtr(actor), Payload: task.payload()}
}

func TaskMoved(projectID, actor uuid.UUID, task TaskSnapshot) ProjectEvent {
	return ProjectEvent{ProjectID: projectID, Type: TypeTaskMoved, ActorID: actorPtr(actor), Payload: task.payload()}
}

func TaskDeleted(projectID, actor, taskID uuid.UUID, title string) ProjectEvent {
	return ProjectEvent{
		ProjectID: projectID,
		Type:      TypeTaskDeleted,
		ActorID:   actorPtr(actor),
		Payload:   map[string]any{"task_id": taskID.String(), "title": title},
	}
}

func ProjectUpdated(projectID, actor uuid.UUID, name, description string) ProjectEvent {
	return ProjectEvent{
		ProjectID: projectID,
		Type:      TypeProjectUpdated,
		ActorID:   actorPtr(actor),
		Payload:   map[string]any{"project_id": projectID.String(), "name": name, "description": description},
	}
}

// --- Typed outbox (relayable) event constructors ---

func ProjectCreated(projectID, workspaceID, ownerID uuid.UUID, name string) OutboxEvent {
	return OutboxEvent{
		AggregateType: AggregateProject,
		AggregateID:   projectID,
		Type:          TypeProjectCreated,
		Payload: map[string]any{
			"project_id":   projectID.String(),
			"name":         name,
			"workspace_id": workspaceID.String(),
			"owner_id":     ownerID.String(),
		},
	}
}

func ProjectDeleted(projectID, workspaceID uuid.UUID) OutboxEvent {
	return OutboxEvent{
		AggregateType: AggregateProject,
		AggregateID:   projectID,
		Type:          TypeProjectDeleted,
		Payload:       map[string]any{"project_id": projectID.String(), "workspace_id": workspaceID.String()},
	}
}

func WorkspaceMemberAdded(workspaceID, userID uuid.UUID, email, role string) OutboxEvent {
	return OutboxEvent{
		AggregateType: AggregateWorkspace,
		AggregateID:   workspaceID,
		Type:          TypeWorkspaceMemberAdded,
		Payload: map[string]any{
			"workspace_id": workspaceID.String(),
			"user_id":      userID.String(),
			"email":        email,
			"role":         role,
		},
	}
}

func WorkspaceInviteCreated(workspaceID, inviteID uuid.UUID, email, role string) OutboxEvent {
	return OutboxEvent{
		AggregateType: AggregateWorkspace,
		AggregateID:   workspaceID,
		Type:          TypeWorkspaceInviteCreated,
		Payload: map[string]any{
			"workspace_id": workspaceID.String(),
			"invite_id":    inviteID.String(),
			"email":        email,
			"role":         role,
		},
	}
}

// --- Recorders ---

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
// project_events row, and mirrors the event into outbox_events, all on
// the supplied transaction. Returns the assigned sequence and event id.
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

// RecordOutbox appends a relayable outbox event (no sequenced stream).
func RecordOutbox(ctx context.Context, db Querier, ev OutboxEvent) error {
	encoded, err := marshalPayload(ev.Payload)
	if err != nil {
		return err
	}

	if _, err := db.Exec(ctx, `
		insert into outbox_events (event_id, aggregate_type, aggregate_id, event_type, payload)
		values ($1, $2, $3, $4, $5)
	`, uuid.New(), ev.AggregateType, ev.AggregateID, ev.Type, encoded); err != nil {
		return fmt.Errorf("insert outbox event: %w", err)
	}
	return nil
}
