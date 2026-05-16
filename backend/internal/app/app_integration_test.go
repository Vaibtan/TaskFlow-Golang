//go:build integration
// +build integration

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/app"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/config"
	platformdb "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRegisterAndLogin(t *testing.T) {
	server := newTestServer(t)

	registerPayload := map[string]string{
		"name":     "Casey Reviewer",
		"email":    "casey@example.com",
		"password": "password123",
	}
	registerRecorder := doJSONRequest(t, server, http.MethodPost, "/auth/register", "", registerPayload)
	if registerRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", registerRecorder.Code, registerRecorder.Body.String())
	}

	loginRecorder := doJSONRequest(t, server, http.MethodPost, "/auth/login", "", map[string]string{
		"email":    "casey@example.com",
		"password": "password123",
	})
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loginRecorder.Code, loginRecorder.Body.String())
	}
}

func TestProjectsRequireAuth(t *testing.T) {
	server := newTestServer(t)

	recorder := doJSONRequest(t, server, http.MethodGet, "/projects", "", nil)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestAssigneeCanUpdateStatusButNotPriority(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	collaboratorToken := registerUser(t, server, "collab@example.com")

	projectID := createProject(t, server, ownerToken, "Integration Project")
	taskID := createTask(t, server, ownerToken, projectID, "Task for collaborator", "collab@example.com")

	statusRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, collaboratorToken, map[string]string{
		"status": "done",
	})
	if statusRecorder.Code != http.StatusOK {
		t.Fatalf("expected status update to succeed, got %d: %s", statusRecorder.Code, statusRecorder.Body.String())
	}

	priorityRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, collaboratorToken, map[string]string{
		"priority": "high",
	})
	if priorityRecorder.Code != http.StatusForbidden {
		t.Fatalf("expected priority update to be forbidden, got %d: %s", priorityRecorder.Code, priorityRecorder.Body.String())
	}
}

func TestNewRequiresJWTSecret(t *testing.T) {
	cfg := config.Load()
	cfg.JWTSecret = ""

	application, err := app.New(cfg, logger.New("test"))
	if err == nil {
		if application != nil {
			application.Close()
		}
		t.Fatal("expected app initialization to fail without a JWT secret")
	}
}

func TestCreateTaskRejectsUnknownAssignee(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Validation Project")

	recorder := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", ownerToken, map[string]string{
		"title":       "Task with unknown assignee",
		"description": "Should fail validation",
		"priority":    "medium",
		"assignee_id": "11111111-1111-1111-1111-111111111111",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown assignee, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestUpdateTaskRejectsUnknownAssignee(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Validation Project")
	taskID := createTask(t, server, ownerToken, projectID, "Task for reassignment", "test@example.com")

	recorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]string{
		"assignee_id": "11111111-1111-1111-1111-111111111111",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown assignee, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestListTasksRejectsInvalidAssigneeFilter(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Filter Validation Project")
	_ = createTask(t, server, ownerToken, projectID, "Task for filtering", "test@example.com")

	recorder := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/tasks?assignee=not-a-uuid", ownerToken, nil)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid assignee filter, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestMetricsTrackAuthAttemptsByEndpointAndResult(t *testing.T) {
	server := newTestServer(t)

	registerPayload := map[string]string{
		"name":     "Telemetry User",
		"email":    "telemetry@example.com",
		"password": "password123",
	}
	registerRecorder := doJSONRequest(t, server, http.MethodPost, "/auth/register", "", registerPayload)
	if registerRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", registerRecorder.Code, registerRecorder.Body.String())
	}

	loginRecorder := doJSONRequest(t, server, http.MethodPost, "/auth/login", "", map[string]string{
		"email":    "telemetry@example.com",
		"password": "password123",
	})
	if loginRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loginRecorder.Code, loginRecorder.Body.String())
	}

	failedLoginRecorder := doJSONRequest(t, server, http.MethodPost, "/auth/login", "", map[string]string{
		"email":    "telemetry@example.com",
		"password": "wrong-password",
	})
	if failedLoginRecorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", failedLoginRecorder.Code, failedLoginRecorder.Body.String())
	}

	metrics := scrapeMetrics(t, server)
	expected := []string{
		`taskflow_auth_attempts_total{endpoint="register",result="success"} 1`,
		`taskflow_auth_attempts_total{endpoint="login",result="success"} 1`,
		`taskflow_auth_attempts_total{endpoint="login",result="unauthorized"} 1`,
	}
	for _, fragment := range expected {
		if !strings.Contains(metrics, fragment) {
			t.Fatalf("expected metrics output to contain %q, got %s", fragment, metrics)
		}
	}
}

