package projects

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
	platformmetrics "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/metrics"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	db        *pgxpool.Pool
	telemetry platformmetrics.DomainRecorder
}

type Project struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	OwnerID     uuid.UUID `json:"owner_id"`
	WorkspaceID uuid.UUID `json:"workspace_id"`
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
	WorkspaceID uuid.UUID     `json:"workspace_id"`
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
	Name        string  `json:"name"`
	Description string  `json:"description"`
	WorkspaceID *string `json:"workspace_id"`
}

type StatsResponse struct {
	ByStatus   map[string]int    `json:"by_status"`
	ByAssignee []AssigneeSummary `json:"by_assignee"`
}

type InsightsResponse struct {
	Summary            InsightsSummary    `json:"summary"`
	ByStatus           map[string]int     `json:"by_status"`
	ByPriority         map[string]int     `json:"by_priority"`
	WorkloadByAssignee []AssigneeWorkload `json:"workload_by_assignee"`
	Throughput         []ThroughputPoint  `json:"throughput"`
	RecentActivity     []ActivityItem     `json:"recent_activity"`
}

type InsightsSummary struct {
	TotalTasks           int     `json:"total_tasks"`
	OverdueTasks         int     `json:"overdue_tasks"`
	CompletedInWindow    int     `json:"completed_in_window"`
	AverageCycleTimeDays float64 `json:"average_cycle_time_days"`
}

type AssigneeSummary struct {
	AssigneeID *uuid.UUID `json:"assignee_id"`
	Name       string     `json:"name"`
	Count      int        `json:"count"`
}

type AssigneeWorkload struct {
	AssigneeID *uuid.UUID `json:"assignee_id"`
	Name       string     `json:"name"`
	Total      int        `json:"total"`
	Overdue    int        `json:"overdue"`
}

type ThroughputPoint struct {
	Date      string `json:"date"`
	Completed int    `json:"completed"`
}

type ActivityItem struct {
	ID         uuid.UUID  `json:"id"`
	TaskID     *uuid.UUID `json:"task_id"`
	EventType  string     `json:"event_type"`
	TaskTitle  string     `json:"task_title"`
	ActorID    *uuid.UUID `json:"actor_id"`
	ActorName  string     `json:"actor_name"`
	FromStatus *string    `json:"from_status"`
	ToStatus   *string    `json:"to_status"`
	OccurredAt time.Time  `json:"occurred_at"`
}

func NewService(db *pgxpool.Pool, telemetry platformmetrics.DomainRecorder) *Service {
	if telemetry == nil {
		telemetry = platformmetrics.NewNoopDomainRecorder()
	}

	return &Service{db: db, telemetry: telemetry}
}

func (s *Service) List(ctx context.Context, identity auth.Identity, page, limit int) ([]Project, int, error) {
	var total int
	err := s.db.QueryRow(ctx, `
		select count(*)
		from projects p
		where p.owner_id = $1
		   or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $1)
		   or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $1)
	`, identity.UserID).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	rows, err := s.db.Query(ctx, `
		select p.id, p.name, coalesce(p.description, ''), p.owner_id, p.workspace_id, p.created_at
		from projects p
		where p.owner_id = $1
		   or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $1)
		   or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $1)
		order by p.created_at desc, p.id desc
		limit $2 offset $3
	`, identity.UserID, limit, (page-1)*limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	projects := make([]Project, 0)
	for rows.Next() {
		var project Project
		if err := rows.Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.WorkspaceID, &project.CreatedAt); err != nil {
			return nil, 0, err
		}
		projects = append(projects, project)
	}

	return projects, total, rows.Err()
}

