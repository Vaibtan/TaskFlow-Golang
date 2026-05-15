package workspaces

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

type Service struct {
	db *pgxpool.Pool
}

type Workspace struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	OwnerID    uuid.UUID `json:"owner_id"`
	IsPersonal bool      `json:"is_personal"`
	Role       string    `json:"role"`
	CreatedAt  time.Time `json:"created_at"`
}

type ListResponse struct {
	Workspaces []Workspace `json:"workspaces"`
}

type CreateRequest struct {
	Name string `json:"name"`
}

type Member struct {
	UserID    uuid.UUID `json:"user_id"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	CreatedAt time.Time `json:"created_at"`
}

type MembersResponse struct {
	Members []Member `json:"members"`
}

type AddMemberRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

var assignableRoles = map[string]bool{
	"admin":  true,
	"member": true,
	"viewer": true,
}

type Invite struct {
	ID        uuid.UUID `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Status    string    `json:"status"`
	InvitedBy uuid.UUID `json:"invited_by"`
	CreatedAt time.Time `json:"created_at"`
}

type InvitesResponse struct {
	Invites []Invite `json:"invites"`
}

type CreateInviteRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// querier is the subset of pgx behaviour shared by *pgxpool.Pool and pgx.Tx,
// so personal-workspace provisioning can run inside or outside a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) List(ctx context.Context, identity auth.Identity) ([]Workspace, error) {
	if _, err := EnsurePersonal(ctx, s.db, identity.UserID); err != nil {
		return nil, err
	}

	rows, err := s.db.Query(ctx, `
		select w.id, w.name, w.owner_id, w.is_personal, m.role, w.created_at
		from workspace_members m
		join workspaces w on w.id = m.workspace_id
		where m.user_id = $1
		order by w.is_personal desc, w.created_at asc, w.id asc
	`, identity.UserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	workspaces := make([]Workspace, 0)
	for rows.Next() {
		var workspace Workspace
		if err := rows.Scan(
			&workspace.ID,
			&workspace.Name,
			&workspace.OwnerID,
			&workspace.IsPersonal,
			&workspace.Role,
			&workspace.CreatedAt,
		); err != nil {
			return nil, err
		}
		workspaces = append(workspaces, workspace)
	}
	return workspaces, rows.Err()
}

