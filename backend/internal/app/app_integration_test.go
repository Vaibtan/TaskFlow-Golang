//go:build integration
// +build integration

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/app"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/config"
	platformdb "github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/db"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/logger"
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

	cfg := config.Load()
	cfg.DatabaseURL = getenv("TASKFLOW_TEST_DATABASE_URL", "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable")
	cfg.JWTSecret = "test-secret"
	cfg.SeedUserEmail = "test@example.com"
	cfg.SeedUserPassword = "password123"
	cfg.SeedUserName = "TaskFlow Demo"

	resetDatabase(t, cfg.DatabaseURL)

	application, err := app.New(cfg, logger.New("test"))
	if err != nil {
		t.Fatalf("create app: %v", err)
	}

	t.Cleanup(application.Close)
	server := httptest.NewServer(application.Router())
	t.Cleanup(server.Close)
	return server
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

	searchRecorder := doJSONRequest(t, server, http.MethodGet, "/users?query="+assigneeEmail, token, nil)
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

	recorder := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", token, map[string]string{
		"title":       title,
		"description": "Created during integration tests",
		"priority":    "medium",
		"assignee_id": searchResponse.Users[0].ID,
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

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
