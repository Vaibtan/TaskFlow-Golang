//go:build integration
// +build integration

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestTaskCreateEmitsProjectEventAndKeepsTaskEvents(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Event Project")
	taskID := createTask(t, server, ownerToken, projectID, "First task", "test@example.com")

	recorder := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events", ownerToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Events []struct {
			Sequence  int64          `json:"sequence"`
			EventType string         `json:"event_type"`
			Payload   map[string]any `json:"payload"`
		} `json:"events"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	if len(response.Events) != 1 {
		t.Fatalf("expected exactly 1 project event, got %+v", response.Events)
	}
	ev := response.Events[0]
	if ev.EventType != "task.created" {
		t.Fatalf("expected task.created, got %q", ev.EventType)
	}
	if ev.Sequence != 1 {
		t.Fatalf("expected first event sequence 1, got %d", ev.Sequence)
	}
	if ev.Payload["task_id"] != taskID {
		t.Fatalf("expected payload task_id %s, got %v", taskID, ev.Payload["task_id"])
	}

	// task_events remains analytics data, separate from the replay stream.
	var taskEventCount, projectEventCount int
	if err := pool.QueryRow(context.Background(), `select count(*) from task_events where project_id = $1`, projectID).Scan(&taskEventCount); err != nil {
		t.Fatalf("count task_events: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `select count(*) from project_events where project_id = $1`, projectID).Scan(&projectEventCount); err != nil {
		t.Fatalf("count project_events: %v", err)
	}
	if taskEventCount == 0 {
		t.Fatalf("expected task_events to still be recorded for analytics")
	}
	if projectEventCount != 1 {
		t.Fatalf("expected 1 project_events row, got %d", projectEventCount)
	}
}

func TestTaskUpdateAndDeleteEmitOrderedProjectEvents(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Lifecycle Events Project")
	taskID := createTask(t, server, ownerToken, projectID, "Lifecycle task", "test@example.com")

	upd := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]string{
		"title":  "Lifecycle task renamed",
		"status": "done",
	})
	if upd.Code != http.StatusOK {
		t.Fatalf("update task: %d %s", upd.Code, upd.Body.String())
	}
	del := doJSONRequest(t, server, http.MethodDelete, "/tasks/"+taskID, ownerToken, nil)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete task: %d %s", del.Code, del.Body.String())
	}

	all := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events", ownerToken, nil)
	if all.Code != http.StatusOK {
		t.Fatalf("get events: %d %s", all.Code, all.Body.String())
	}
	var response struct {
		Events []struct {
			Sequence  int64          `json:"sequence"`
			EventType string         `json:"event_type"`
			Payload   map[string]any `json:"payload"`
		} `json:"events"`
		Meta struct {
			LatestSequence int64 `json:"latest_sequence"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(all.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	if len(response.Events) != 3 {
		t.Fatalf("expected 3 events, got %+v", response.Events)
	}
	want := []struct {
		seq int64
		typ string
	}{{1, "task.created"}, {2, "task.updated"}, {3, "task.deleted"}}
	for i, w := range want {
		if response.Events[i].Sequence != w.seq || response.Events[i].EventType != w.typ {
			t.Fatalf("event %d: expected seq %d %s, got seq %d %s", i, w.seq, w.typ, response.Events[i].Sequence, response.Events[i].EventType)
		}
	}
	if response.Meta.LatestSequence != 3 {
		t.Fatalf("expected latest_sequence 3, got %d", response.Meta.LatestSequence)
	}
	if response.Events[1].Payload["title"] != "Lifecycle task renamed" {
		t.Fatalf("expected updated payload title, got %v", response.Events[1].Payload["title"])
	}
	if response.Events[2].Payload["task_id"] != taskID {
		t.Fatalf("expected deleted payload task_id %s, got %v", taskID, response.Events[2].Payload["task_id"])
	}

	after := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events?after=1", ownerToken, nil)
	var afterResp struct {
		Events []struct {
			Sequence int64 `json:"sequence"`
		} `json:"events"`
	}
	if err := json.Unmarshal(after.Body.Bytes(), &afterResp); err != nil {
		t.Fatalf("unmarshal after events: %v", err)
	}
	if len(afterResp.Events) != 2 || afterResp.Events[0].Sequence != 2 || afterResp.Events[1].Sequence != 3 {
		t.Fatalf("expected only sequences 2,3 after=1, got %+v", afterResp.Events)
	}
}

