package collab

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DBAuthorizer authorizes project subscriptions using the same visibility
// rule as the REST project read path: owner, any workspace member, or a
// task assignee. Keeping one predicate avoids realtime access drifting
// from REST access.
type DBAuthorizer struct {
	db *pgxpool.Pool
}

func NewDBAuthorizer(db *pgxpool.Pool) *DBAuthorizer {
	return &DBAuthorizer{db: db}
}

func (a *DBAuthorizer) AuthorizeProject(ctx context.Context, userID uuid.UUID, projectID string) error {
	pid, err := uuid.Parse(projectID)
	if err != nil {
		return NewProtocolError(CodeNotFound, "unknown project")
	}

	var visible bool
	err = a.db.QueryRow(ctx, `
		select (p.owner_id = $2
		        or exists(select 1 from workspace_members m where m.workspace_id = p.workspace_id and m.user_id = $2)
		        or exists(select 1 from tasks t where t.project_id = p.id and t.assignee_id = $2))
		from projects p
		where p.id = $1
	`, pid, userID).Scan(&visible)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return NewProtocolError(CodeNotFound, "unknown project")
		}
		return fmt.Errorf("authorize project subscription: %w", err)
	}
	if !visible {
		return NewProtocolError(CodeForbidden, "no access to project")
	}
	return nil
}
