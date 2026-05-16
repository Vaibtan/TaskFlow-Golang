//go:build integration
// +build integration

package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func idByRank(tasks []orderedTask, rank string) string {
	for _, task := range tasks {
		if task.Rank == rank {
			return task.ID
		}
	}
	return ""
}

type orderedTask struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Rank   string `json:"rank"`
}

func createTaskInStatus(t *testing.T, server *httptest.Server, token, projectID, title, assigneeEmail, status string) orderedTask {
	t.Helper()
	rec := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", token, map[string]any{
		"title":       title,
		"description": "Created during ordering integration tests",
		"priority":    "medium",
		"assignee_id": lookupUserIDByQuery(t, server, token, assigneeEmail),
		"status":      status,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create task in status %q: %d %s", status, rec.Code, rec.Body.String())
	}

	var task orderedTask
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatalf("unmarshal created task: %v", err)
	}
	if task.Rank == "" {
		t.Fatalf("created task %s has empty rank", task.ID)
	}
	return task
}

func listTasks(t *testing.T, server *httptest.Server, token, projectID string) []orderedTask {
	t.Helper()
	return listTasksAtPath(t, server, token, "/projects/"+projectID+"/tasks")
}

func listTasksAtPath(t *testing.T, server *httptest.Server, token, path string) []orderedTask {
	t.Helper()
	rec := doJSONRequest(t, server, http.MethodGet, path, token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list tasks: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Tasks []orderedTask `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal tasks: %v", err)
	}
	return resp.Tasks
}

func moveTask(t *testing.T, server *httptest.Server, token, taskID string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return doJSONRequest(t, server, http.MethodPost, "/tasks/"+taskID+"/move", token, body)
}

func tasksWithStatus(tasks []orderedTask, status string) []orderedTask {
	filtered := make([]orderedTask, 0)
	for _, task := range tasks {
		if task.Status == status {
			filtered = append(filtered, task)
		}
	}
	return filtered
}

func projectEventTypes(t *testing.T, server *httptest.Server, token, projectID string) []string {
	t.Helper()
	rec := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/events", token, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list events: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Events []struct {
			EventType string `json:"event_type"`
		} `json:"events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal events: %v", err)
	}
	types := make([]string, len(resp.Events))
	for i, e := range resp.Events {
		types[i] = e.EventType
	}
	return types
}

// Moving a task within its column to the top reorders it and emits a
// task.moved project event.
func TestMoveTaskReordersWithinColumn(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Move Project")

	a := createTask(t, server, ownerToken, projectID, "A", "test@example.com")
	b := createTask(t, server, ownerToken, projectID, "B", "test@example.com")
	c := createTask(t, server, ownerToken, projectID, "C", "test@example.com")

	rec := moveTask(t, server, ownerToken, c, map[string]any{
		"status":           "todo",
		"previous_task_id": nil,
		"next_task_id":     a,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("move: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var moved orderedTask
	if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil {
		t.Fatalf("unmarshal move response: %v", err)
	}
	if moved.Rank == "" {
		t.Fatalf("move response missing rank")
	}

	tasks := listTasksAtPath(t, server, ownerToken, "/projects/"+projectID+"/tasks?limit=100")
	gotOrder := []string{tasks[0].ID, tasks[1].ID, tasks[2].ID}
	wantOrder := []string{c, a, b}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("post-move order = %v, want %v", gotOrder, wantOrder)
		}
	}

	found := false
	for _, et := range projectEventTypes(t, server, ownerToken, projectID) {
		if et == "task.moved" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a task.moved project event after move")
	}
}

// The default board view reads the project detail endpoint, so it must
// also expose rank and order tasks by status then rank.
func TestProjectDetailReturnsRankOrderedTasks(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Detail Order Project")

	a := createTask(t, server, ownerToken, projectID, "A", "test@example.com")
	b := createTask(t, server, ownerToken, projectID, "B", "test@example.com")
	c := createTask(t, server, ownerToken, projectID, "C", "test@example.com")

	if rec := moveTask(t, server, ownerToken, c, map[string]any{
		"status": "todo", "previous_task_id": nil, "next_task_id": a,
	}); rec.Code != http.StatusOK {
		t.Fatalf("move: %d %s", rec.Code, rec.Body.String())
	}

	rec := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID, ownerToken, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("project detail: %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Tasks []orderedTask `json:"tasks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if len(detail.Tasks) != 3 {
		t.Fatalf("expected 3 tasks, got %d", len(detail.Tasks))
	}
	order := []string{detail.Tasks[0].ID, detail.Tasks[1].ID, detail.Tasks[2].ID}
	want := []string{c, a, b}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("detail order = %v, want %v", order, want)
		}
	}
	for _, task := range detail.Tasks {
		if task.Rank == "" {
			t.Fatalf("project detail task %s missing rank", task.ID)
		}
	}
}

