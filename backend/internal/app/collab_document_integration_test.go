//go:build integration
// +build integration

package app_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type descriptionDoc struct {
	Text      string `json:"text"`
	Version   int64  `json:"version"`
	UpdatedAt string `json:"updated_at"`
}

func getDescription(t *testing.T, server *httptest.Server, token, taskID string) (*httptest.ResponseRecorder, descriptionDoc) {
	t.Helper()
	rec := doJSONRequest(t, server, http.MethodGet, "/tasks/"+taskID+"/description", token, nil)
	var doc descriptionDoc
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("unmarshal description doc: %v", err)
		}
	}
	return rec, doc
}

// PATCH /tasks/{id} must reject a description field; description writes
// go exclusively through the document path (decision #57).
func TestPatchTaskRejectsDescription(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Patch Reject Project")
	taskID := createTask(t, server, ownerToken, projectID, "Patch task", "test@example.com")

	rec := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]any{
		"description": "via patch",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for description in PATCH, got %d: %s", rec.Code, rec.Body.String())
	}

	// A non-description PATCH still works.
	ok := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]any{
		"priority": "high",
	})
	if ok.Code != http.StatusOK {
		t.Fatalf("expected 200 for non-description PATCH, got %d: %s", ok.Code, ok.Body.String())
	}
}

func TestPatchTaskPreservesDocumentDescriptionProjection(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Patch Projection Project")
	taskID := createTask(t, server, ownerToken, projectID, "Projection task", "test@example.com")

	if rec, _ := putDescription(t, server, ownerToken, taskID, "Document-owned body"); rec.Code != http.StatusOK {
		t.Fatalf("put description: %d %s", rec.Code, rec.Body.String())
	}

	patch := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]any{
		"title":    "Projection task renamed",
		"priority": "high",
	})
	if patch.Code != http.StatusOK {
		t.Fatalf("patch task: %d %s", patch.Code, patch.Body.String())
	}

	_, doc := getDescription(t, server, ownerToken, taskID)
	if doc.Text != "Document-owned body" {
		t.Fatalf("document text = %q, want projection preserved", doc.Text)
	}

	pool := openTestPool(t)
	var scalar string
	if err := pool.QueryRow(t.Context(), `select coalesce(description, '') from tasks where id = $1`, taskID).Scan(&scalar); err != nil {
		t.Fatalf("read scalar description: %v", err)
	}
	if scalar != "Document-owned body" {
		t.Fatalf("tasks.description = %q, want projection preserved", scalar)
	}
}

func putDescription(t *testing.T, server *httptest.Server, token, taskID, text string) (*httptest.ResponseRecorder, descriptionDoc) {
	t.Helper()
	rec := doJSONRequest(t, server, http.MethodPut, "/tasks/"+taskID+"/description", token, map[string]any{"text": text})
	var doc descriptionDoc
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
			t.Fatalf("unmarshal put response: %v", err)
		}
	}
	return rec, doc
}

// Writing the description appends an update, reprojects, advances the
// version, and updates the scalar tasks.description projection.
func TestPutDescriptionAppendsUpdateAndReprojects(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Doc Write Project")
	taskID := createTask(t, server, ownerToken, projectID, "Writable task", "test@example.com")

	rec, doc := putDescription(t, server, ownerToken, taskID, "Updated body")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if doc.Text != "Updated body" {
		t.Fatalf("put response text = %q, want %q", doc.Text, "Updated body")
	}
	if doc.Version != 1 {
		t.Fatalf("expected version 1 after first write, got %d", doc.Version)
	}

	_, reloaded := getDescription(t, server, ownerToken, taskID)
	if reloaded.Text != "Updated body" || reloaded.Version != 1 {
		t.Fatalf("reloaded doc = %+v, want text 'Updated body' version 1", reloaded)
	}

	pool := openTestPool(t)
	var (
		seq     int64
		kind    string
		payload []byte
	)
	if err := pool.QueryRow(t.Context(), `
		select u.seq, u.kind, u.payload
		from collab_document_updates u
		join collab_documents d on d.id = u.document_id
		where d.task_id = $1
		order by u.seq desc
		limit 1
	`, taskID).Scan(&seq, &kind, &payload); err != nil {
		t.Fatalf("expected an appended update row: %v", err)
	}
	if seq != 1 || kind != "text" || string(payload) != "Updated body" {
		t.Fatalf("update row = (seq %d, kind %q, payload %q), want (1, text, 'Updated body')", seq, kind, string(payload))
	}

	var scalar string
	if err := pool.QueryRow(t.Context(), `select coalesce(description, '') from tasks where id = $1`, taskID).Scan(&scalar); err != nil {
		t.Fatalf("read scalar description: %v", err)
	}
	if scalar != "Updated body" {
		t.Fatalf("tasks.description projection = %q, want 'Updated body'", scalar)
	}
}

