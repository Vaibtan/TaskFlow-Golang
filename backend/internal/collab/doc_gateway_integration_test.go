//go:build integration
// +build integration

package collab_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collab"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/collabdoc"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/redisbus"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/workspaces"
)

type publishingDocStore struct {
	taskID uuid.UUID
	bus    redisbus.Bus
}

func (s publishingDocStore) Authorize(_ context.Context, _ auth.Identity, taskID uuid.UUID) error {
	if taskID != s.taskID {
		return collab.NewProtocolError(collab.CodeNotFound, "unknown task")
	}
	return nil
}

func (s publishingDocStore) Load(ctx context.Context, _ auth.Identity, taskID uuid.UUID, _ int64) (collabdoc.State, error) {
	if taskID != s.taskID {
		return collabdoc.State{}, collab.NewProtocolError(collab.CodeNotFound, "unknown task")
	}
	frame, err := json.Marshal(map[string]any{
		"v":             1,
		"type":          collab.TypeDocUpdate,
		"task_id":       taskID.String(),
		"seq":           1,
		"kind":          "yjs",
		"update":        []byte{0x41},
		"snapshot":      []byte{0x42},
		"snapshot_kind": "yjs",
	})
	if err != nil {
		return collabdoc.State{}, err
	}
	if err := s.bus.Publish(ctx, "doc."+taskID.String(), frame); err != nil {
		return collabdoc.State{}, err
	}
	return collabdoc.State{Version: 1, SnapshotKind: "yjs", Snapshot: []byte{0x42}, SnapshotVersion: 1}, nil
}

func (s publishingDocStore) Append(context.Context, auth.Identity, uuid.UUID, collabdoc.AppendRequest) (collabdoc.Document, error) {
	return collabdoc.Document{}, collab.NewProtocolError(collab.CodeInvalidMessage, "not used")
}

func docGatewayPool(t *testing.T) *pgxpool.Pool {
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
	// No truncate: fixtures use unique emails/tasks, so these tests are
	// isolated by construction and safe to run in parallel with other
	// integration packages.
	return pool
}

// seedDocTask creates owner -> personal workspace -> project -> task with
// the given scalar description and returns the owner identity + task id.
func seedDocTask(t *testing.T, pool *pgxpool.Pool, description string) (auth.Identity, uuid.UUID) {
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

func redisClientFor(t *testing.T, url string) *redis.Client {
	t.Helper()
	opt, err := redis.ParseURL(url)
	if err != nil {
		t.Fatalf("parse redis url: %v", err)
	}
	rc := redis.NewClient(opt)
	t.Cleanup(func() { _ = rc.Close() })
	if err := rc.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("redis ping: %v", err)
	}
	return rc
}

func newDocGateway(t *testing.T, tokens collab.TokenParser, store collab.DocumentStore, bus redisbus.Bus) *httptest.Server {
	t.Helper()
	srv := collab.NewServer(tokens, fakeAuthz{}, bus, collab.WithDocuments(store))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func TestDocSubscribeReturnsSeededState(t *testing.T) {
	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seeded description")
	store := collabdoc.NewService(pool)
	tokens := fakeTokens{"tok": identity}

	ts := newDocGateway(t, tokens, store, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String(), AfterSeq: 0})

	out := readOutbound(t, conn)
	if out.Type != collab.TypeDocSubscribed || out.TaskID != taskID.String() {
		t.Fatalf("expected doc.subscribed for task, got %+v", out)
	}
	if out.Doc == nil {
		t.Fatalf("expected doc state in doc.subscribed, got nil")
	}
	if out.Doc.Version != 0 {
		t.Fatalf("seeded doc version = %d, want 0", out.Doc.Version)
	}
	if out.Doc.Text != "seeded description" {
		t.Fatalf("seeded doc text = %q, want %q", out.Doc.Text, "seeded description")
	}
}

func TestDocSubscribeDoesNotMissUpdatePublishedDuringLoad(t *testing.T) {
	identity := auth.Identity{UserID: uuid.New(), Email: "owner@example.com"}
	taskID := uuid.New()
	bus := redisbus.NewMemoryBus()
	store := publishingDocStore{taskID: taskID, bus: bus}
	ts := newDocGateway(t, fakeTokens{"tok": identity}, store, bus)
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String()})

	first := readOutbound(t, conn)
	second := readOutbound(t, conn)
	seenSubscribed := first.Type == collab.TypeDocSubscribed || second.Type == collab.TypeDocSubscribed
	seenUpdate := first.Type == collab.TypeDocUpdate || second.Type == collab.TypeDocUpdate
	if !seenSubscribed || !seenUpdate {
		t.Fatalf("expected both doc.subscribed and concurrent doc.update, got first=%+v second=%+v", first, second)
	}
}