// When the computed rank would grow too long (a too-dense gap), the
// column is rebalanced: ranks are reset short while order is preserved
// and the moved task lands in its requested slot.
func TestMoveRebalancesDenseColumn(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	ownerID := lookupUserIDInDB(t, "test@example.com")
	projectID := createProject(t, server, ownerToken, "Dense Column Project")
	pool := openTestPool(t)

	// Two tasks whose ranks are adjacent at length 16: any rank computed
	// between them is longer than the rebalance threshold.
	lowRank := "i" + strings.Repeat("0", 15)
	highRank := "i" + strings.Repeat("0", 14) + "1"
	if _, err := pool.Exec(context.Background(), `
		insert into tasks (title, status, priority, project_id, assignee_id, created_by, rank)
		values
			('Low Anchor', 'todo', 'medium', $1, $2, $2, $3),
			('High Anchor', 'todo', 'medium', $1, $2, $2, $4)
	`, projectID, ownerID, lowRank, highRank); err != nil {
		t.Fatalf("insert dense anchors: %v", err)
	}

	mover := createTask(t, server, ownerToken, projectID, "Mover", "test@example.com")

	before := listTasks(t, server, ownerToken, projectID)
	low := idByRank(before, lowRank)
	high := idByRank(before, highRank)
	if low == "" || high == "" {
		t.Fatalf("could not resolve anchor ids: %+v", before)
	}

	rec := moveTask(t, server, ownerToken, mover, map[string]any{
		"status":           "todo",
		"previous_task_id": low,
		"next_task_id":     high,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("dense move: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	after := listTasks(t, server, ownerToken, projectID)
	if len(after) != 3 {
		t.Fatalf("expected 3 tasks, got %d", len(after))
	}
	order := []string{after[0].ID, after[1].ID, after[2].ID}
	want := []string{low, mover, high}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("post-rebalance order = %v, want %v", order, want)
		}
	}
	for _, task := range after {
		if len(task.Rank) > 16 {
			t.Fatalf("rank %q (len %d) not rebalanced under threshold", task.Rank, len(task.Rank))
		}
	}
	for i := 1; i < len(after); i++ {
		if !(after[i-1].Rank < after[i].Rank) {
			t.Fatalf("ranks not strictly ascending after rebalance: %+v", after)
		}
	}
}

// A neighbour that is not in the target status column is rejected.
func TestMoveRejectsNeighbourOutsideTargetColumn(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Bad Neighbour Project")

	todoTask := createTask(t, server, ownerToken, projectID, "Todo", "test@example.com")
	mover := createTask(t, server, ownerToken, projectID, "Mover", "test@example.com")

	// todoTask is in 'todo'; ask to drop next to it but in the 'done' column.
	rec := moveTask(t, server, ownerToken, mover, map[string]any{
		"status":           "done",
		"previous_task_id": todoTask,
		"next_task_id":     nil,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for cross-column neighbour, got %d: %s", rec.Code, rec.Body.String())
	}
}

// A user who is neither the project owner nor the task assignee cannot
// move the task.
func TestMoveForbiddenForNonOwnerNonAssignee(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Auth Move Project")
	taskID := createTask(t, server, ownerToken, projectID, "Owned", "test@example.com")

	outsiderToken := registerUser(t, server, "outsider-move@example.com")
	rec := moveTask(t, server, outsiderToken, taskID, map[string]any{
		"status":           "todo",
		"previous_task_id": nil,
		"next_task_id":     nil,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for outsider move, got %d: %s", rec.Code, rec.Body.String())
	}
}

// Moving a task into a different status column changes its status and
// ranks it within the target column.
func TestMoveTaskAcrossColumns(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Cross Column Project")

	a := createTask(t, server, ownerToken, projectID, "A", "test@example.com")
	target := createTask(t, server, ownerToken, projectID, "Target", "test@example.com")

	rec := moveTask(t, server, ownerToken, target, map[string]any{
		"status":           "done",
		"previous_task_id": nil,
		"next_task_id":     nil,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("cross-column move: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var moved orderedTask
	if err := json.Unmarshal(rec.Body.Bytes(), &moved); err != nil {
		t.Fatalf("unmarshal move response: %v", err)
	}
	if moved.Status != "done" {
		t.Fatalf("expected status 'done' after cross-column move, got %q", moved.Status)
	}
	if moved.Rank == "" {
		t.Fatalf("expected a rank in the new column")
	}

	tasks := listTasksAtPath(t, server, ownerToken, "/projects/"+projectID+"/tasks?limit=100")
	statusByID := map[string]string{}
	for _, task := range tasks {
		statusByID[task.ID] = task.Status
	}
	if statusByID[a] != "todo" {
		t.Fatalf("untouched task A should remain todo, got %q", statusByID[a])
	}
	if statusByID[target] != "done" {
		t.Fatalf("moved task should be done, got %q", statusByID[target])
	}
}

// Two concurrent moves into the same gap must both succeed and produce
// distinct, strictly-ordered ranks (no collision, no lost write).
func TestConcurrentMovesIntoSameGapAreDistinct(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Concurrent Move Project")

	top := createTask(t, server, ownerToken, projectID, "Top", "test@example.com")
	bottom := createTask(t, server, ownerToken, projectID, "Bottom", "test@example.com")
	x := createTask(t, server, ownerToken, projectID, "X", "test@example.com")
	y := createTask(t, server, ownerToken, projectID, "Y", "test@example.com")

	body := map[string]any{"status": "todo", "previous_task_id": top, "next_task_id": bottom}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, id := range []string{x, y} {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			codes[i] = moveTask(t, server, ownerToken, id, body).Code
		}(i, id)
	}
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusOK {
			t.Fatalf("concurrent move %d: expected 200, got %d", i, code)
		}
	}

	tasks := listTasks(t, server, ownerToken, projectID)
	if len(tasks) != 4 {
		t.Fatalf("expected 4 tasks, got %d", len(tasks))
	}
	seen := map[string]bool{}
	for _, task := range tasks {
		if seen[task.Rank] {
			t.Fatalf("duplicate rank %q after concurrent moves: %+v", task.Rank, tasks)
		}
		seen[task.Rank] = true
	}
	for i := 1; i < len(tasks); i++ {
		if !(tasks[i-1].Rank < tasks[i].Rank) {
			t.Fatalf("ranks not strictly ascending after concurrent moves: %+v", tasks)
		}
	}
	// Both moved tasks landed strictly between Top and Bottom.
	pos := map[string]int{}
	for i, task := range tasks {
		pos[task.ID] = i
	}
	if !(pos[top] < pos[x] && pos[x] < pos[bottom] && pos[top] < pos[y] && pos[y] < pos[bottom]) {
		order := []string{tasks[0].ID, tasks[1].ID, tasks[2].ID, tasks[3].ID}
		t.Fatalf("moved tasks not between Top/Bottom: order=%v top=%s bottom=%s x=%s y=%s", order, top, bottom, x, y)
	}
}

// Newly created tasks in a column must each get a distinct rank and come
// back ordered by that rank (creation order).
func TestCreatedTasksAreRankedInColumnOrder(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Ordering Project")

	first := createTask(t, server, ownerToken, projectID, "First", "test@example.com")
	second := createTask(t, server, ownerToken, projectID, "Second", "test@example.com")
	third := createTask(t, server, ownerToken, projectID, "Third", "test@example.com")

	tasks := listTasks(t, server, ownerToken, projectID)
	if len(tasks) != 3 {
		t.Fatalf("expected 3 tasks, got %d", len(tasks))
	}

	gotOrder := []string{tasks[0].ID, tasks[1].ID, tasks[2].ID}
	wantOrder := []string{first, second, third}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("task order = %v, want creation order %v", gotOrder, wantOrder)
		}
	}

	seen := map[string]bool{}
	for _, task := range tasks {
		if task.Rank == "" {
			t.Fatalf("task %s has empty rank", task.ID)
		}
		if seen[task.Rank] {
			t.Fatalf("duplicate rank %q", task.Rank)
		}
		seen[task.Rank] = true
	}
	for i := 1; i < len(tasks); i++ {
		if !(tasks[i-1].Rank < tasks[i].Rank) {
			t.Fatalf("ranks not strictly ascending: %q then %q", tasks[i-1].Rank, tasks[i].Rank)
		}
	}
}

// The legacy status PATCH path remains public for the quick status
// dropdown, so a cross-column status change must preserve the ordering
// invariant even when no explicit neighbour context is supplied.
func TestPatchStatusAppendsToTargetColumnWithRank(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Patch Status Rank Project")

	doneA := createTaskInStatus(t, server, ownerToken, projectID, "Done A", "test@example.com", "done")
	doneB := createTaskInStatus(t, server, ownerToken, projectID, "Done B", "test@example.com", "done")
	mover := createTaskInStatus(t, server, ownerToken, projectID, "Mover", "test@example.com", "todo")

	rec := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+mover.ID, ownerToken, map[string]any{
		"status": "done",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("patch status: expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updated orderedTask
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("unmarshal patch response: %v", err)
	}
	if updated.Status != "done" {
		t.Fatalf("expected patched task status done, got %q", updated.Status)
	}
	if updated.Rank == "" {
		t.Fatalf("patch response missing rank")
	}

	doneTasks := tasksWithStatus(listTasks(t, server, ownerToken, projectID), "done")
	if len(doneTasks) != 3 {
		t.Fatalf("expected 3 done tasks, got %+v", doneTasks)
	}
	gotOrder := []string{doneTasks[0].ID, doneTasks[1].ID, doneTasks[2].ID}
	wantOrder := []string{doneA.ID, doneB.ID, mover.ID}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("done order after patch = %v, want %v", gotOrder, wantOrder)
		}
	}
	seen := map[string]bool{}
	for _, task := range doneTasks {
		if seen[task.Rank] {
			t.Fatalf("duplicate done rank %q after patch: %+v", task.Rank, doneTasks)
		}
		seen[task.Rank] = true
	}
}

// Appending new tasks concurrently must serialize rank allocation, not
// only event sequencing. Otherwise several creates can read the same
// max(rank) and commit duplicate ranks in the same column.
func TestConcurrentCreatesReceiveDistinctRanks(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Concurrent Create Rank Project")
	assigneeID := lookupUserIDByQuery(t, server, ownerToken, "test@example.com")

	const taskCount = 24
	start := make(chan struct{})
	var wg sync.WaitGroup
	codes := make([]int, taskCount)
	for i := range taskCount {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			rec := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", ownerToken, map[string]any{
				"title":       fmt.Sprintf("Concurrent %02d", i),
				"description": "created concurrently",
				"priority":    "medium",
				"assignee_id": assigneeID,
			})
			codes[i] = rec.Code
		}(i)
	}
	close(start)
	wg.Wait()

	for i, code := range codes {
		if code != http.StatusCreated {
			t.Fatalf("create %d: expected 201, got %d", i, code)
		}
	}

	tasks := listTasksAtPath(t, server, ownerToken, "/projects/"+projectID+"/tasks?limit=100")
	if len(tasks) != taskCount {
		t.Fatalf("expected %d tasks, got %d", taskCount, len(tasks))
	}
	seen := map[string]bool{}
	for _, task := range tasks {
		if task.Rank == "" {
			t.Fatalf("task %s has empty rank", task.ID)
		}
		if seen[task.Rank] {
			t.Fatalf("duplicate rank %q after concurrent creates: %+v", task.Rank, tasks)
		}
		seen[task.Rank] = true
	}
	for i := 1; i < len(tasks); i++ {
		if !(tasks[i-1].Rank < tasks[i].Rank) {
			t.Fatalf("ranks not strictly ascending after concurrent creates: %+v", tasks)
		}
	}
}
