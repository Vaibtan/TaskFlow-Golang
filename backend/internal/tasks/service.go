package tasks

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	"github.com/jackc/pgx/v5"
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
	db *pgxpool.Pool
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

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) List(ctx context.Context, identity auth.Identity, projectID uuid.UUID, filters map[string]string, page, limit int) ([]Task, int, error) {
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
		order by created_at desc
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

func (s *Service) Create(ctx context.Context, identity auth.Identity, projectID uuid.UUID, req CreateRequest) (Task, error) {
	if err := s.ensureProjectAccess(ctx, identity, projectID); err != nil {
		return Task{}, err
	}

	if fields := validateCreate(req); len(fields) > 0 {
		return Task{}, httpx.ValidationError(fields)
	}
	if err := s.validateAssigneeExists(ctx, req.AssigneeID); err != nil {
		return Task{}, err
	}

	task := Task{}
	err := s.db.QueryRow(ctx, `
		insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date)
		values ($1, nullif($2, ''), $3, $4, $5, $6, $7, $8)
		returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
		          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
	`,
		strings.TrimSpace(req.Title),
		strings.TrimSpace(req.Description),
		defaultStatus(req.Status),
		req.Priority,
		projectID,
		parseNullableUUID(req.AssigneeID),
		identity.UserID,
		parseNullableDate(req.DueDate),
	).Scan(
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

func (s *Service) Update(ctx context.Context, identity auth.Identity, taskID uuid.UUID, req UpdateRequest) (Task, error) {
	task, ownerID, err := s.loadTask(ctx, taskID)
	if err != nil {
		return Task{}, err
	}

	isOwner := ownerID == identity.UserID
	isAssignee := task.AssigneeID != nil && *task.AssigneeID == identity.UserID
	if !isOwner && (!isAssignee || !isStatusOnly(req)) {
		return Task{}, httpx.ForbiddenError()
	}

	if fields := validateUpdate(req, isOwner); len(fields) > 0 {
		return Task{}, httpx.ValidationError(fields)
	}
	if err := s.validateAssigneeExists(ctx, req.AssigneeID); err != nil {
		return Task{}, err
	}

	title := task.Title
	description := task.Description
	status := task.Status
	priority := task.Priority
	assigneeID := task.AssigneeID
	dueDate := task.DueDate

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

	err = s.db.QueryRow(ctx, `
		update tasks
		set title = $2,
		    description = nullif($3, ''),
		    status = $4,
		    priority = $5,
		    assignee_id = $6,
		    due_date = $7,
		    updated_at = now()
		where id = $1
		returning id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
		          coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
	`, taskID, title, description, status, priority, assigneeID, parseNullableDate(dueDate)).
		Scan(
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

func (s *Service) Delete(ctx context.Context, identity auth.Identity, taskID uuid.UUID) error {
	task, ownerID, err := s.loadTask(ctx, taskID)
	if err != nil {
		return err
	}

	if ownerID != identity.UserID && task.CreatedBy != identity.UserID {
		return httpx.ForbiddenError()
	}

	commandTag, err := s.db.Exec(ctx, `delete from tasks where id = $1`, taskID)
	if err != nil {
		return err
	}
	if commandTag.RowsAffected() == 0 {
		return httpx.NotFoundError()
	}
	return nil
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
				p.owner_id = $2 or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2)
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

func (s *Service) loadTask(ctx context.Context, taskID uuid.UUID) (Task, uuid.UUID, error) {
	var (
		task    Task
		ownerID uuid.UUID
	)
	err := s.db.QueryRow(ctx, `
		select t.id, t.title, coalesce(t.description, ''), t.status, t.priority, t.project_id, t.assignee_id, t.created_by,
		       coalesce(to_char(t.due_date, 'YYYY-MM-DD'), ''), t.created_at, t.updated_at, p.owner_id
		from tasks t
		join projects p on p.id = t.project_id
		where t.id = $1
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

func (s *Service) validateAssigneeExists(ctx context.Context, raw *string) error {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil
	}

	var exists bool
	if err := s.db.QueryRow(ctx, `select exists(select 1 from users where id = $1)`, strings.TrimSpace(*raw)).Scan(&exists); err != nil {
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
