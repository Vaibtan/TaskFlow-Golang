//go:build integration
// +build integration

package collab_test

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collab"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func authzPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TASKFLOW_TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable"
	}
	if err := db.RunMigrations(context.Background(), url); err != nil {
		t.Fatalf("migrations: %v", err)
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), `truncate table users cascade`); err != nil {
		t.Fatalf("truncate: %v", err)
	}
	return pool
}

func createUser(t *testing.T, pool *pgxpool.Pool, email string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := pool.QueryRow(context.Background(),
		`insert into users (name, email, password_hash) values ($1,$2,'x') returning id`,
		email, email).Scan(&id); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return id
}

func TestDBAuthorizerMirrorsProjectVisibility(t *testing.T) {
	pool := authzPool(t)
	ctx := context.Background()

	owner := createUser(t, pool, "owner@example.com")
	member := createUser(t, pool, "member@example.com")
	stranger := createUser(t, pool, "stranger@example.com")

	workspaceID, err := workspaces.EnsurePersonal(ctx, pool, owner)
	if err != nil {
		t.Fatalf("ensure personal workspace: %v", err)
	}

	var projectID uuid.UUID
	if err := pool.QueryRow(ctx,
		`insert into projects (name, owner_id, workspace_id) values ('P',$1,$2) returning id`,
		owner, workspaceID).Scan(&projectID); err != nil {
		t.Fatalf("create project: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`insert into workspace_members (workspace_id, user_id, role) values ($1,$2,'member')`,
		workspaceID, member); err != nil {
		t.Fatalf("add member: %v", err)
	}

	authz := collab.NewDBAuthorizer(pool)

	if err := authz.AuthorizeProject(ctx, owner, projectID.String()); err != nil {
		t.Fatalf("owner should be authorized, got %v", err)
	}
	if err := authz.AuthorizeProject(ctx, member, projectID.String()); err != nil {
		t.Fatalf("workspace member should be authorized, got %v", err)
	}

	err = authz.AuthorizeProject(ctx, stranger, projectID.String())
	if !isProtocolCode(err, collab.CodeForbidden) {
		t.Fatalf("stranger should be forbidden, got %v", err)
	}

	err = authz.AuthorizeProject(ctx, owner, uuid.New().String())
	if !isProtocolCode(err, collab.CodeNotFound) {
		t.Fatalf("missing project should be not_found, got %v", err)
	}

	err = authz.AuthorizeProject(ctx, owner, "not-a-uuid")
	if !isProtocolCode(err, collab.CodeNotFound) {
		t.Fatalf("invalid project id should be not_found, got %v", err)
	}
}

func isProtocolCode(err error, code string) bool {
	var pe *collab.ProtocolError
	return errors.As(err, &pe) && pe.Code == code
}
