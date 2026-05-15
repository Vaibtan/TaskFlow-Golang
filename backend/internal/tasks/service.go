package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/dbtx"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	platformmetrics "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/metrics"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var validStatuses = map[string]bool{
	"todo":        true,
	"in_progress": true,
	"done":        true,
}

var validPriorities = map[string]bool{
	"low":    true,
	"medium": true,
	"high":   true,
}

type Service struct {
	db        *pgxpool.Pool
	telemetry platformmetrics.DomainRecorder
}

type Task struct {
	ID          uuid.UUID  `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Status      string     `json:"status"`
	Priority    string     `json:"priority"`
	ProjectID   uuid.UUID  `json:"project_id"`
	AssigneeID  *uuid.UUID `json:"assignee_id"`
	CreatedBy   uuid.UUID  `json:"created_by"`
	DueDate     *string    `json:"due_date"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	CompletedAt *time.Time `json:"-"`
}

type Meta struct {
	Page  int `json:"page"`
	Limit int `json:"limit"`
	Total int `json:"total"`
}

type ListResponse struct {
	Tasks []Task `json:"tasks"`
	Meta  Meta   `json:"meta"`
}

type CreateRequest struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      *string `json:"status"`
	Priority    string  `json:"priority"`
	AssigneeID  *string `json:"assignee_id"`
	DueDate     *string `json:"due_date"`
}

type UpdateRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Status      *string `json:"status"`
	Priority    *string `json:"priority"`
	AssigneeID  *string `json:"assignee_id"`
	DueDate     *string `json:"due_date"`
}

func NewService(db *pgxpool.Pool, telemetry platformmetrics.DomainRecorder) *Service {
	if telemetry == nil {
		telemetry = platformmetrics.NewNoopDomainRecorder()
	}

	return &Service{db: db, telemetry: telemetry}
}

