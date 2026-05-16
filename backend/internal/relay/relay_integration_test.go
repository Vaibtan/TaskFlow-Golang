//go:build integration
// +build integration

package relay_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/events"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/relay"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type recordingObserver struct {
	completed []int
	failures  int
}

func (o *recordingObserver) DrainCompleted(published int) {
	o.completed = append(o.completed, published)
}
func (o *recordingObserver) DrainFailed() { o.failures++ }

// failingBus fails every Publish, to exercise the relay retry contract.
type failingBus struct{}

func (failingBus) Publish(context.Context, string, []byte) error {
	return errors.New("bus unavailable")
}

func (failingBus) Subscribe(context.Context, string) (redisbus.Subscription, error) {
	return nil, errors.New("not supported")
}

func testDatabaseURL() string {
	if v := os.Getenv("TASKFLOW_TEST_DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable"
}

func newRelayPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := testDatabaseURL()
	if err := db.RunMigrations(context.Background(), url); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(context.Background(), `truncate table outbox_events`); err != nil {
		t.Fatalf("truncate outbox: %v", err)
	}
	return pool
}

func TestDrainOncePublishesUnpublishedEventAndIsIdempotent(t *testing.T) {
	pool := newRelayPool(t)
	bus := redisbus.NewMemoryBus()

	projectID := uuid.New()
	sub, err := bus.Subscribe(context.Background(), relay.Channel(events.AggregateProject, projectID))
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Close()

	if err := events.RecordOutbox(context.Background(), pool,
		events.ProjectCreated(projectID, uuid.New(), uuid.New(), "Demo")); err != nil {
		t.Fatalf("record outbox: %v", err)
	}

	r := relay.New(pool, bus)

	published, err := r.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("drain once: %v", err)
	}
	if published != 1 {
		t.Fatalf("expected 1 published, got %d", published)
	}

	select {
	case raw := <-sub.C():
		var env relay.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if env.AggregateID != projectID {
			t.Fatalf("expected aggregate id %s, got %s", projectID, env.AggregateID)
		}
		if env.EventType != events.TypeProjectCreated {
			t.Fatalf("expected event type %s, got %s", events.TypeProjectCreated, env.EventType)
		}
		if env.EventID == uuid.Nil {
			t.Fatal("expected non-nil event id")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relayed envelope")
	}

	again, err := r.DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("second drain: %v", err)
	}
	if again != 0 {
		t.Fatalf("expected 0 on idempotent re-drain, got %d", again)
	}
}

func TestDrainOnceIncludesProjectSequenceForReplayEvents(t *testing.T) {
	pool := newRelayPool(t)
	bus := redisbus.NewMemoryBus()
	projectID, actorID := createRelayProject(t, pool)

	sub, err := bus.Subscribe(context.Background(), relay.Channel(events.AggregateProject, projectID))
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Close()

	if _, _, err := events.RecordProjectEvent(context.Background(), pool, events.TaskCreated(
		projectID,
		actorID,
		events.TaskSnapshot{ID: uuid.New(), Title: "Task", Status: "todo", Priority: "medium"},
	)); err != nil {
		t.Fatalf("record project event: %v", err)
	}

	if _, err := relay.New(pool, bus).DrainOnce(context.Background()); err != nil {
		t.Fatalf("drain once: %v", err)
	}

	select {
	case raw := <-sub.C():
		var env relay.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal envelope: %v", err)
		}
		if env.Sequence == nil {
			t.Fatal("expected sequenced project event envelope to include sequence")
		}
		if *env.Sequence != 1 {
			t.Fatalf("expected sequence 1, got %d", *env.Sequence)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for relayed envelope")
	}
}

func TestDrainOnceReportsOutcomeToObserver(t *testing.T) {
	pool := newRelayPool(t)
	bus := redisbus.NewMemoryBus()
	obs := &recordingObserver{}

	if err := events.RecordOutbox(context.Background(), pool,
		events.ProjectCreated(uuid.New(), uuid.New(), uuid.New(), "Demo")); err != nil {
		t.Fatalf("record outbox: %v", err)
	}

	r := relay.New(pool, bus, relay.WithObserver(obs))
	if _, err := r.DrainOnce(context.Background()); err != nil {
		t.Fatalf("drain once: %v", err)
	}

	if len(obs.completed) != 1 || obs.completed[0] != 1 {
		t.Fatalf("expected one completed drain reporting 1, got %v", obs.completed)
	}
	if obs.failures != 0 {
		t.Fatalf("expected no failures, got %d", obs.failures)
	}
}

func TestDrainOnceBumpsAttemptsAndRetriesAfterPublishFailure(t *testing.T) {
	pool := newRelayPool(t)
	projectID := uuid.New()

	if err := events.RecordOutbox(context.Background(), pool,
		events.ProjectCreated(projectID, uuid.New(), uuid.New(), "Demo")); err != nil {
		t.Fatalf("record outbox: %v", err)
	}

	failing := relay.New(pool, failingBus{})
	published, err := failing.DrainOnce(context.Background())
	if err == nil {
		t.Fatal("expected publish failure to surface an error")
	}
	if published != 0 {
		t.Fatalf("expected 0 published on failure, got %d", published)
	}

	var (
		attempts    int
		publishedAt *time.Time
	)
	if err := pool.QueryRow(context.Background(), `
		select attempts, published_at from outbox_events where aggregate_id = $1
	`, projectID).Scan(&attempts, &publishedAt); err != nil {
		t.Fatalf("inspect outbox row: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("expected attempts=1 after failure, got %d", attempts)
	}
	if publishedAt != nil {
		t.Fatalf("expected row to remain unpublished, got published_at=%v", publishedAt)
	}

	// A healthy bus on the next drain must still deliver the retried row.
	bus := redisbus.NewMemoryBus()
	sub, err := bus.Subscribe(context.Background(), relay.Channel(events.AggregateProject, projectID))
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer sub.Close()

	recovered, err := relay.New(pool, bus).DrainOnce(context.Background())
	if err != nil {
		t.Fatalf("recovered drain: %v", err)
	}
	if recovered != 1 {
		t.Fatalf("expected 1 published after recovery, got %d", recovered)
	}
	select {
	case <-sub.C():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for retried envelope")
	}
}

func createRelayProject(t *testing.T, pool *pgxpool.Pool) (uuid.UUID, uuid.UUID) {
	t.Helper()

	userID := uuid.New()
	workspaceID := uuid.New()
	projectID := uuid.New()

	_, err := pool.Exec(context.Background(), `
		insert into users (id, name, email, password_hash)
		values ($1, 'Relay User', $2, 'hash')
	`, userID, "relay-"+userID.String()+"@example.com")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}

	_, err = pool.Exec(context.Background(), `
		insert into workspaces (id, name, owner_id, is_personal)
		values ($1, 'Relay Workspace', $2, true)
	`, workspaceID, userID)
	if err != nil {
		t.Fatalf("insert workspace: %v", err)
	}

	_, err = pool.Exec(context.Background(), `
		insert into workspace_members (workspace_id, user_id, role)
		values ($1, $2, 'owner')
	`, workspaceID, userID)
	if err != nil {
		t.Fatalf("insert workspace member: %v", err)
	}

	_, err = pool.Exec(context.Background(), `
		insert into projects (id, name, description, owner_id, workspace_id)
		values ($1, 'Relay Project', '', $2, $3)
	`, projectID, userID, workspaceID)
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}

	return projectID, userID
}