func TestPutDescriptionBumpsTaskUpdatedAt(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Doc Timestamp Project")
	taskID := createTask(t, server, ownerToken, projectID, "Timestamp task", "test@example.com")

	pool := openTestPool(t)
	if _, err := pool.Exec(t.Context(), `update tasks set updated_at = '2026-01-01T00:00:00Z' where id = $1`, taskID); err != nil {
		t.Fatalf("set old updated_at: %v", err)
	}

	rec, _ := putDescription(t, server, ownerToken, taskID, "Timestamped body")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	var bumped bool
	if err := pool.QueryRow(t.Context(), `select updated_at > '2026-01-01T00:00:00Z' from tasks where id = $1`, taskID).Scan(&bumped); err != nil {
		t.Fatalf("read updated_at: %v", err)
	}
	if !bumped {
		t.Fatalf("expected description write to bump tasks.updated_at")
	}
}

// After snapshotInterval (100) writes the document folds a snapshot at
// that version, while the update log within the safety tail is retained
// (no premature compaction).
func TestDescriptionSnapshotTriggerAndTailRetention(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Snapshot Project")
	taskID := createTask(t, server, ownerToken, projectID, "Snapshot task", "test@example.com")

	const writes = 100
	var last descriptionDoc
	for i := 1; i <= writes; i++ {
		rec, doc := putDescription(t, server, ownerToken, taskID, "rev")
		if rec.Code != http.StatusOK {
			t.Fatalf("write %d: expected 200, got %d: %s", i, rec.Code, rec.Body.String())
		}
		last = doc
	}
	if last.Version != writes {
		t.Fatalf("final version = %d, want %d", last.Version, writes)
	}

	pool := openTestPool(t)
	var (
		snapshotVersion int64
		updateCount     int64
		snapshot        []byte
	)
	if err := pool.QueryRow(t.Context(), `
		select d.snapshot_version, d.snapshot,
		       (select count(*) from collab_document_updates u where u.document_id = d.id)
		from collab_documents d
		where d.task_id = $1
	`, taskID).Scan(&snapshotVersion, &snapshot, &updateCount); err != nil {
		t.Fatalf("read document state: %v", err)
	}
	if snapshotVersion != writes {
		t.Fatalf("snapshot_version = %d, want %d (snapshot folded at the interval)", snapshotVersion, writes)
	}
	if string(snapshot) != "rev" {
		t.Fatalf("snapshot payload = %q, want folded projection 'rev'", string(snapshot))
	}
	// 100 < safety tail (1000): every update row is retained.
	if updateCount != writes {
		t.Fatalf("update rows = %d, want %d retained within the safety tail", updateCount, writes)
	}
}

// Opening the description document lazily creates it, seeding the text
// projection from the existing scalar task description.
func TestGetDescriptionLazilyCreatesDocumentFromScalar(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Doc Project")
	taskID := createTask(t, server, ownerToken, projectID, "Documented task", "test@example.com")

	rec, doc := getDescription(t, server, ownerToken, taskID)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if doc.Text != "Created during integration tests" {
		t.Fatalf("expected projection seeded from scalar description, got %q", doc.Text)
	}
	if doc.Version != 0 {
		t.Fatalf("expected version 0 for a freshly seeded document, got %d", doc.Version)
	}

	pool := openTestPool(t)
	var projection string
	if err := pool.QueryRow(t.Context(), `
		select d.text_projection from collab_documents d where d.task_id = $1
	`, taskID).Scan(&projection); err != nil {
		t.Fatalf("expected a collab_documents row: %v", err)
	}
	if projection != "Created during integration tests" {
		t.Fatalf("stored projection = %q, want scalar description", projection)
	}
}