func TestMetricsTrackProjectAndTaskMutations(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Telemetry Project")

	projectUpdateRecorder := doJSONRequest(t, server, http.MethodPatch, "/projects/"+projectID, ownerToken, map[string]string{
		"name":        "Telemetry Project Updated",
		"description": "Updated for metrics assertions",
	})
	if projectUpdateRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", projectUpdateRecorder.Code, projectUpdateRecorder.Body.String())
	}

	taskID := createTask(t, server, ownerToken, projectID, "Tracked task", "test@example.com")

	taskUpdateRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]string{
		"title":  "Tracked task updated",
		"status": "done",
	})
	if taskUpdateRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", taskUpdateRecorder.Code, taskUpdateRecorder.Body.String())
	}

	taskDeleteRecorder := doJSONRequest(t, server, http.MethodDelete, "/tasks/"+taskID, ownerToken, nil)
	if taskDeleteRecorder.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", taskDeleteRecorder.Code, taskDeleteRecorder.Body.String())
	}

	projectDeleteRecorder := doJSONRequest(t, server, http.MethodDelete, "/projects/"+projectID, ownerToken, nil)
	if projectDeleteRecorder.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", projectDeleteRecorder.Code, projectDeleteRecorder.Body.String())
	}

	metrics := scrapeMetrics(t, server)
	expected := []string{
		`taskflow_project_mutations_total{action="create",result="success"} 1`,
		`taskflow_project_mutations_total{action="update",result="success"} 1`,
		`taskflow_project_mutations_total{action="delete",result="success"} 1`,
		`taskflow_task_mutations_total{action="create",result="success"} 1`,
		`taskflow_task_mutations_total{action="update",result="success"} 1`,
		`taskflow_task_mutations_total{action="delete",result="success"} 1`,
	}
	for _, fragment := range expected {
		if !strings.Contains(metrics, fragment) {
			t.Fatalf("expected metrics output to contain %q, got %s", fragment, metrics)
		}
	}
}

func TestMetricsTrackTaskStatusTransitions(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Transition Project")
	taskID := createTask(t, server, ownerToken, projectID, "Transition task", "test@example.com")

	updateRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+taskID, ownerToken, map[string]string{
		"status": "in_progress",
	})
	if updateRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", updateRecorder.Code, updateRecorder.Body.String())
	}

	metrics := scrapeMetrics(t, server)
	fragment := `taskflow_task_status_transitions_total{from_status="todo",to_status="in_progress"} 1`
	if !strings.Contains(metrics, fragment) {
		t.Fatalf("expected metrics output to contain %q, got %s", fragment, metrics)
	}
}

