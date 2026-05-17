//go:build integration
// +build integration

package collabdoc_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collabdoc"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
)

func docPool(t *testing.T) *pgxpool.Pool {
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
	// No truncate: every fixture uses a unique email/workspace/task, so
	// tests are isolated by construction and don't contend with other
	// integration packages over a shared `truncate ... cascade`.
	return pool
}

// seedTask creates owner -> personal workspace -> project -> task and
// returns the owner identity and the task id.
func seedTask(t *testing.T, pool *pgxpool.Pool, description string) (auth.Identity, uuid.UUID) {
	t.Helper()
	ctx := context.Background()

	email := "owner-" + uuid.NewString() + "@example.com"
	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx,
		`insert into users (name, email, password_hash) values ('Owner',$1,'x') returning id`,
		email,
	).Scan(&ownerID); err != nil {
		t.Fatalf("create user: %v", err)
	}
	workspaceID, err := workspaces.EnsurePersonal(ctx, pool, ownerID)
	if err != nil {
		t.Fatalf("ensure personal workspace: %v", err)
	}
	var projectID uuid.UUID
	if err := pool.QueryRow(ctx,
		`insert into projects (name, owner_id, workspace_id) values ('P',$1,$2) returning id`,
		ownerID, workspaceID).Scan(&projectID); err != nil {
		t.Fatalf("create project: %v", err)
	}
	var taskID uuid.UUID
	if err := pool.QueryRow(ctx, `
		insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, rank)
		values ('T',$1,'todo','medium',$2,$3,$3,'000001') returning id
	`, description, projectID, ownerID).Scan(&taskID); err != nil {
		t.Fatalf("create task: %v", err)
	}
	return auth.Identity{UserID: ownerID, Email: email}, taskID
}

func TestAppendPersistsOpaqueUpdateAndLoadReplays(t *testing.T) {
	pool := docPool(t)
	svc := collabdoc.NewService(pool)
	identity, taskID := seedTask(t, pool, "seed body")
	ctx := context.Background()

	doc, err := svc.Append(ctx, identity, taskID, collabdoc.AppendRequest{
		Kind:         "yjs",
		Payload:      []byte{0x01, 0x02, 0x03},
		Text:         "next body",
		SnapshotKind: "yjs",
		Snapshot:     []byte{0x09, 0x09},
	})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if doc.Version != 1 {
		t.Fatalf("version after first append = %d, want 1", doc.Version)
	}
	if doc.Text != "next body" {
		t.Fatalf("projection = %q, want %q", doc.Text, "next body")
	}

	state, err := svc.Load(ctx, identity, taskID, 0)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if state.SnapshotFallback {
		t.Fatalf("expected replay (not snapshot fallback) for afterSeq 0 within tail")
	}
	if state.Version != 1 || state.Text != "next body" {
		t.Fatalf("state = {version %d text %q}, want {1 'next body'}", state.Version, state.Text)
	}
	if state.SnapshotKind != "yjs" || string(state.Snapshot) != "\x09\x09" || state.SnapshotVersion != 1 {
		t.Fatalf("snapshot = {kind %q version %d payload %v}, want {yjs 1 [9 9]}", state.SnapshotKind, state.SnapshotVersion, state.Snapshot)
	}
	if len(state.Updates) != 1 {
		t.Fatalf("expected 1 replayed update, got %d", len(state.Updates))
	}
	u := state.Updates[0]
	if u.Seq != 1 || u.Kind != "yjs" || string(u.Payload) != "\x01\x02\x03" {
		t.Fatalf("update = {seq %d kind %q payload %v}, want {1 yjs [1 2 3]}", u.Seq, u.Kind, u.Payload)
	}
}