func TestProjectUpdateEmitsProjectEvent(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Renamable Project")

	upd := doJSONRequest(t, server, http.MethodPatch, "/projects/"+projectID, ownerToken, map[string]string{
		"name":        "Renamed Project",
		"description": "Now with a description",
	})
	if upd.Code != http.StatusOK {
		t.Fatalf("update project: %d %s", upd.Code, upd.Body.String())
	}

	recorder := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events", ownerToken, nil)
	var response struct {
		Events []struct {
			Sequence  int64          `json:"sequence"`
			EventType string         `json:"event_type"`
			Payload   map[string]any `json:"payload"`
		} `json:"events"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	if len(response.Events) != 1 {
		t.Fatalf("expected 1 project event, got %+v", response.Events)
	}
	if response.Events[0].EventType != "project.updated" || response.Events[0].Sequence != 1 {
		t.Fatalf("expected project.updated seq 1, got %s seq %d", response.Events[0].EventType, response.Events[0].Sequence)
	}
	if response.Events[0].Payload["name"] != "Renamed Project" {
		t.Fatalf("expected payload name 'Renamed Project', got %v", response.Events[0].Payload["name"])
	}
}

func TestProjectLifecycleWritesOutboxEvents(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Outbox Lifecycle Project")

	var createdCount int
	if err := pool.QueryRow(context.Background(), `
		select count(*) from outbox_events
		where aggregate_type = 'project' and aggregate_id = $1 and event_type = 'project.created'
	`, projectID).Scan(&createdCount); err != nil {
		t.Fatalf("count project.created outbox: %v", err)
	}
	if createdCount != 1 {
		t.Fatalf("expected 1 project.created outbox event, got %d", createdCount)
	}

	del := doJSONRequest(t, server, http.MethodDelete, "/projects/"+projectID, ownerToken, nil)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete project: %d %s", del.Code, del.Body.String())
	}

	var deletedCount int
	if err := pool.QueryRow(context.Background(), `
		select count(*) from outbox_events
		where aggregate_type = 'project' and aggregate_id = $1 and event_type = 'project.deleted'
	`, projectID).Scan(&deletedCount); err != nil {
		t.Fatalf("count project.deleted outbox: %v", err)
	}
	if deletedCount != 1 {
		t.Fatalf("expected 1 project.deleted outbox event, got %d", deletedCount)
	}
}

func TestMembershipChangesWriteOutboxEvents(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	wsRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Outbox Org"})
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(wsRecorder.Body.Bytes(), &ws); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}

	_ = registerUser(t, server, "outbox-member@example.com")
	addRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "outbox-member@example.com",
		"role":  "member",
	})
	if addRecorder.Code != http.StatusCreated {
		t.Fatalf("add member: %d %s", addRecorder.Code, addRecorder.Body.String())
	}

	inviteRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/invites", ownerToken, map[string]string{
		"email": "outbox-invitee@example.com",
		"role":  "member",
	})
	if inviteRecorder.Code != http.StatusCreated {
		t.Fatalf("create invite: %d %s", inviteRecorder.Code, inviteRecorder.Body.String())
	}

	var memberAdded, inviteCreated int
	if err := pool.QueryRow(context.Background(), `
		select count(*) from outbox_events
		where aggregate_type = 'workspace' and aggregate_id = $1 and event_type = 'workspace.member_added'
	`, ws.ID).Scan(&memberAdded); err != nil {
		t.Fatalf("count member_added: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		select count(*) from outbox_events
		where aggregate_type = 'workspace' and aggregate_id = $1 and event_type = 'workspace.invite_created'
	`, ws.ID).Scan(&inviteCreated); err != nil {
		t.Fatalf("count invite_created: %v", err)
	}
	if memberAdded != 1 {
		t.Fatalf("expected 1 workspace.member_added outbox event, got %d", memberAdded)
	}
	if inviteCreated != 1 {
		t.Fatalf("expected 1 workspace.invite_created outbox event, got %d", inviteCreated)
	}
}

func TestProjectEventsRequireProjectAccess(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Private Event Project")

	outsiderToken := registerUser(t, server, "events-outsider@example.com")
	recorder := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events", outsiderToken, nil)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("expected outsider forbidden from project events, got %d: %s", recorder.Code, recorder.Body.String())
	}
}