func TestProjectInsightsSummarizeWorkloadThroughputAndActivity(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Insights Project")
	doneTaskID := createTask(t, server, ownerToken, projectID, "Completed task", "test@example.com")

	overdueDate := time.Now().AddDate(0, 0, -2).Format("2006-01-02")
	overdueRecorder := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", ownerToken, map[string]string{
		"title":       "Overdue task",
		"description": "Should count as overdue",
		"priority":    "high",
		"assignee_id": lookupUserIDByQuery(t, server, ownerToken, "test@example.com"),
		"due_date":    overdueDate,
	})
	if overdueRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", overdueRecorder.Code, overdueRecorder.Body.String())
	}

	progressRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+doneTaskID, ownerToken, map[string]string{
		"status": "in_progress",
	})
	if progressRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", progressRecorder.Code, progressRecorder.Body.String())
	}

	doneRecorder := doJSONRequest(t, server, http.MethodPatch, "/tasks/"+doneTaskID, ownerToken, map[string]string{
		"status": "done",
	})
	if doneRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", doneRecorder.Code, doneRecorder.Body.String())
	}

	insightsRecorder := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/insights?window=30d", ownerToken, nil)
	if insightsRecorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", insightsRecorder.Code, insightsRecorder.Body.String())
	}

	var response struct {
		Summary struct {
			TotalTasks           int     `json:"total_tasks"`
			OverdueTasks         int     `json:"overdue_tasks"`
			CompletedInWindow    int     `json:"completed_in_window"`
			AverageCycleTimeDays float64 `json:"average_cycle_time_days"`
		} `json:"summary"`
		ByStatus           map[string]int `json:"by_status"`
		ByPriority         map[string]int `json:"by_priority"`
		WorkloadByAssignee []struct {
			Name    string `json:"name"`
			Total   int    `json:"total"`
			Overdue int    `json:"overdue"`
		} `json:"workload_by_assignee"`
		Throughput []struct {
			Date      string `json:"date"`
			Completed int    `json:"completed"`
		} `json:"throughput"`
		RecentActivity []struct {
			EventType string `json:"event_type"`
			TaskTitle string `json:"task_title"`
		} `json:"recent_activity"`
	}
	if err := json.Unmarshal(insightsRecorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal insights response: %v", err)
	}

	if response.Summary.TotalTasks != 2 {
		t.Fatalf("expected 2 total tasks, got %d", response.Summary.TotalTasks)
	}
	if response.Summary.OverdueTasks != 1 {
		t.Fatalf("expected 1 overdue task, got %d", response.Summary.OverdueTasks)
	}
	if response.Summary.CompletedInWindow != 1 {
		t.Fatalf("expected 1 completed task in window, got %d", response.Summary.CompletedInWindow)
	}
	if response.ByStatus["done"] != 1 || response.ByStatus["todo"] != 1 {
		t.Fatalf("unexpected by_status payload: %+v", response.ByStatus)
	}
	if response.ByPriority["high"] != 1 || response.ByPriority["medium"] != 1 {
		t.Fatalf("unexpected by_priority payload: %+v", response.ByPriority)
	}
	if len(response.WorkloadByAssignee) == 0 || response.WorkloadByAssignee[0].Total < 2 {
		t.Fatalf("expected workload data, got %+v", response.WorkloadByAssignee)
	}
	if len(response.Throughput) == 0 {
		t.Fatalf("expected throughput data, got %+v", response.Throughput)
	}
	if len(response.RecentActivity) < 3 {
		t.Fatalf("expected recent activity entries, got %+v", response.RecentActivity)
	}
}

func TestProjectsPaginationUsesStableOrderForSameTimestamp(t *testing.T) {
	server := newTestServer(t)

	userEmail := "stable-projects@example.com"
	userToken := registerUser(t, server, userEmail)
	userID := lookupUserIDInDB(t, userEmail)
	pool := openTestPool(t)
	workspaceID := personalWorkspaceID(t, server, pool, userToken, userID)

	createdAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	firstID := uuid.MustParse("00000000-0000-0000-0000-000000000001")
	secondID := uuid.MustParse("00000000-0000-0000-0000-000000000002")

	if _, err := pool.Exec(context.Background(), `
		insert into projects (id, name, description, owner_id, workspace_id, created_at)
		values ($1, 'Stable Project A', 'same timestamp', $3, $5, $4),
		       ($2, 'Stable Project B', 'same timestamp', $3, $5, $4)
	`, firstID, secondID, userID, createdAt, workspaceID); err != nil {
		t.Fatalf("insert stable projects: %v", err)
	}

	firstPage := doJSONRequest(t, server, http.MethodGet, "/projects?page=1&limit=1", userToken, nil)
	if firstPage.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", firstPage.Code, firstPage.Body.String())
	}
	secondPage := doJSONRequest(t, server, http.MethodGet, "/projects?page=2&limit=1", userToken, nil)
	if secondPage.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", secondPage.Code, secondPage.Body.String())
	}

	var pageOne struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(firstPage.Body.Bytes(), &pageOne); err != nil {
		t.Fatalf("unmarshal first page: %v", err)
	}
	var pageTwo struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(secondPage.Body.Bytes(), &pageTwo); err != nil {
		t.Fatalf("unmarshal second page: %v", err)
	}

	if len(pageOne.Projects) != 1 || len(pageTwo.Projects) != 1 {
		t.Fatalf("expected 1 project per page, got %+v and %+v", pageOne.Projects, pageTwo.Projects)
	}
	if pageOne.Projects[0].ID != secondID.String() {
		t.Fatalf("expected newest tie-break project %s on first page, got %s", secondID, pageOne.Projects[0].ID)
	}
	if pageTwo.Projects[0].ID != firstID.String() {
		t.Fatalf("expected second project %s on second page, got %s", firstID, pageTwo.Projects[0].ID)
	}
}