func (s *Service) Create(ctx context.Context, identity auth.Identity, req CreateRequest) (Workspace, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return Workspace{}, httpx.ValidationError(map[string]string{"name": "is required"})
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Workspace{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	var workspace Workspace
	if err = tx.QueryRow(ctx, `
		insert into workspaces (name, owner_id, is_personal)
		values ($1, $2, false)
		returning id, name, owner_id, is_personal, created_at
	`, name, identity.UserID).Scan(
		&workspace.ID,
		&workspace.Name,
		&workspace.OwnerID,
		&workspace.IsPersonal,
		&workspace.CreatedAt,
	); err != nil {
		return Workspace{}, err
	}

	if _, err = tx.Exec(ctx, `
		insert into workspace_members (workspace_id, user_id, role)
		values ($1, $2, 'owner')
	`, workspace.ID, identity.UserID); err != nil {
		return Workspace{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return Workspace{}, err
	}

	workspace.Role = "owner"
	return workspace, nil
}

func (s *Service) callerRole(ctx context.Context, workspaceID, userID uuid.UUID) (string, error) {
	var exists bool
	if err := s.db.QueryRow(ctx, `select exists(select 1 from workspaces where id = $1)`, workspaceID).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", httpx.NotFoundError()
	}

	var role string
	err := s.db.QueryRow(ctx, `
		select role from workspace_members where workspace_id = $1 and user_id = $2
	`, workspaceID, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.ForbiddenError()
	}
	if err != nil {
		return "", err
	}
	return role, nil
}

func (s *Service) Members(ctx context.Context, identity auth.Identity, workspaceID uuid.UUID) ([]Member, error) {
	if _, err := s.callerRole(ctx, workspaceID, identity.UserID); err != nil {
		return nil, err
	}

	rows, err := s.db.Query(ctx, `
		select m.user_id, u.name, u.email, m.role, m.created_at
		from workspace_members m
		join users u on u.id = m.user_id
		where m.workspace_id = $1
		order by m.created_at asc, u.name asc
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	members := make([]Member, 0)
	for rows.Next() {
		var member Member
		if err := rows.Scan(&member.UserID, &member.Name, &member.Email, &member.Role, &member.CreatedAt); err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, rows.Err()
}

func (s *Service) AddMember(ctx context.Context, identity auth.Identity, workspaceID uuid.UUID, req AddMemberRequest) (Member, error) {
	if err := s.requireManager(ctx, workspaceID, identity.UserID); err != nil {
		return Member{}, err
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	targetRole := strings.TrimSpace(req.Role)
	if targetRole == "" {
		targetRole = "member"
	}

	fields := make(map[string]string)
	if email == "" {
		fields["email"] = "is required"
	}
	if !assignableRoles[targetRole] {
		fields["role"] = "must be one of admin, member, or viewer"
	}
	if len(fields) > 0 {
		return Member{}, httpx.ValidationError(fields)
	}

	var member Member
	err := s.db.QueryRow(ctx, `select id, name, email from users where email = $1`, email).
		Scan(&member.UserID, &member.Name, &member.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, httpx.ValidationError(map[string]string{"email": "no registered user with this email"})
	}
	if err != nil {
		return Member{}, err
	}

	var ownerID uuid.UUID
	if err := s.db.QueryRow(ctx, `select owner_id from workspaces where id = $1`, workspaceID).Scan(&ownerID); err != nil {
		return Member{}, err
	}
	if member.UserID == ownerID {
		return Member{}, httpx.ValidationError(map[string]string{"email": "is the workspace owner"})
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Member{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	// The write is gated on the caller still holding a manager role within
	// the same statement, so a concurrent demotion after requireManager
	// cannot slip through (TOCTOU). No rows => caller is no longer a manager.
	err = tx.QueryRow(ctx, `
		insert into workspace_members (workspace_id, user_id, role)
		select $1, $2, $3
		where exists (
			select 1 from workspace_members cm
			where cm.workspace_id = $1 and cm.user_id = $4 and cm.role in ('owner', 'admin')
		)
		on conflict (workspace_id, user_id) do update set role = excluded.role
		returning role, created_at
	`, workspaceID, member.UserID, targetRole, identity.UserID).Scan(&member.Role, &member.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Member{}, httpx.ForbiddenError()
	}
	if err != nil {
		return Member{}, err
	}

	if err = events.RecordOutboxOnly(ctx, tx, events.AggregateWorkspace, workspaceID, "workspace.member_added", map[string]any{
		"workspace_id": workspaceID.String(),
		"user_id":      member.UserID.String(),
		"email":        member.Email,
		"role":         member.Role,
	}); err != nil {
		return Member{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return Member{}, err
	}
	return member, nil
}

func (s *Service) requireManager(ctx context.Context, workspaceID, userID uuid.UUID) error {
	role, err := s.callerRole(ctx, workspaceID, userID)
	if err != nil {
		return err
	}
	if role != "owner" && role != "admin" {
		return httpx.ForbiddenError()
	}
	return nil
}

func (s *Service) CreateInvite(ctx context.Context, identity auth.Identity, workspaceID uuid.UUID, req CreateInviteRequest) (Invite, error) {
	if err := s.requireManager(ctx, workspaceID, identity.UserID); err != nil {
		return Invite{}, err
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	role := strings.TrimSpace(req.Role)
	if role == "" {
		role = "member"
	}

	fields := make(map[string]string)
	if email == "" {
		fields["email"] = "is required"
	}
	if !assignableRoles[role] {
		fields["role"] = "must be one of admin, member, or viewer"
	}
	if len(fields) > 0 {
		return Invite{}, httpx.ValidationError(fields)
	}

	var registered bool
	if err := s.db.QueryRow(ctx, `select exists(select 1 from users where email = $1)`, email).Scan(&registered); err != nil {
		return Invite{}, err
	}
	if registered {
		return Invite{}, httpx.ValidationError(map[string]string{"email": "already a registered user; add as a member instead"})
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Invite{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(ctx)
		}
	}()

	// Gated on the caller still holding a manager role in the same
	// statement so a concurrent demotion cannot slip past requireManager.
	var invite Invite
	err = tx.QueryRow(ctx, `
		insert into workspace_invites (workspace_id, email, role, invited_by, status)
		select $1, $2, $3, $4, 'pending'
		where exists (
			select 1 from workspace_members cm
			where cm.workspace_id = $1 and cm.user_id = $4 and cm.role in ('owner', 'admin')
		)
		on conflict (workspace_id, email)
		do update set role = excluded.role, invited_by = excluded.invited_by, status = 'pending'
		returning id, email, role, status, invited_by, created_at
	`, workspaceID, email, role, identity.UserID).Scan(
		&invite.ID,
		&invite.Email,
		&invite.Role,
		&invite.Status,
		&invite.InvitedBy,
		&invite.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Invite{}, httpx.ForbiddenError()
	}
	if err != nil {
		return Invite{}, err
	}

	if err = events.RecordOutboxOnly(ctx, tx, events.AggregateWorkspace, workspaceID, "workspace.invite_created", map[string]any{
		"workspace_id": workspaceID.String(),
		"invite_id":    invite.ID.String(),
		"email":        invite.Email,
		"role":         invite.Role,
	}); err != nil {
		return Invite{}, err
	}

	if err = tx.Commit(ctx); err != nil {
		return Invite{}, err
	}
	return invite, nil
}

func (s *Service) ListInvites(ctx context.Context, identity auth.Identity, workspaceID uuid.UUID) ([]Invite, error) {
	if err := s.requireManager(ctx, workspaceID, identity.UserID); err != nil {
		return nil, err
	}

	rows, err := s.db.Query(ctx, `
		select id, email, role, status, invited_by, created_at
		from workspace_invites
		where workspace_id = $1
		order by created_at desc, id desc
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	invites := make([]Invite, 0)
	for rows.Next() {
		var invite Invite
		if err := rows.Scan(
			&invite.ID,
			&invite.Email,
			&invite.Role,
			&invite.Status,
			&invite.InvitedBy,
			&invite.CreatedAt,
		); err != nil {
			return nil, err
		}
		invites = append(invites, invite)
	}
	return invites, rows.Err()
}

// EnsurePersonal returns the id of the user's personal workspace, lazily
// creating it (and the owner membership) if it does not exist yet. It is
// idempotent and safe to call from seed flows, project creation, and reads.
func EnsurePersonal(ctx context.Context, db querier, userID uuid.UUID) (uuid.UUID, error) {
	var workspaceID uuid.UUID
	err := db.QueryRow(ctx, `
		select id from workspaces where owner_id = $1 and is_personal limit 1
	`, userID).Scan(&workspaceID)

	switch {
	case err == nil:
		// Workspace already exists; fall through to repair membership.
	case errors.Is(err, pgx.ErrNoRows):
		err = db.QueryRow(ctx, `
			insert into workspaces (name, owner_id, is_personal)
			select coalesce(u.name, 'My') || '''s Workspace', u.id, true
			from users u
			where u.id = $1
			on conflict (owner_id) where is_personal do nothing
			returning id
		`, userID).Scan(&workspaceID)
		if errors.Is(err, pgx.ErrNoRows) {
			// Lost the race; another caller created it. Re-read.
			if err := db.QueryRow(ctx, `
				select id from workspaces where owner_id = $1 and is_personal limit 1
			`, userID).Scan(&workspaceID); err != nil {
				return uuid.Nil, err
			}
		} else if err != nil {
			return uuid.Nil, err
		}
	default:
		return uuid.Nil, err
	}

	// Repair owner membership unconditionally so a personal workspace is
	// never left invisible after a partial failure on the creation path.
	if _, err := db.Exec(ctx, `
		insert into workspace_members (workspace_id, user_id, role)
		values ($1, $2, 'owner')
		on conflict (workspace_id, user_id) do nothing
	`, workspaceID, userID); err != nil {
		return uuid.Nil, err
	}
	return workspaceID, nil
}