func TestDocUpdatePersistsAndIsAcknowledged(t *testing.T) {
	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seed")
	store := collabdoc.NewService(pool)
	ts := newDocGateway(t, fakeTokens{"tok": identity}, store, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String()})
	if out := readOutbound(t, conn); out.Type != collab.TypeDocSubscribed {
		t.Fatalf("expected doc.subscribed, got %+v", out)
	}

	sendFrame(t, conn, collab.Inbound{
		V: 1, Type: collab.TypeDocUpdate, TaskID: taskID.String(),
		ClientMsgID: "c-1", Update: []byte{0x09, 0x08}, SnapshotKind: "yjs", Snapshot: []byte{0x07}, Text: "edited body",
	})

	out := readOutbound(t, conn)
	if out.Type != collab.TypeDocAck || out.TaskID != taskID.String() {
		t.Fatalf("expected doc.ack for task, got %+v", out)
	}
	if out.ClientMsgID != "c-1" {
		t.Fatalf("ack client_msg_id = %q, want c-1", out.ClientMsgID)
	}
	if out.Seq != 1 {
		t.Fatalf("ack seq = %d, want 1 (first durable update)", out.Seq)
	}

	var (
		kind    string
		payload []byte
	)
	if err := pool.QueryRow(context.Background(), `
		select u.kind, u.payload
		from collab_document_updates u
		join collab_documents d on d.id = u.document_id
		where d.task_id = $1 order by u.seq desc limit 1
	`, taskID).Scan(&kind, &payload); err != nil {
		t.Fatalf("expected a persisted update row: %v", err)
	}
	if kind != "yjs" || string(payload) != "\x09\x08" {
		t.Fatalf("persisted update = (kind %q payload %v), want (yjs [9 8])", kind, payload)
	}
}

func TestDocUpdateFansOutToOtherSubscribers(t *testing.T) {
	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seed")
	store := collabdoc.NewService(pool)
	ts := newDocGateway(t, fakeTokens{"tok": identity}, store, redisbus.NewMemoryBus())

	writer := dialAuthed(t, ts, "tok")
	reader := dialAuthed(t, ts, "tok")

	for _, c := range []*websocket.Conn{writer, reader} {
		sendFrame(t, c, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String()})
		if out := readOutbound(t, c); out.Type != collab.TypeDocSubscribed {
			t.Fatalf("expected doc.subscribed, got %+v", out)
		}
	}

	sendFrame(t, writer, collab.Inbound{
		V: 1, Type: collab.TypeDocUpdate, TaskID: taskID.String(),
		ClientMsgID: "c-1", Update: []byte{0x42}, SnapshotKind: "yjs", Snapshot: []byte{0x08}, Text: "shared body",
	})
	if out := readOutbound(t, writer); out.Type != collab.TypeDocAck {
		t.Fatalf("writer expected doc.ack, got %+v", out)
	}

	out := readOutbound(t, reader)
	if out.Type != collab.TypeDocUpdate || out.TaskID != taskID.String() {
		t.Fatalf("reader expected doc.update broadcast, got %+v", out)
	}
	if out.Seq != 1 || out.Kind != "yjs" || string(out.Update) != "\x42" {
		t.Fatalf("broadcast = (seq %d kind %q payload %v), want (1 yjs [66])", out.Seq, out.Kind, out.Update)
	}
}

func TestDocPresenceBroadcastsFireAndForget(t *testing.T) {
	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seed")
	store := collabdoc.NewService(pool)
	ts := newDocGateway(t, fakeTokens{"tok": identity}, store, redisbus.NewMemoryBus())

	sender := dialAuthed(t, ts, "tok")
	watcher := dialAuthed(t, ts, "tok")
	for _, c := range []*websocket.Conn{sender, watcher} {
		sendFrame(t, c, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String()})
		if out := readOutbound(t, c); out.Type != collab.TypeDocSubscribed {
			t.Fatalf("expected doc.subscribed, got %+v", out)
		}
	}

	sendFrame(t, sender, collab.Inbound{
		V: 1, Type: collab.TypeDocPresence, TaskID: taskID.String(),
		Presence: []byte(`{"cursor":12,"typing":true}`),
	})

	out := readOutbound(t, watcher)
	if out.Type != collab.TypeDocPresence || out.TaskID != taskID.String() {
		t.Fatalf("watcher expected doc.presence broadcast, got %+v", out)
	}
	if out.Origin == "" {
		t.Fatalf("presence frame must carry an origin connection id (#30), got %+v", out)
	}
	var p struct {
		Cursor int  `json:"cursor"`
		Typing bool `json:"typing"`
	}
	if err := json.Unmarshal(out.Presence, &p); err != nil || p.Cursor != 12 || !p.Typing {
		t.Fatalf("presence payload = %s (err %v), want {12 true}", out.Presence, err)
	}

	// Fire-and-forget (#31): presence is broadcast, never acknowledged.
	// The sender may see its own echo (it filters by origin id), but it
	// must never receive a doc.ack/error for presence.
	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	_, data, err := sender.Read(ctx)
	if err == nil {
		var echoed collab.Outbound
		if jErr := json.Unmarshal(data, &echoed); jErr != nil {
			t.Fatalf("sender frame not decodable: %v", jErr)
		}
		if echoed.Type != collab.TypeDocPresence {
			t.Fatalf("sender must only ever see presence echo, got %q", echoed.Type)
		}
	}
}