func TestTaskPaginationUsesStableRankOrder(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	ownerID := lookupUserIDInDB(t, "test@example.com")
	projectID := createProject(t, server, ownerToken, "Stable Task Project")
	pool := openTestPool(t)

	createdAt := time.Date(2026, time.February, 3, 4, 5, 6, 0, time.UTC)
	firstID := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	secondID := uuid.MustParse("10000000-0000-0000-0000-000000000002")

	if _, err := pool.Exec(context.Background(), `
		insert into tasks (
			id, title, description, status, priority, project_id, assignee_id, created_by, created_at, updated_at, rank
		)
		values
			($1, 'Stable Task A', 'same timestamp', 'todo', 'medium', $3, $4, $4, $5, $5, '000001'),
			($2, 'Stable Task B', 'same timestamp', 'todo', 'medium', $3, $4, $4, $5, $5, '000002')
	`, firstID, secondID, projectID, ownerID, createdAt); err != nil {
		t.Fatalf("insert stable tasks: %v", err)
	}

	firstPage := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/tasks?page=1&limit=1", ownerToken, nil)
	if firstPage.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", firstPage.Code, firstPage.Body.String())
	}
	secondPage := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/tasks?page=2&limit=1", ownerToken, nil)
	if secondPage.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", secondPage.Code, secondPage.Body.String())
	}

	var pageOne struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(firstPage.Body.Bytes(), &pageOne); err != nil {
		t.Fatalf("unmarshal first page: %v", err)
	}
	var pageTwo struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(secondPage.Body.Bytes(), &pageTwo); err != nil {
		t.Fatalf("unmarshal second page: %v", err)
	}

	if len(pageOne.Tasks) != 1 || len(pageTwo.Tasks) != 1 {
		t.Fatalf("expected 1 task per page, got %+v and %+v", pageOne.Tasks, pageTwo.Tasks)
	}
	if pageOne.Tasks[0].ID != firstID.String() {
		t.Fatalf("expected lower-rank task %s on first page, got %s", firstID, pageOne.Tasks[0].ID)
	}
	if pageTwo.Tasks[0].ID != secondID.String() {
		t.Fatalf("expected second task %s on second page, got %s", secondID, pageTwo.Tasks[0].ID)
	}
}

func TestRecoveredPanicsStillEmitLogsAndMetrics(t *testing.T) {
	var logOutput bytes.Buffer
	requestLogger := slog.New(slog.NewJSONHandler(&logOutput, nil))
	application := newTestApplication(t, requestLogger)

	router, ok := application.Router().(*chi.Mux)
	if !ok {
		t.Fatalf("expected chi router, got %T", application.Router())
	}
	router.Get("/panic", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})

	server := httptest.NewServer(application.Router())
	t.Cleanup(server.Close)

	panicRecorder := doJSONRequest(t, server, http.MethodGet, "/panic", "", nil)
	if panicRecorder.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", panicRecorder.Code, panicRecorder.Body.String())
	}

	logs := logOutput.String()
	if !strings.Contains(logs, `"path":"/panic"`) || !strings.Contains(logs, `"status":500`) {
		t.Fatalf("expected recovered panic request to be logged with status 500, got %s", logs)
	}

	metrics := scrapeMetrics(t, server)
	fragment := `taskflow_http_requests_total{method="GET",route="/panic",status_class="5xx"} 1`
	if !strings.Contains(metrics, fragment) {
		t.Fatalf("expected panic request metrics, got %s", metrics)
	}
}