func (s *Service) List(ctx context.Context, identity auth.Identity, projectID uuid.UUID, filters map[string]string, page, limit int) ([]Task, int, error) {
	if fields := validateListFilters(filters); len(fields) > 0 {
		return nil, 0, httpx.ValidationError(fields)
	}
	if err := s.ensureProjectAccess(ctx, identity, projectID); err != nil {
		return nil, 0, err
	}

	status := filters["status"]
	assignee := filters["assignee"]

	where := `where project_id = $1`
	args := []any{projectID}
	if status != "" {
		where += ` and status = $2`
		args = append(args, status)
	}
	if assignee != "" {
		args = append(args, assignee)
		where += ` and assignee_id = $` + strconv.Itoa(len(args))
	}

	var total int
	if err := s.db.QueryRow(ctx, `select count(*) from tasks `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	args = append(args, limit, (page-1)*limit)
	rows, err := s.db.Query(ctx, `
		select id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
		       coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
		from tasks `+where+`
		order by created_at desc, id desc
		limit $`+strconv.Itoa(len(args)-1)+` offset $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	tasks := make([]Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, 0, err
		}
		tasks = append(tasks, task)
	}

	return tasks, total, rows.Err()
}

func (s *Service) Create(ctx context.Context, identity auth.Identity, projectID uuid.UUID, req CreateRequest) (task Task, err error) {
	defer func() {
		s.telemetry.ObserveTaskMutation("create", platformmetrics.ResultLabel(err))
	}()

	if err := s.ensureProjectAccess(ctx, identity, projectID); err != nil {
		return Task{}, err
	}
	if err := s.ensureProjectWriteAccess(ctx, identity, projectID); err != nil {
		return Task{}, err
	}

	if fields := validateCreate(req); len(fields) > 0 {
		return Task{}, httpx.ValidationError(fields)
	}
	if err := s.validateAssigneeExists(ctx, s.db, req.AssigneeID); err != nil {
		return Task{}, err
	}

	status := defaultStatus(req.Status)
	completedAt := completedAtForStatusChange(nil, "", status)

	task, err = dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Task, error) {
		var created Task
		if e := tx.QueryRow(ctx, `
			insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date, completed_at)
			values ($1, nullif($2, ''), $3, $4, $5, $6, $7, $8, $9)
			returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
			          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
		`,
			strings.TrimSpace(req.Title),
			strings.TrimSpace(req.Description),
			status,
			req.Priority,
			projectID,
			parseNullableUUID(req.AssigneeID),
			identity.UserID,
			parseNullableDate(req.DueDate),
			completedAt,
		).Scan(
			&created.ID,
			&created.Title,
			&created.Description,
			&created.Status,
			&created.Priority,
			&created.ProjectID,
			&created.AssigneeID,
			&created.CreatedBy,
			&created.DueDate,
			&created.CreatedAt,
			&created.UpdatedAt,
		); e != nil {
			return Task{}, e
		}

		if e := insertTaskEvent(ctx, tx, taskEvent{
			TaskID:       &created.ID,
			ProjectID:    projectID,
			ActorID:      &identity.UserID,
			EventType:    "task_created",
			ToStatus:     &created.Status,
			ToAssigneeID: created.AssigneeID,
			TaskTitle:    created.Title,
			OccurredAt:   created.CreatedAt,
		}); e != nil {
			return Task{}, e
		}

		if _, _, e := events.RecordProjectEvent(ctx, tx, events.TaskCreated(projectID, identity.UserID, eventSnapshot(created))); e != nil {
			return Task{}, e
		}
		return normalizeTask(created), nil
	})
	return task, err
}

func (s *Service) Update(ctx context.Context, identity auth.Identity, taskID uuid.UUID, req UpdateRequest) (task Task, err error) {
	defer func() {
		s.telemetry.ObserveTaskMutation("update", platformmetrics.ResultLabel(err))
	}()

	task, err = dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Task, error) {
		current, ownerID, e := s.loadTaskForUpdate(ctx, tx, taskID)
		if e != nil {
			return Task{}, e
		}
		previousStatus := current.Status
		previousAssigneeID := current.AssigneeID

		isOwner := ownerID == identity.UserID
		isAssignee := current.AssigneeID != nil && *current.AssigneeID == identity.UserID
		if !isOwner && (!isAssignee || !isStatusOnly(req)) {
			return Task{}, httpx.ForbiddenError()
		}

		if fields := validateUpdate(req, isOwner); len(fields) > 0 {
			return Task{}, httpx.ValidationError(fields)
		}
		if e := s.validateAssigneeExists(ctx, tx, req.AssigneeID); e != nil {
			return Task{}, e
		}

		title := current.Title
		description := current.Description
		status := current.Status
		priority := current.Priority
		assigneeID := current.AssigneeID
		dueDate := current.DueDate

		if req.Title != nil {
			title = strings.TrimSpace(*req.Title)
		}
		if req.Description != nil {
			description = strings.TrimSpace(*req.Description)
		}
		if req.Status != nil {
			status = *req.Status
		}
		if req.Priority != nil {
			priority = *req.Priority
		}
		if req.AssigneeID != nil {
			assigneeID = parseNullableUUID(req.AssigneeID)
		}
		if req.DueDate != nil {
			dueDate = req.DueDate
		}

		normalizedDueDate := normalizeOptionalString(dueDate)
		statusChanged := previousStatus != status
		assigneeChanged := !sameOptionalUUID(current.AssigneeID, assigneeID)
		detailsChanged := title != current.Title ||
			description != current.Description ||
			priority != current.Priority ||
			!sameOptionalString(current.DueDate, normalizedDueDate)
		completedAt := completedAtForStatusChange(current.CompletedAt, previousStatus, status)

		var updated Task
		if e := tx.QueryRow(ctx, `
			update tasks
			set title = $2,
			    description = nullif($3, ''),
			    status = $4,
			    priority = $5,
			    assignee_id = $6,
			    due_date = $7,
			    completed_at = $8,
			    updated_at = now()
			where id = $1
			returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
			          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
		`, taskID, title, description, status, priority, assigneeID, parseNullableDate(normalizedDueDate), completedAt).
			Scan(
				&updated.ID,
				&updated.Title,
				&updated.Description,
				&updated.Status,
				&updated.Priority,
				&updated.ProjectID,
				&updated.AssigneeID,
				&updated.CreatedBy,
				&updated.DueDate,
				&updated.CreatedAt,
				&updated.UpdatedAt,
			); e != nil {
			return Task{}, e
		}

		updated = normalizeTask(updated)
		if statusChanged {
			s.telemetry.ObserveTaskStatusTransition(previousStatus, updated.Status)
			if e := insertTaskEvent(ctx, tx, taskEvent{
				TaskID:     &updated.ID,
				ProjectID:  updated.ProjectID,
				ActorID:    &identity.UserID,
				EventType:  "task_status_changed",
				FromStatus: &previousStatus,
				ToStatus:   &updated.Status,
				TaskTitle:  updated.Title,
			}); e != nil {
				return Task{}, e
			}
		}

		if assigneeChanged {
			if e := insertTaskEvent(ctx, tx, taskEvent{
				TaskID:         &updated.ID,
				ProjectID:      updated.ProjectID,
				ActorID:        &identity.UserID,
				EventType:      "task_assignee_changed",
				FromAssigneeID: previousAssigneeID,
				ToAssigneeID:   updated.AssigneeID,
				TaskTitle:      updated.Title,
			}); e != nil {
				return Task{}, e
			}
		}
		if detailsChanged {
			if e := insertTaskEvent(ctx, tx, taskEvent{
				TaskID:    &updated.ID,
				ProjectID: updated.ProjectID,
				ActorID:   &identity.UserID,
				EventType: "task_updated",
				TaskTitle: updated.Title,
			}); e != nil {
				return Task{}, e
			}
		}

		if _, _, e := events.RecordProjectEvent(ctx, tx, events.TaskUpdated(updated.ProjectID, identity.UserID, eventSnapshot(updated))); e != nil {
			return Task{}, e
		}
		return updated, nil
	})
	return task, err
}

func (s *Service) Delete(ctx context.Context, identity auth.Identity, taskID uuid.UUID) (err error) {
	defer func() {
		s.telemetry.ObserveTaskMutation("delete", platformmetrics.ResultLabel(err))
	}()

	return dbtx.WithTx(ctx, s.db, func(tx pgx.Tx) error {
		// Load and lock the task inside the transaction so the
		// deleted-event payload reflects the latest committed state even
		// under a concurrent update racing the delete.
		task, ownerID, e := s.loadTaskForUpdate(ctx, tx, taskID)
		if e != nil {
			return e
		}

		if ownerID != identity.UserID && task.CreatedBy != identity.UserID {
			return httpx.ForbiddenError()
		}

		if e := insertTaskEvent(ctx, tx, taskEvent{
			TaskID:         &task.ID,
			ProjectID:      task.ProjectID,
			ActorID:        &identity.UserID,
			EventType:      "task_deleted",
			FromStatus:     &task.Status,
			FromAssigneeID: task.AssigneeID,
			TaskTitle:      task.Title,
		}); e != nil {
			return e
		}

		commandTag, e := tx.Exec(ctx, `delete from tasks where id = $1`, taskID)
		if e != nil {
			return e
		}
		if commandTag.RowsAffected() == 0 {
			return httpx.NotFoundError()
		}

		if _, _, e := events.RecordProjectEvent(ctx, tx, events.TaskDeleted(task.ProjectID, identity.UserID, task.ID, task.Title)); e != nil {
			return e
		}
		return nil
	})
}

func (s *Service) ensureProjectAccess(ctx context.Context, identity auth.Identity, projectID uuid.UUID) error {
	var (
		exists  bool
		allowed bool
	)
	if err := s.db.QueryRow(ctx, `select exists(select 1 from projects where id = $1)`, projectID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return httpx.NotFoundError()
	}

	if err := s.db.QueryRow(ctx, `
		select exists(
			select 1
			from projects p
			where p.id = $1 and (
				p.owner_id = $2
				or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $2)
				or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2)
			)
		)
	`, projectID, identity.UserID).Scan(&allowed); err != nil {
		return err
	}
	if !allowed {
		return httpx.ForbiddenError()
	}
	return nil
}

// ensureProjectWriteAccess enforces that workspace viewers are read-only.
// Explicit workspace membership is authoritative: owner/admin/member may
// create tasks, while a viewer may not even if they are also a task
// assignee. Only users with no workspace membership fall back to the legacy
// project-owner / task-assignee create path so existing flows are preserved.
func (s *Service) ensureProjectWriteAccess(ctx context.Context, identity auth.Identity, projectID uuid.UUID) error {
	var canWrite bool
	if err := s.db.QueryRow(ctx, `
		select (
			p.owner_id = $2
			or case
				when exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $2)
				then exists(
					select 1 from workspace_members m
					where m.workspace_id = p.workspace_id
					  and m.user_id = $2
					  and m.role in ('owner', 'admin', 'member')
				)
				else exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2)
			end
		)
		from projects p
		where p.id = $1
	`, projectID, identity.UserID).Scan(&canWrite); err != nil {
		return err
	}
	if !canWrite {
		return httpx.ForbiddenError()
	}
	return nil
}

func eventSnapshot(task Task) events.TaskSnapshot {
	return events.TaskSnapshot{
		ID:         task.ID,
		Title:      task.Title,
		Status:     task.Status,
		Priority:   task.Priority,
		AssigneeID: task.AssigneeID,
		DueDate:    task.DueDate,
	}
}

func scanTask(scanner interface{ Scan(dest ...any) error }) (Task, error) {
	var task Task
	err := scanner.Scan(
		&task.ID,
		&task.Title,
		&task.Description,
		&task.Status,
		&task.Priority,
		&task.ProjectID,
		&task.AssigneeID,
		&task.CreatedBy,
		&task.DueDate,
		&task.CreatedAt,
		&task.UpdatedAt,
	)
	return normalizeTask(task), err
}

func normalizeTask(task Task) Task {
	if task.DueDate != nil && *task.DueDate == "" {
		task.DueDate = nil
	}
	return task
}

func validateCreate(req CreateRequest) map[string]string {
	fields := make(map[string]string)
	if strings.TrimSpace(req.Title) == "" {
		fields["title"] = "is required"
	}
	if req.Priority == "" {
		fields["priority"] = "is required"
	} else if !validPriorities[req.Priority] {
		fields["priority"] = "is invalid"
	}
	if req.Status != nil && !validStatuses[*req.Status] {
		fields["status"] = "is invalid"
	}
	if req.AssigneeID != nil && *req.AssigneeID != "" {
		if _, err := uuid.Parse(*req.AssigneeID); err != nil {
			fields["assignee_id"] = "is invalid"
		}
	}
	if req.DueDate != nil && *req.DueDate != "" {
		if _, err := time.Parse("2006-01-02", *req.DueDate); err != nil {
			fields["due_date"] = "must be in YYYY-MM-DD format"
		}
	}
	return fields
}

func validateListFilters(filters map[string]string) map[string]string {
	fields := make(map[string]string)
	if status := strings.TrimSpace(filters["status"]); status != "" && !validStatuses[status] {
		fields["status"] = "is invalid"
	}
	if assignee := strings.TrimSpace(filters["assignee"]); assignee != "" {
		if _, err := uuid.Parse(assignee); err != nil {
			fields["assignee"] = "is invalid"
		}
	}
	return fields
}

func validateUpdate(req UpdateRequest, isOwner bool) map[string]string {
	fields := make(map[string]string)
	if req.Status != nil && !validStatuses[*req.Status] {
		fields["status"] = "is invalid"
	}
	if isOwner {
		if req.Title != nil && strings.TrimSpace(*req.Title) == "" {
			fields["title"] = "is required"
		}
		if req.Priority != nil && !validPriorities[*req.Priority] {
			fields["priority"] = "is invalid"
		}
		if req.AssigneeID != nil && *req.AssigneeID != "" {
			if _, err := uuid.Parse(*req.AssigneeID); err != nil {
				fields["assignee_id"] = "is invalid"
			}
		}
		if req.DueDate != nil && *req.DueDate != "" {
			if _, err := time.Parse("2006-01-02", *req.DueDate); err != nil {
				fields["due_date"] = "must be in YYYY-MM-DD format"
			}
		}
	}
	return fields
}

func isStatusOnly(req UpdateRequest) bool {
	return req.Status != nil &&
		req.Title == nil &&
		req.Description == nil &&
		req.Priority == nil &&
		req.AssigneeID == nil &&
		req.DueDate == nil
}

func defaultStatus(status *string) string {
	if status == nil || *status == "" {
		return "todo"
	}
	return *status
}

type rowQueryer interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Service) validateAssigneeExists(ctx context.Context, db rowQueryer, raw *string) error {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}

	var exists bool
	if err := db.QueryRow(ctx, `select exists(select 1 from users where id = $1)`, strings.TrimSpace(*raw)).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return httpx.ValidationError(map[string]string{"assignee_id": "does not exist"})
	}
	return nil
}

func parseNullableUUID(raw *string) *uuid.UUID {
	if raw == nil || *raw == "" {
		return nil
	}
	value := uuid.MustParse(*raw)
	return &value
}

func parseNullableDate(raw *string) any {
	if raw == nil || *raw == "" {
		return nil
	}
	return *raw
}

type taskEvent struct {
	TaskID         *uuid.UUID
	ProjectID      uuid.UUID
	ActorID        *uuid.UUID
	EventType      string
	FromStatus     *string
	ToStatus       *string
	FromAssigneeID *uuid.UUID
	ToAssigneeID   *uuid.UUID
	TaskTitle      string
	OccurredAt     time.Time
}

type dbExecutor interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

func insertTaskEvent(ctx context.Context, db dbExecutor, event taskEvent) error {
	metadata, err := json.Marshal(map[string]any{
		"task_title": event.TaskTitle,
	})
	if err != nil {
		return err
	}

	occurredAt := event.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}

	_, err = db.Exec(ctx, `
		insert into task_events (
			task_id,
			project_id,
			actor_id,
			event_type,
			from_status,
			to_status,
			from_assignee_id,
			to_assignee_id,
			metadata,
			occurred_at
		)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`,
		event.TaskID,
		event.ProjectID,
		event.ActorID,
		event.EventType,
		event.FromStatus,
		event.ToStatus,
		event.FromAssigneeID,
		event.ToAssigneeID,
		metadata,
		occurredAt,
	)
	return err
}

func completedAtForStatusChange(current *time.Time, previousStatus, nextStatus string) any {
	switch {
	case nextStatus == "done" && previousStatus != "done":
		return time.Now().UTC()
	case previousStatus == "done" && nextStatus != "done":
		return nil
	case current != nil:
		return *current
	default:
		return nil
	}
}

func sameOptionalUUID(left, right *uuid.UUID) bool {
	switch {
	case left == nil && right == nil:
		return true
	case left == nil || right == nil:
		return false
	default:
		return *left == *right
	}
}

func sameOptionalString(left, right *string) bool {
	switch {
	case left == nil && right == nil:
		return true
	case left == nil || right == nil:
		return false
	default:
		return *left == *right
	}
}

func normalizeOptionalString(value *string) *string {
	if value == nil || *value == "" {
		return nil
	}

	normalized := *value
	return &normalized
}

// loadTaskForUpdate loads a task joined with its project owner and locks
// the task row (FOR UPDATE OF t) so callers can mutate or delete it without
// racing concurrent writers. It must run inside a transaction.
func (s *Service) loadTaskForUpdate(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) (Task, uuid.UUID, error) {
	var (
		task    Task
		ownerID uuid.UUID
	)

	err := tx.QueryRow(ctx, `
		select t.id, t.title, coalesce(t.description, ''), t.status, t.priority, t.project_id, t.assignee_id, t.created_by,
		       coalesce(to_char(t.due_date, 'YYYY-MM-DD'), ''), t.created_at, t.updated_at, t.completed_at, p.owner_id
		from tasks t
		join projects p on p.id = t.project_id
		where t.id = $1
		for update of t
	`, taskID).Scan(
		&task.ID,
		&task.Title,
		&task.Description,
		&task.Status,
		&task.Priority,
		&task.ProjectID,
		&task.AssigneeID,
		&task.CreatedBy,
		&task.DueDate,
		&task.CreatedAt,
		&task.UpdatedAt,
		&task.CompletedAt,
		&ownerID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Task{}, uuid.Nil, httpx.NotFoundError()
		}
		return Task{}, uuid.Nil, err
	}
	return normalizeTask(task), ownerID, nil
}