func TestPresenceStoredInRedisWithTTLAndClearedOnDisconnect(t *testing.T) {
	redisURL := os.Getenv("TASKFLOW_TEST_REDIS_URL")
	if redisURL == "" {
		redisURL = "redis://127.0.0.1:6379/0"
	}
	rc := redisClientFor(t, redisURL)

	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seed")
	store := collabdoc.NewService(pool)

	presence, err := collab.NewRedisPresence(redisURL)
	if err != nil {
		t.Fatalf("redis presence: %v", err)
	}
	bus, err := redisbus.NewRedisBus(redisURL)
	if err != nil {
		t.Fatalf("redis bus: %v", err)
	}
	t.Cleanup(func() { _ = bus.Close() })

	srv := collab.NewServer(fakeTokens{"tok": identity}, fakeAuthz{}, bus,
		collab.WithDocuments(store), collab.WithPresence(presence))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	conn := dialAuthed(t, ts, "tok")
	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String()})
	if out := readOutbound(t, conn); out.Type != collab.TypeDocSubscribed {
		t.Fatalf("expected doc.subscribed, got %+v", out)
	}
	sendFrame(t, conn, collab.Inbound{
		V: 1, Type: collab.TypeDocPresence, TaskID: taskID.String(),
		Presence: []byte(`{"cursor":3}`),
	})

	// The presence key lands in Redis with a positive, bounded TTL (#14).
	pattern := "presence:" + taskID.String() + ":*"
	deadline := time.Now().Add(3 * time.Second)
	var key string
	for time.Now().Before(deadline) {
		keys, err := rc.Keys(context.Background(), pattern).Result()
		if err != nil {
			t.Fatalf("redis keys: %v", err)
		}
		if len(keys) == 1 {
			key = keys[0]
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if key == "" {
		t.Fatalf("expected one presence key matching %s", pattern)
	}
	ttl, err := rc.TTL(context.Background(), key).Result()
	if err != nil {
		t.Fatalf("redis ttl: %v", err)
	}
	if ttl <= 0 || ttl > 60*time.Second {
		t.Fatalf("presence ttl = %v, want (0, 60s] (auto-expiry safety net)", ttl)
	}

	// A clean disconnect proactively clears presence (the TTL is the
	// crash safety net for an unexpected disconnect).
	conn.Close(websocket.StatusNormalClosure, "bye")
	gone := time.Now().Add(3 * time.Second)
	for time.Now().Before(gone) {
		n, err := rc.Exists(context.Background(), key).Result()
		if err != nil {
			t.Fatalf("redis exists: %v", err)
		}
		if n == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("presence key %s not cleared after disconnect", key)
}

func TestDocSubscribeStaleSeqReturnsSnapshotFallback(t *testing.T) {
	pool := docGatewayPool(t)
	identity, taskID := seedDocTask(t, pool, "seed")
	store := collabdoc.NewService(pool)

	ctx := context.Background()
	for _, p := range [][]byte{{0x01}, {0x02}, {0x03}} {
		if _, err := store.Append(ctx, identity, taskID, collabdoc.AppendRequest{Kind: "yjs", Payload: p, Text: "body", SnapshotKind: "yjs", Snapshot: p}); err != nil {
			t.Fatalf("seed append: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `
		update collab_documents set snapshot = $2, snapshot_kind = 'yjs', snapshot_version = 2
		where task_id = $1
	`, taskID, []byte{0x77}); err != nil {
		t.Fatalf("set snapshot: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		delete from collab_document_updates u using collab_documents d
		where u.document_id = d.id and d.task_id = $1 and u.seq <= 1
	`, taskID); err != nil {
		t.Fatalf("compact: %v", err)
	}

	ts := newDocGateway(t, fakeTokens{"tok": identity}, store, redisbus.NewMemoryBus())
	conn := dialAuthed(t, ts, "tok")

	sendFrame(t, conn, collab.Inbound{V: 1, Type: collab.TypeDocSubscribe, TaskID: taskID.String(), AfterSeq: 0})
	out := readOutbound(t, conn)
	if out.Type != collab.TypeDocSubscribed || out.Doc == nil {
		t.Fatalf("expected doc.subscribed with state, got %+v", out)
	}
	if !out.Doc.SnapshotFallback {
		t.Fatalf("expected snapshot fallback for stale after_seq, got %+v", out.Doc)
	}
	if string(out.Doc.Snapshot) != "\x77" || out.Doc.SnapshotKind != "yjs" || out.Doc.SnapshotVersion != 2 {
		t.Fatalf("snapshot = (%v kind %q v%d), want ([119] yjs v2)", out.Doc.Snapshot, out.Doc.SnapshotKind, out.Doc.SnapshotVersion)
	}
	if len(out.Doc.Updates) != 1 || out.Doc.Updates[0].Seq != 3 {
		t.Fatalf("fallback updates = %+v, want only seq 3", out.Doc.Updates)
	}
}