func (s *Service) Create(ctx context.Context, identity auth.Identity, req UpsertRequest) (project Project, err error) {
	defer func() {
		s.telemetry.ObserveProjectMutation("create", platformmetrics.ResultLabel(err))
	}()

	if fields := validateProject(req); len(fields) > 0 {
		return Project{}, httpx.ValidationError(fields)
	}

	workspaceID, err := s.resolveWorkspace(ctx, identity, req.WorkspaceID)
	if err != nil {
		return Project{}, err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	if err = tx.QueryRow(ctx, `
		insert into projects (name, description, owner_id, workspace_id)
		values ($1, nullif($2, ''), $3, $4)
		returning id, name, coalesce(description, ''), owner_id, workspace_id, created_at
	`, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), identity.UserID, workspaceID).
		Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.WorkspaceID, &project.CreatedAt); err != nil {
		return Project{}, err
	}

	if err = events.RecordOutboxOnly(ctx, tx, events.AggregateProject, project.ID, "project.created", map[string]any{
		"project_id":   project.ID.String(),
		"name":         project.Name,
		"workspace_id": project.WorkspaceID.String(),
		"owner_id":     project.OwnerID.String(),
	}); err != nil {
		return Project{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return Project{}, err
	}
	return project, nil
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
		order by created_at desc, id desc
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
		WorkspaceID: project.WorkspaceID,
		CreatedAt:   project.CreatedAt,
		Tasks:       tasks,
	}, rows.Err()
}