func TestLoadReplaysOnlyUpdatesAfterClientSeq(t *testing.T) {
	pool := docPool(t)
	svc := collabdoc.NewService(pool)
	identity, taskID := seedTask(t, pool, "seed")
	ctx := context.Background()

	if _, err := svc.Append(ctx, identity, taskID, collabdoc.AppendRequest{Kind: "yjs", Payload: []byte{0xAA}, Text: "v1", SnapshotKind: "yjs", Snapshot: []byte{0x01}}); err != nil {
		t.Fatalf("append 1: %v", err)
	}
	doc2, err := svc.Append(ctx, identity, taskID, collabdoc.AppendRequest{Kind: "yjs", Payload: []byte{0xBB}, Text: "v2", SnapshotKind: "yjs", Snapshot: []byte{0x02}})
	if err != nil {
		t.Fatalf("append 2: %v", err)
	}
	if doc2.Version != 2 {
		t.Fatalf("version after second append = %d, want 2", doc2.Version)
	}

	state, err := svc.Load(ctx, identity, taskID, 1)
	if err != nil {
		t.Fatalf("load after seq 1: %v", err)
	}
	if state.SnapshotFallback {
		t.Fatalf("expected replay, got snapshot fallback")
	}
	if len(state.Updates) != 1 || state.Updates[0].Seq != 2 || string(state.Updates[0].Payload) != "\xBB" {
		t.Fatalf("expected only update seq 2 replayed, got %+v", state.Updates)
	}
	if state.Version != 2 || state.Text != "v2" {
		t.Fatalf("state = {version %d text %q}, want {2 'v2'}", state.Version, state.Text)
	}
}

// When the client's last seen seq is behind the retained log (its next
// needed update was compacted away), Load must fall back to the snapshot
// and return only the updates after the snapshot version (#10).
func TestLoadFallsBackToSnapshotWhenLogCompacted(t *testing.T) {
	pool := docPool(t)
	svc := collabdoc.NewService(pool)
	identity, taskID := seedTask(t, pool, "seed")
	ctx := context.Background()

	for i, p := range [][]byte{{0x01}, {0x02}, {0x03}} {
		if _, err := svc.Append(ctx, identity, taskID, collabdoc.AppendRequest{Kind: "yjs", Payload: p, Text: "v" + string(rune('1'+i)), SnapshotKind: "yjs", Snapshot: []byte{byte(i + 1)}}); err != nil {
			t.Fatalf("append %d: %v", i+1, err)
		}
	}

	// Simulate a folded snapshot at version 2 and compaction of seq 1.
	if _, err := pool.Exec(ctx, `
		update collab_documents
		set snapshot = $2, snapshot_version = 2, snapshot_kind = 'yjs'
		where task_id = $1
	`, taskID, []byte{0x99}); err != nil {
		t.Fatalf("set snapshot: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		delete from collab_document_updates u
		using collab_documents d
		where u.document_id = d.id and d.task_id = $1 and u.seq <= 1
	`, taskID); err != nil {
		t.Fatalf("compact log: %v", err)
	}

	// Client at seq 0 needs update 1, which is gone -> snapshot fallback.
	state, err := svc.Load(ctx, identity, taskID, 0)
	if err != nil {
		t.Fatalf("load (stale client): %v", err)
	}
	if !state.SnapshotFallback {
		t.Fatalf("expected snapshot fallback for compacted-out client")
	}
	if string(state.Snapshot) != "\x99" || state.SnapshotKind != "yjs" || state.SnapshotVersion != 2 {
		t.Fatalf("snapshot = (%v kind %q v%d), want ([153] yjs v2)", state.Snapshot, state.SnapshotKind, state.SnapshotVersion)
	}
	if len(state.Updates) != 1 || state.Updates[0].Seq != 3 {
		t.Fatalf("fallback updates = %+v, want only seq 3 (after snapshot)", state.Updates)
	}

	// A client still within the retained tail replays normally.
	caught, err := svc.Load(ctx, identity, taskID, 2)
	if err != nil {
		t.Fatalf("load (caught-up client): %v", err)
	}
	if caught.SnapshotFallback {
		t.Fatalf("client at seq 2 within tail should replay, not fall back")
	}
	if len(caught.Updates) != 1 || caught.Updates[0].Seq != 3 {
		t.Fatalf("replay updates = %+v, want only seq 3", caught.Updates)
	}
}