func TestConcurrentTaskUpdatePreservesCommittedStatus(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Concurrent Project")
	taskID := createTask(t, server, ownerToken, projectID, "Concurrent Task", "test@example.com")
	pool := openTestPool(t)

	lockCtx := context.Background()
	lockTx, err := pool.Begin(lockCtx)
	if err != nil {
		t.Fatalf("begin lock tx: %v", err)
	}
	defer lockTx.Rollback(lockCtx)

	var locked int
	if err := lockTx.QueryRow(lockCtx, `select 1 from tasks where id = $1 for update`, taskID).Scan(&locked); err != nil {
		t.Fatalf("lock task row: %v", err)
	}

	var (
		recorderCh = make(chan *httptest.ResponseRecorder, 1)
		errorCh    = make(chan error, 1)
		wg         sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		payload, err := json.Marshal(map[string]string{"title": "Concurrent Task Renamed"})
		if err != nil {
			errorCh <- err
			return
		}

		req := httptest.NewRequest(http.MethodPatch, server.URL+"/tasks/"+taskID, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+ownerToken)

		recorder := httptest.NewRecorder()
		server.Config.Handler.ServeHTTP(recorder, req)
		recorderCh <- recorder
	}()

	time.Sleep(200 * time.Millisecond)

	lockErr := error(nil)
	if _, err := lockTx.Exec(lockCtx, `
		update tasks
		set status = 'done',
		    completed_at = now(),
		    updated_at = now()
		where id = $1
	`, taskID); err != nil {
		lockErr = err
	}
	if lockErr == nil {
		lockErr = lockTx.Commit(lockCtx)
	}
	if lockErr != nil {
		t.Fatalf("commit status update: %v", lockErr)
	}

	wg.Wait()
	select {
	case err := <-errorCh:
		t.Fatalf("build concurrent request: %v", err)
	default:
	}

	var recorder *httptest.ResponseRecorder
	select {
	case recorder = <-recorderCh:
	default:
		t.Fatal("expected update response recorder")
	}
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Title  string `json:"title"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal update response: %v", err)
	}
	if response.Title != "Concurrent Task Renamed" {
		t.Fatalf("expected renamed title, got %q", response.Title)
	}
	if response.Status != "done" {
		t.Fatalf("expected committed status to be preserved, got %q", response.Status)
	}

	var (
		status      string
		completedAt *time.Time
	)
	if err := pool.QueryRow(context.Background(), `
		select status, completed_at
		from tasks
		where id = $1
	`, taskID).Scan(&status, &completedAt); err != nil {
		t.Fatalf("load updated task: %v", err)
	}
	if status != "done" {
		t.Fatalf("expected task status done in database, got %q", status)
	}
	if completedAt == nil {
		t.Fatal("expected completed_at to remain set")
	}
}

func TestSeedRestoresProjectAndTasks(t *testing.T) {
	cfg := config.Load()
	cfg.DatabaseURL = getenv("TASKFLOW_TEST_DATABASE_URL", "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable")

	resetDatabase(t, cfg.DatabaseURL)

	pool, err := pgxpool.New(context.Background(), cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	seedCfg := platformdb.SeedConfig{
		Name:     "TaskFlow Demo",
		Email:    "test@example.com",
		Password: "password123",
	}
	if err := platformdb.Seed(context.Background(), pool, seedCfg); err != nil {
		t.Fatalf("seed initial data: %v", err)
	}

	if _, err := pool.Exec(context.Background(), `
		delete from tasks where project_id in (
			select id from projects where owner_id = (select id from users where email = $1)
		)
	`, seedCfg.Email); err != nil {
		t.Fatalf("delete seeded tasks: %v", err)
	}
	if _, err := pool.Exec(context.Background(), `
		delete from projects where owner_id = (select id from users where email = $1)
	`, seedCfg.Email); err != nil {
		t.Fatalf("delete seeded projects: %v", err)
	}

	if err := platformdb.Seed(context.Background(), pool, seedCfg); err != nil {
		t.Fatalf("seed restored data: %v", err)
	}

	var (
		userCount    int
		projectCount int
		taskCount    int
	)
	if err := pool.QueryRow(context.Background(), `select count(*) from users where email = $1`, seedCfg.Email).Scan(&userCount); err != nil {
		t.Fatalf("count seed users: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		select count(*) from projects where owner_id = (select id from users where email = $1)
	`, seedCfg.Email).Scan(&projectCount); err != nil {
		t.Fatalf("count seed projects: %v", err)
	}
	if err := pool.QueryRow(context.Background(), `
		select count(*) from tasks where created_by = (select id from users where email = $1)
	`, seedCfg.Email).Scan(&taskCount); err != nil {
		t.Fatalf("count seed tasks: %v", err)
	}

	if userCount != 1 {
		t.Fatalf("expected 1 seed user, got %d", userCount)
	}
	if projectCount != 1 {
		t.Fatalf("expected 1 seed project, got %d", projectCount)
	}
	if taskCount != 3 {
		t.Fatalf("expected 3 seed tasks, got %d", taskCount)
	}
}

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	application := newTestApplication(t, logger.New("test"))
	server := httptest.NewServer(application.Router())
	t.Cleanup(server.Close)
	return server
}