func (s *Service) Update(ctx context.Context, identity auth.Identity, projectID uuid.UUID, req UpsertRequest) (project Project, err error) {
	defer func() {
		s.telemetry.ObserveProjectMutation("update", platformmetrics.ResultLabel(err))
	}()

	project, err = s.loadProject(ctx, identity, projectID)
	if err != nil {
		return Project{}, err
	}
	if project.OwnerID != identity.UserID {
		return Project{}, httpx.ForbiddenError()
	}
	if fields := validateProject(req); len(fields) > 0 {
		return Project{}, httpx.ValidationError(fields)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Project{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	if err = tx.QueryRow(ctx, `
		update projects
		set name = $2, description = nullif($3, '')
		where id = $1
		returning id, name, coalesce(description, ''), owner_id, workspace_id, created_at
	`, projectID, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description)).
		Scan(&project.ID, &project.Name, &project.Description, &project.OwnerID, &project.WorkspaceID, &project.CreatedAt); err != nil {
		return Project{}, err
	}

	if _, _, err = events.RecordProjectEvent(ctx, tx, events.ProjectEvent{
		ProjectID: project.ID,
		Type:      "project.updated",
		ActorID:   &identity.UserID,
		Payload: map[string]any{
			"project_id":  project.ID.String(),
			"name":        project.Name,
			"description": project.Description,
		},
	}); err != nil {
		return Project{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return Project{}, err
	}
	return project, nil
}

func (s *Service) Delete(ctx context.Context, identity auth.Identity, projectID uuid.UUID) (err error) {
	defer func() {
		s.telemetry.ObserveProjectMutation("delete", platformmetrics.ResultLabel(err))
	}()

	project, err := s.loadProject(ctx, identity, projectID)
	if err != nil {
		return err
	}
	if project.OwnerID != identity.UserID {
		return httpx.ForbiddenError()
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	commandTag, err := tx.Exec(ctx, `delete from projects where id = $1`, projectID)
	if err != nil {
		return err
	}
	if commandTag.RowsAffected() == 0 {
		return httpx.NotFoundError()
	}

	// project.deleted goes to the outbox (not project_events): the
	// project_events stream is FK-scoped to the project and would be
	// cascade-deleted with it, so a relayable outbox record is correct.
	if err = events.RecordOutboxOnly(ctx, tx, events.AggregateProject, projectID, "project.deleted", map[string]any{
		"project_id":   projectID.String(),
		"workspace_id": project.WorkspaceID.String(),
	}); err != nil {
		return err
	}

	return tx.Commit(ctx)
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

func (s *Service) Insights(ctx context.Context, identity auth.Identity, projectID uuid.UUID, window time.Duration) (InsightsResponse, error) {
	if _, err := s.loadProject(ctx, identity, projectID); err != nil {
		return InsightsResponse{}, err
	}

	since := time.Now().Add(-window)
	response := InsightsResponse{
		ByStatus:   map[string]int{"todo": 0, "in_progress": 0, "done": 0},
		ByPriority: map[string]int{"low": 0, "medium": 0, "high": 0},
	}

	if err := s.db.QueryRow(ctx, `
		select
			count(*),
			count(*) filter (where due_date < current_date and status <> 'done'),
			count(*) filter (where completed_at is not null and completed_at >= $2),
			coalesce(avg(extract(epoch from (completed_at - created_at)) / 86400.0)
				filter (where completed_at is not null and completed_at >= $2), 0)
		from tasks
		where project_id = $1
	`, projectID, since).Scan(
		&response.Summary.TotalTasks,
		&response.Summary.OverdueTasks,
		&response.Summary.CompletedInWindow,
		&response.Summary.AverageCycleTimeDays,
	); err != nil {
		return InsightsResponse{}, err
	}

	statusRows, err := s.db.Query(ctx, `select status, count(*) from tasks where project_id = $1 group by status`, projectID)
	if err != nil {
		return InsightsResponse{}, err
	}
	defer statusRows.Close()
	for statusRows.Next() {
		var status string
		var count int
		if err := statusRows.Scan(&status, &count); err != nil {
			return InsightsResponse{}, err
		}
		response.ByStatus[status] = count
	}
	if err := statusRows.Err(); err != nil {
		return InsightsResponse{}, err
	}

	priorityRows, err := s.db.Query(ctx, `select priority, count(*) from tasks where project_id = $1 group by priority`, projectID)
	if err != nil {
		return InsightsResponse{}, err
	}
	defer priorityRows.Close()
	for priorityRows.Next() {
		var priority string
		var count int
		if err := priorityRows.Scan(&priority, &count); err != nil {
			return InsightsResponse{}, err
		}
		response.ByPriority[priority] = count
	}
	if err := priorityRows.Err(); err != nil {
		return InsightsResponse{}, err
	}

	workloadRows, err := s.db.Query(ctx, `
		select t.assignee_id, coalesce(u.name, 'Unassigned'), count(*),
		       count(*) filter (where t.due_date < current_date and t.status <> 'done')
		from tasks t
		left join users u on u.id = t.assignee_id
		where t.project_id = $1
		group by t.assignee_id, u.name
		order by count(*) desc, u.name asc
	`, projectID)
	if err != nil {
		return InsightsResponse{}, err
	}
	defer workloadRows.Close()
	for workloadRows.Next() {
		var item AssigneeWorkload
		if err := workloadRows.Scan(&item.AssigneeID, &item.Name, &item.Total, &item.Overdue); err != nil {
			return InsightsResponse{}, err
		}
		response.WorkloadByAssignee = append(response.WorkloadByAssignee, item)
	}
	if err := workloadRows.Err(); err != nil {
		return InsightsResponse{}, err
	}

	throughputRows, err := s.db.Query(ctx, `
		select to_char(date_trunc('day', completed_at), 'YYYY-MM-DD'), count(*)
		from tasks
		where project_id = $1 and completed_at is not null and completed_at >= $2
		group by 1
		order by 1 asc
	`, projectID, since)
	if err != nil {
		return InsightsResponse{}, err
	}
	defer throughputRows.Close()
	for throughputRows.Next() {
		var point ThroughputPoint
		if err := throughputRows.Scan(&point.Date, &point.Completed); err != nil {
			return InsightsResponse{}, err
		}
		response.Throughput = append(response.Throughput, point)
	}
	if err := throughputRows.Err(); err != nil {
		return InsightsResponse{}, err
	}

	activityRows, err := s.db.Query(ctx, `
		select e.id, e.task_id, e.event_type, coalesce(e.metadata->>'task_title', 'Task'),
		       e.actor_id, coalesce(u.name, 'System'), e.from_status, e.to_status, e.occurred_at
		from task_events e
		left join users u on u.id = e.actor_id
		where e.project_id = $1 and e.occurred_at >= $2
		order by e.occurred_at desc
		limit 10
	`, projectID, since)
	if err != nil {
		return InsightsResponse{}, err
	}
	defer activityRows.Close()
	for activityRows.Next() {
		var item ActivityItem
		if err := activityRows.Scan(
			&item.ID,
			&item.TaskID,
			&item.EventType,
			&item.TaskTitle,
			&item.ActorID,
			&item.ActorName,
			&item.FromStatus,
			&item.ToStatus,
			&item.OccurredAt,
		); err != nil {
			return InsightsResponse{}, err
		}
		response.RecentActivity = append(response.RecentActivity, item)
	}
	if err := activityRows.Err(); err != nil {
		return InsightsResponse{}, err
	}

	return response, nil
}

// resolveWorkspace returns the workspace a new project should belong to.
// When no workspace is supplied it defaults to the caller's personal
// workspace. An explicit workspace requires the caller to be an
// owner/admin/member of it; viewers and non-members cannot create projects.
func (s *Service) resolveWorkspace(ctx context.Context, identity auth.Identity, rawWorkspaceID *string) (uuid.UUID, error) {
	if rawWorkspaceID == nil || strings.TrimSpace(*rawWorkspaceID) == "" {
		return workspaces.EnsurePersonal(ctx, s.db, identity.UserID)
	}

	workspaceID, err := uuid.Parse(strings.TrimSpace(*rawWorkspaceID))
	if err != nil {
		return uuid.Nil, httpx.ValidationError(map[string]string{"workspace_id": "is invalid"})
	}

	var exists bool
	if err := s.db.QueryRow(ctx, `select exists(select 1 from workspaces where id = $1)`, workspaceID).Scan(&exists); err != nil {
		return uuid.Nil, err
	}
	if !exists {
		return uuid.Nil, httpx.NotFoundError()
	}

	var allowed bool
	if err := s.db.QueryRow(ctx, `
		select exists(
			select 1 from workspace_members
			where workspace_id = $1 and user_id = $2 and role in ('owner', 'admin', 'member')
		)
	`, workspaceID, identity.UserID).Scan(&allowed); err != nil {
		return uuid.Nil, err
	}
	if !allowed {
		return uuid.Nil, httpx.ForbiddenError()
	}
	return workspaceID, nil
}

type ProjectEventItem struct {
	ID         uuid.UUID       `json:"id"`
	Sequence   int64           `json:"sequence"`
	EventType  string          `json:"event_type"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	Payload    json.RawMessage `json:"payload"`
	OccurredAt time.Time       `json:"occurred_at"`
}

type EventsMeta struct {
	After          int64 `json:"after"`
	Limit          int   `json:"limit"`
	Count          int   `json:"count"`
	LatestSequence int64 `json:"latest_sequence"`
}

type EventsResponse struct {
	Events []ProjectEventItem `json:"events"`
	Meta   EventsMeta         `json:"meta"`
}

// Events returns the project's durable replay stream after a last-seen
// sequence, ordered ascending. Access mirrors normal project visibility.
func (s *Service) Events(ctx context.Context, identity auth.Identity, projectID uuid.UUID, after int64, limit int) (EventsResponse, error) {
	if _, err := s.loadProject(ctx, identity, projectID); err != nil {
		return EventsResponse{}, err
	}

	var latest int64
	if err := s.db.QueryRow(ctx, `
		select coalesce(max(sequence), 0) from project_events where project_id = $1
	`, projectID).Scan(&latest); err != nil {
		return EventsResponse{}, err
	}

	rows, err := s.db.Query(ctx, `
		select id, sequence, event_type, actor_id, payload, occurred_at
		from project_events
		where project_id = $1 and sequence > $2
		order by sequence asc
		limit $3
	`, projectID, after, limit)
	if err != nil {
		return EventsResponse{}, err
	}
	defer rows.Close()

	items := make([]ProjectEventItem, 0)
	for rows.Next() {
		var item ProjectEventItem
		if err := rows.Scan(
			&item.ID,
			&item.Sequence,
			&item.EventType,
			&item.ActorID,
			&item.Payload,
			&item.OccurredAt,
		); err != nil {
			return EventsResponse{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return EventsResponse{}, err
	}

	return EventsResponse{
		Events: items,
		Meta:   EventsMeta{After: after, Limit: limit, Count: len(items), LatestSequence: latest},
	}, nil
}

func (s *Service) loadProject(ctx context.Context, identity auth.Identity, projectID uuid.UUID) (Project, error) {
	var (
		project   Project
		isVisible bool
	)
	err := s.db.QueryRow(ctx, `
		select p.id, p.name, coalesce(p.description, ''), p.owner_id, p.workspace_id, p.created_at,
		       (p.owner_id = $2
		        or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $2)
		        or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2))
		from projects p
		where p.id = $1
	`, projectID, identity.UserID).Scan(
		&project.ID,
		&project.Name,
		&project.Description,
		&project.OwnerID,
		&project.WorkspaceID,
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
