package projects

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db *pgxpool.Pool
}

type Project struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	OwnerID     uuid.UUID `json:"owner_id"`
	CreatedAt   time.Time `json:"created_at"`
}

type TaskSummary struct {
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

type ProjectDetail struct {
	ID          uuid.UUID     `json:"id"`
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	OwnerID     uuid.UUID     `json:"owner_id"`
	CreatedAt   time.Time     `json:"created_at"`
	Tasks       []TaskSummary `json:"tasks"`
}

type Meta struct {
	Page  int `json:"page"`
	Limit int `json:"limit"`
	Total int `json:"total"`
}

type ListResponse struct {
	Projects []Project `json:"projects"`
	Meta     Meta      `json:"meta"`
}

type UpsertRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type StatsResponse struct {
	ByStatus   map[string]int    `json:"by_status"`
	ByAssignee []AssigneeSummary `json:"by_assignee"`
}

type AssigneeSummary struct {
	AssigneeID *uuid.UUID `json:"assignee_id"`
	Name       string     `json:"name"`
	Count      int        `json:"count"`
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) List(ctx context.Context, identity auth.Identity, page, limit int) ([]Project, int, error) {
	var total int
	err := s.db.QueryRow(ctx, `
		select count(*)
		from projects p
		where p.owner_id = $1
		   or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $1)
	`, identity.UserID).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	rows, err := s.db.Query(ctx, `
		select p.id, p.name, coalesce(p.description, ''), p.owner_id, p.created_at
		from projects p
		where p.owner_id = $1
		   or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $1)
		order by p.created_at desc
		limit $2 offset $3
	`, identity.UserID, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	projects := make([]Project, 0)
	for rows.Next() {
		var project Project
		if err := rows.Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.CreatedAt); err != nil {
			return nil, 0, err
		}
		projects = append(projects, project)
	}

	return projects, total, rows.Err()
}

func (s *Service) Create(ctx context.Context, identity auth.Identity, req UpsertRequest) (Project, error) {
	if fields := validateProject(req); len(fields) > 0 {
		return Project{}, httpx.ValidationError(fields)
	}

	var project Project
	err := s.db.QueryRow(ctx, `
		insert into projects (name, description, owner_id)
		values ($1, nullif($2, ''), $3)
		returning id, name, coalesce(description, ''), owner_id, created_at
	`, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), identity.UserID).
		Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.CreatedAt)
	return project, err
}

func (s *Service) Detail(ctx context.Context, identity auth.Identity, projectID uuid.UUID) (ProjectDetail, error) {
	project, err := s.loadProject(ctx, identity, projectID)
	if err != nil {
		return ProjectDetail{}, err
	}

	rows, err := s.db.Query(ctx, `
		select id, title, coalesce(description, ''), status, priority, project_id, assignee_id, created_by,
		       coalesce(to_char(due_date, 'YYYY-MM-DD'), ''), created_at, updated_at
		from tasks
		where project_id = $1
		order by created_at desc
	`, projectID)
	if err != nil {
		return ProjectDetail{}, err
	}
	defer rows.Close()

	tasks := make([]TaskSummary, 0)
	for rows.Next() {
		var task TaskSummary
		if err := rows.Scan(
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
		); err != nil {
			return ProjectDetail{}, err
		}
		if task.DueDate != nil && *task.DueDate == "" {
			task.DueDate = nil
		}
		tasks = append(tasks, task)
	}

	return ProjectDetail{
		ID:          project.ID,
		Name:        project.Name,
		Description: project.Description,
		OwnerID:     project.OwnerID,
		CreatedAt:   project.CreatedAt,
		Tasks:       tasks,
	}, rows.Err()
}

func (s *Service) Update(ctx context.Context, identity auth.Identity, projectID uuid.UUID, req UpsertRequest) (Project, error) {
	project, err := s.loadProject(ctx, identity, projectID)
	if err != nil {
		return Project{}, err
	}
	if project.OwnerID != identity.UserID {
		return Project{}, httpx.ForbiddenError()
	}
	if fields := validateProject(req); len(fields) > 0 {
		return Project{}, httpx.ValidationError(fields)
	}

	err = s.db.QueryRow(ctx, `
		update projects
		set name = $2, description = nullif($3, '')
		where id = $1
		returning id, name, coalesce(description, ''), owner_id, created_at
	`, projectID, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description)).
		Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.CreatedAt)
	return project, err
}

func (s *Service) Delete(ctx context.Context, identity auth.Identity, projectID uuid.UUID) error {
	project, err := s.loadProject(ctx, identity, projectID)
	if err != nil {
		return err
	}
	if project.OwnerID != identity.UserID {
		return httpx.ForbiddenError()
	}

	commandTag, err := s.db.Exec(ctx, `delete from projects where id = $1`, projectID)
	if err != nil {
		return err
	}
	if commandTag.RowsAffected() == 0 {
		return httpx.NotFoundError()
	}
	return nil
}

func (s *Service) Stats(ctx context.Context, identity auth.Identity, projectID uuid.UUID) (StatsResponse, error) {
	if _, err := s.loadProject(ctx, identity, projectID); err != nil {
		return StatsResponse{}, err
	}

	stats := StatsResponse{ByStatus: map[string]int{"todo": 0, "in_progress": 0, "done": 0}}

	statusRows, err := s.db.Query(ctx, `select status, count(*) from tasks where project_id = $1 group by status`, projectID)
	if err != nil {
		return StatsResponse{}, err
	}
	defer statusRows.Close()

	for statusRows.Next() {
		var status string
		var count int
		if err := statusRows.Scan(&status, &count); err != nil {
			return StatsResponse{}, err
		}
		stats.ByStatus[status] = count
	}
	if err := statusRows.Err(); err != nil {
		return StatsResponse{}, err
	}

	assigneeRows, err := s.db.Query(ctx, `
		select t.assignee_id, coalesce(u.name, 'Unassigned'), count(*)
		from tasks t
		left join users u on u.id = t.assignee_id
		where t.project_id = $1
		group by t.assignee_id, u.name
		order by count(*) desc, u.name asc
	`, projectID)
	if err != nil {
		return StatsResponse{}, err
	}
	defer assigneeRows.Close()

	for assigneeRows.Next() {
		var item AssigneeSummary
		if err := assigneeRows.Scan(&item.AssigneeID, &item.Name, &item.Count); err != nil {
			return StatsResponse{}, err
		}
		stats.ByAssignee = append(stats.ByAssignee, item)
	}
	if err := assigneeRows.Err(); err != nil {
		return StatsResponse{}, err
	}

	return stats, nil
}

func (s *Service) loadProject(ctx context.Context, identity auth.Identity, projectID uuid.UUID) (Project, error) {
	var (
		project   Project
		isVisible bool
	)
	err := s.db.QueryRow(ctx, `
		select p.id, p.name, coalesce(p.description, ''), p.owner_id, p.created_at,
		       (p.owner_id = $2 or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2))
		from projects p
		where p.id = $1
	`, projectID, identity.UserID).Scan(
		&project.ID,
		&project.Name,
		&project.Description,
		&project.OwnerID,
		&project.CreatedAt,
		&isVisible,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Project{}, httpx.NotFoundError()
		}
		return Project{}, err
	}
	if !isVisible {
		return Project{}, httpx.ForbiddenError()
	}
	return project, nil
}

func validateProject(req UpsertRequest) map[string]string {
	fields := make(map[string]string)
	if strings.TrimSpace(req.Name) == "" {
		fields["name"] = "is required"
	}
	return fields
}