func newTestApplication(t *testing.T, requestLogger *slog.Logger) *app.App {
	t.Helper()

	cfg := config.Load()
	cfg.DatabaseURL = getenv("TASKFLOW_TEST_DATABASE_URL", "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable")
	cfg.JWTSecret = "test-secret"
	cfg.SeedUserEmail = "test@example.com"
	cfg.SeedUserPassword = "password123"
	cfg.SeedUserName = "TaskFlow Demo"

	resetDatabase(t, cfg.DatabaseURL)

	if requestLogger == nil {
		requestLogger = logger.New("test")
	}

	application, err := app.New(cfg, requestLogger)
	if err != nil {
		t.Fatalf("create app: %v", err)
	}

	t.Cleanup(application.Close)
	return application
}

func resetDatabase(t *testing.T, databaseURL string) {
	t.Helper()

	if err := platformdb.RunMigrations(context.Background(), databaseURL); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer pool.Close()

	if _, err := pool.Exec(context.Background(), `truncate table tasks, projects, users cascade`); err != nil {
		t.Fatalf("truncate db: %v", err)
	}
}

func openTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	databaseURL := getenv("TASKFLOW_TEST_DATABASE_URL", "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable")
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// waitForLockWaiter blocks until some backend (other than the probe) is
// actively waiting on a lock while running a query matching fragment.
// This replaces sleep-based timing assumptions in concurrency tests.
func waitForLockWaiter(t *testing.T, pool *pgxpool.Pool, fragment string) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		if err := pool.QueryRow(context.Background(), `
			select count(*) from pg_stat_activity
			where datname = current_database()
			  and pid <> pg_backend_pid()
			  and wait_event_type = 'Lock'
			  and state = 'active'
			  and query ilike '%' || $1 || '%'
		`, fragment).Scan(&count); err != nil {
			t.Fatalf("probe pg_stat_activity: %v", err)
		}
		if count > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for a backend blocked on a lock matching %q", fragment)
}

func lookupUserIDInDB(t *testing.T, email string) uuid.UUID {
	t.Helper()

	pool := openTestPool(t)
	var userID uuid.UUID
	if err := pool.QueryRow(context.Background(), `select id from users where email = $1`, email).Scan(&userID); err != nil {
		t.Fatalf("lookup user id: %v", err)
	}
	return userID
}

