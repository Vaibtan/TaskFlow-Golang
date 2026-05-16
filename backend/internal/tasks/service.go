package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/dbtx"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	platformmetrics "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/metrics"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/tasks/rank"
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
	Rank        string     `json:"rank"`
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

// MoveRequest is the board move/reorder intent (decision #52). The
// client supplies the target status column and the neighbour tasks the
// moved task should land between; the server owns the canonical rank.
type MoveRequest struct {
	Status         string  `json:"status"`
	PreviousTaskID *string `json:"previous_task_id"`
	NextTaskID     *string `json:"next_task_id"`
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
		       coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at, rank
		from tasks `+where+`
		order by status, rank, created_at desc, id desc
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
		if e := lockProjectForUpdate(ctx, tx, projectID); e != nil {
			return Task{}, e
		}

		newRank, e := columnEndRank(ctx, tx, projectID, status)
		if e != nil {
			return Task{}, e
		}

		var created Task
		if e := tx.QueryRow(ctx, `
			insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date, completed_at, rank)
			values ($1, nullif($2, ''), $3, $4, $5, $6, $7, $8, $9, $10)
			returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
			          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at, rank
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
			newRank,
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
			&created.Rank,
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

	// Description is owned by the collaborative document path (decision
	// #57); it must never be written through PATCH.
	if req.Description != nil {
		return Task{}, httpx.ValidationError(map[string]string{
			"description": "must be updated via PUT /tasks/{id}/description",
		})
	}

	task, err = dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Task, error) {
		if _, e := lockTaskProjectForUpdate(ctx, tx, taskID); e != nil {
			return Task{}, e
		}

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
		status := current.Status
		priority := current.Priority
		assigneeID := current.AssigneeID
		dueDate := current.DueDate

		if req.Title != nil {
			title = strings.TrimSpace(*req.Title)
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
		rankValue := current.Rank
		if statusChanged {
			rankValue, e = columnEndRank(ctx, tx, current.ProjectID, status)
			if e != nil {
				return Task{}, e
			}
		}
		assigneeChanged := !sameOptionalUUID(current.AssigneeID, assigneeID)
		detailsChanged := title != current.Title ||
			priority != current.Priority ||
			!sameOptionalString(current.DueDate, normalizedDueDate)
		completedAt := completedAtForStatusChange(current.CompletedAt, previousStatus, status)

		var updated Task
		if e := tx.QueryRow(ctx, `
			update tasks
			set title = $2,
			    status = $3,
			    priority = $4,
			    assignee_id = $5,
			    due_date = $6,
			    completed_at = $7,
			    rank = $8,
			    updated_at = now()
			where id = $1
			returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
			          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at, rank
		`, taskID, title, status, priority, assigneeID, parseNullableDate(normalizedDueDate), completedAt, rankValue).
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
				&updated.Rank,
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

// Move changes a task's status column and/or position. The new rank is
// computed transactionally between the supplied neighbours. Concurrent
// moves in the same project serialize on the project row (the same row
// that gates the event sequence), so the second move reads the first's
// committed neighbour rank and produces a deterministic distinct rank.
func (s *Service) Move(ctx context.Context, identity auth.Identity, taskID uuid.UUID, req MoveRequest) (task Task, err error) {
	defer func() {
		s.telemetry.ObserveTaskMutation("move", platformmetrics.ResultLabel(err))
	}()

	if !validStatuses[req.Status] {
		return Task{}, httpx.ValidationError(map[string]string{"status": "is invalid"})
	}

	task, err = dbtx.InTx(ctx, s.db, func(tx pgx.Tx) (Task, error) {
		if _, e := lockTaskProjectForUpdate(ctx, tx, taskID); e != nil {
			return Task{}, e
		}

		current, ownerID, e := s.loadTaskForUpdate(ctx, tx, taskID)
		if e != nil {
			return Task{}, e
		}

		isOwner := ownerID == identity.UserID
		isAssignee := current.AssigneeID != nil && *current.AssigneeID == identity.UserID
		if !isOwner && !isAssignee {
			return Task{}, httpx.ForbiddenError()
		}

		// The moved task is placed immediately after `previous` (or at
		// the top of the column when previous is absent). `next` is
		// validated for a coherent request but the upper bound is the
		// live successor rank, not the client-supplied one: under
		// serialized concurrent moves the previously-committed move is
		// already the real successor, so each move gets a distinct rank.
		lower, e := s.neighbourRank(ctx, tx, req.PreviousTaskID, taskID, current.ProjectID, req.Status)
		if e != nil {
			return Task{}, e
		}
		if _, e := s.neighbourRank(ctx, tx, req.NextTaskID, taskID, current.ProjectID, req.Status); e != nil {
			return Task{}, e
		}
		hasLower := req.PreviousTaskID != nil && strings.TrimSpace(*req.PreviousTaskID) != ""

		upper, e := s.successorRank(ctx, tx, current.ProjectID, req.Status, taskID, lower, hasLower)
		if e != nil {
			return Task{}, e
		}

		newRank, e := rank.Between(lower, upper)
		if e != nil || len(newRank) > maxRankLength {
			// The gap is too dense (or degenerate): renumber the column
			// with fresh short ranks and take the moved task's slot.
			newRank, e = s.rebalanceColumn(ctx, tx, current.ProjectID, req.Status, taskID, req.PreviousTaskID, hasLower)
			if e != nil {
				return Task{}, e
			}
		}

		completedAt := completedAtForStatusChange(current.CompletedAt, current.Status, req.Status)

		var updated Task
		if e := tx.QueryRow(ctx, `
			update tasks
			set status = $2, rank = $3, completed_at = $4, updated_at = now()
			where id = $1
			returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
			          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at, rank
		`, taskID, req.Status, newRank, completedAt).Scan(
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
			&updated.Rank,
		); e != nil {
			return Task{}, e
		}

		updated = normalizeTask(updated)
		if current.Status != updated.Status {
			s.telemetry.ObserveTaskStatusTransition(current.Status, updated.Status)
		}
		if _, _, e := events.RecordProjectEvent(ctx, tx, events.TaskMoved(updated.ProjectID, identity.UserID, eventSnapshot(updated))); e != nil {
			return Task{}, e
		}
		return updated, nil
	})
	return task, err
}

// neighbourRank resolves the rank of an optional neighbour task. A nil
// or empty id means "no neighbour" (the column edge). The neighbour
// must belong to the same project and target status column and must not
// be the task being moved.
func (s *Service) neighbourRank(ctx context.Context, tx pgx.Tx, raw *string, movingID, projectID uuid.UUID, status string) (string, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return "", nil
	}
	id, err := uuid.Parse(strings.TrimSpace(*raw))
	if err != nil {
		return "", httpx.ValidationError(map[string]string{"neighbour": "is invalid"})
	}
	if id == movingID {
		return "", httpx.ValidationError(map[string]string{"neighbour": "cannot be the moved task"})
	}

	var (
		neighbourRank      string
		neighbourProject   uuid.UUID
		neighbourStatusVal string
	)
	if err := tx.QueryRow(ctx, `
		select rank, project_id, status from tasks where id = $1
	`, id).Scan(&neighbourRank, &neighbourProject, &neighbourStatusVal); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", httpx.ValidationError(map[string]string{"neighbour": "does not exist"})
		}
		return "", err
	}
	if neighbourProject != projectID || neighbourStatusVal != status {
		return "", httpx.ValidationError(map[string]string{"neighbour": "is not in the target column"})
	}
	return neighbourRank, nil
}

// maxRankLength bounds how long a computed rank may get before the
// column is rebalanced. Normal drag/drop keeps ranks short; only
// pathological repeated inserts into the same shrinking gap approach
// this, after which a one-time renumber resets the column cheaply.
const maxRankLength = 16

// rebalanceColumn reassigns fresh, evenly spaced short ranks to every
// task in the (project, status) column in their current order, splicing
// the moved task into its requested slot (immediately after `previous`,
// or at the top when there is no lower neighbour). It returns the rank
// assigned to the moved task; the caller's own UPDATE persists it along
// with the task's status. It must run on the move transaction (the
// project row is already locked, serializing concurrent rebalances).
func (s *Service) rebalanceColumn(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, status string, movingID uuid.UUID, previousID *string, hasLower bool) (string, error) {
	rows, err := tx.Query(ctx, `
		select id from tasks
		where project_id = $1 and status = $2 and id <> $3
		order by rank, created_at desc, id desc
	`, projectID, status, movingID)
	if err != nil {
		return "", err
	}
	others := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return "", err
		}
		others = append(others, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", err
	}

	insertAt := 0
	if hasLower {
		prev, err := uuid.Parse(strings.TrimSpace(*previousID))
		if err != nil {
			return "", httpx.ValidationError(map[string]string{"neighbour": "is invalid"})
		}
		for i, id := range others {
			if id == prev {
				insertAt = i + 1
				break
			}
		}
	}

	final := make([]uuid.UUID, 0, len(others)+1)
	final = append(final, others[:insertAt]...)
	final = append(final, movingID)
	final = append(final, others[insertAt:]...)

	// Clear current ranks first so the unique rank index cannot reject
	// transient swaps while the column is being renumbered.
	for i, id := range final {
		tempRank := fmt.Sprintf("~rebalance-%06d-%s", i, id.String())
		if _, err := tx.Exec(ctx, `update tasks set rank = $2 where id = $1`, id, tempRank); err != nil {
			return "", err
		}
	}

	ranks := spacedRanks(len(final))
	for i, id := range final {
		if id == movingID {
			continue
		}
		if _, err := tx.Exec(ctx, `update tasks set rank = $2 where id = $1`, id, ranks[i]); err != nil {
			return "", err
		}
	}
	return ranks[insertAt], nil
}

// spacedRanks returns n strictly increasing, equal-length, gapped ranks
// (fixed-width decimal, a valid base-36 subset) so future inserts have
// room without immediately needing another rebalance.
func spacedRanks(n int) []string {
	const gap = 1000
	width := len(strconv.Itoa(n * gap))
	ranks := make([]string, n)
	for i := range ranks {
		ranks[i] = fmt.Sprintf("%0*d", width, (i+1)*gap)
	}
	return ranks
}

// successorRank returns the smallest rank in the (project, status)
// column that sorts after the lower bound, excluding the task being
// moved. An empty result means the task lands at the end of the column.
// It must run on the move transaction so it observes ranks committed by
// an earlier serialized move into the same gap.
func (s *Service) successorRank(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, status string, movingID uuid.UUID, lower string, hasLower bool) (string, error) {
	query := `
		select coalesce(min(rank), '')
		from tasks
		where project_id = $1 and status = $2 and id <> $3
	`
	args := []any{projectID, status, movingID}
	if hasLower {
		query += ` and rank > $4`
		args = append(args, lower)
	}

	var upper string
	if err := tx.QueryRow(ctx, query, args...).Scan(&upper); err != nil {
		return "", err
	}
	return upper, nil
}

func (s *Service) Delete(ctx context.Context, identity auth.Identity, taskID uuid.UUID) (err error) {
	defer func() {
		s.telemetry.ObserveTaskMutation("delete", platformmetrics.ResultLabel(err))
	}()

	return dbtx.WithTx(ctx, s.db, func(tx pgx.Tx) error {
		if _, e := lockTaskProjectForUpdate(ctx, tx, taskID); e != nil {
			return e
		}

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
		Rank:       task.Rank,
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
		&task.Rank,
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

// lockProjectForUpdate serializes rank allocation and project event
// sequencing for writes that already know their project. All task writes
// that may emit project events lock the project before locking task rows
// to avoid deadlock cycles during column rebalances.
func lockProjectForUpdate(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	var lockedID uuid.UUID
	if err := tx.QueryRow(ctx, `select id from projects where id = $1 for update`, projectID).Scan(&lockedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFoundError()
		}
		return err
	}
	return nil
}

func lockTaskProjectForUpdate(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) (uuid.UUID, error) {
	var projectID uuid.UUID
	if err := tx.QueryRow(ctx, `
		select p.id
		from tasks t
		join projects p on p.id = t.project_id
		where t.id = $1
		for update of p
	`, taskID).Scan(&projectID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, httpx.NotFoundError()
		}
		return uuid.Nil, err
	}
	return projectID, nil
}

// columnEndRank returns a rank that sorts after every task currently in
// the (projectID, status) column, so a new/appended task lands at the
// bottom of that column. It must run on the same tx as the write so the
// max it reads is consistent with the row it will insert.
func columnEndRank(ctx context.Context, q rowQueryer, projectID uuid.UUID, status string) (string, error) {
	var maxRank string
	if err := q.QueryRow(ctx, `
		select coalesce(max(rank), '') from tasks where project_id = $1 and status = $2
	`, projectID, status).Scan(&maxRank); err != nil {
		return "", err
	}
	return rank.Between(maxRank, "")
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
		       coalesce(to_char(t.due_date, 'YYYY-MM-DD'), ''), t.created_at, t.updated_at, t.rank, t.completed_at, p.owner_id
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
		&task.Rank,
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