func personalWorkspaceID(t *testing.T, server *httptest.Server, pool *pgxpool.Pool, token string, userID uuid.UUID) uuid.UUID {
	t.Helper()

	provision := doJSONRequest(t, server, http.MethodGet, "/workspaces", token, nil)
	if provision.Code != http.StatusOK {
		t.Fatalf("provision personal workspace: %d %s", provision.Code, provision.Body.String())
	}

	var workspaceID uuid.UUID
	if err := pool.QueryRow(context.Background(), `
		select id from workspaces where owner_id = $1 and is_personal limit 1
	`, userID).Scan(&workspaceID); err != nil {
		t.Fatalf("lookup personal workspace: %v", err)
	}
	return workspaceID
}

func loginSeedUser(t *testing.T, server *httptest.Server) string {
	t.Helper()
	recorder := doJSONRequest(t, server, http.MethodPost, "/auth/login", "", map[string]string{
		"email":    "test@example.com",
		"password": "password123",
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("login seed user: %d %s", recorder.Code, recorder.Body.String())
	}
	return extractToken(t, recorder.Body.Bytes())
}

func registerUser(t *testing.T, server *httptest.Server, email string) string {
	t.Helper()
	recorder := doJSONRequest(t, server, http.MethodPost, "/auth/register", "", map[string]string{
		"name":     "Collaborator",
		"email":    email,
		"password": "password123",
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("register user: %d %s", recorder.Code, recorder.Body.String())
	}
	return extractToken(t, recorder.Body.Bytes())
}

func createProject(t *testing.T, server *httptest.Server, token, name string) string {
	t.Helper()
	recorder := doJSONRequest(t, server, http.MethodPost, "/projects", token, map[string]string{
		"name":        name,
		"description": "Project for integration tests",
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create project: %d %s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal project response: %v", err)
	}
	return response.ID
}

func createTask(t *testing.T, server *httptest.Server, token, projectID, title, assigneeEmail string) string {
	t.Helper()

	recorder := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", token, map[string]string{
		"title":       title,
		"description": "Created during integration tests",
		"priority":    "medium",
		"assignee_id": lookupUserIDByQuery(t, server, token, assigneeEmail),
	})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("create task: %d %s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal task response: %v", err)
	}
	return response.ID
}

func lookupUserIDByQuery(t *testing.T, server *httptest.Server, token, query string) string {
	t.Helper()

	searchRecorder := doJSONRequest(t, server, http.MethodGet, "/users?query="+query, token, nil)
	if searchRecorder.Code != http.StatusOK {
		t.Fatalf("search users: %d %s", searchRecorder.Code, searchRecorder.Body.String())
	}

	var searchResponse struct {
		Users []struct {
			ID string `json:"id"`
		} `json:"users"`
	}
	if err := json.Unmarshal(searchRecorder.Body.Bytes(), &searchResponse); err != nil {
		t.Fatalf("unmarshal search response: %v", err)
	}
	if len(searchResponse.Users) == 0 {
		t.Fatalf("expected at least one user for query %q", query)
	}

	return searchResponse.Users[0].ID
}

func doJSONRequest(t *testing.T, server *httptest.Server, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()

	var payload bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&payload).Encode(body); err != nil {
			t.Fatalf("encode payload: %v", err)
		}
	}

	req := httptest.NewRequest(method, server.URL+path, &payload)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	recorder := httptest.NewRecorder()
	server.Config.Handler.ServeHTTP(recorder, req)
	return recorder
}

func extractToken(t *testing.T, body []byte) string {
	t.Helper()

	var response struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatalf("unmarshal auth response: %v", err)
	}
	return response.Token
}

func scrapeMetrics(t *testing.T, server *httptest.Server) string {
	t.Helper()

	recorder := doJSONRequest(t, server, http.MethodGet, "/metrics", "", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("scrape metrics: %d %s", recorder.Code, recorder.Body.String())
	}

	return recorder.Body.String()
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
