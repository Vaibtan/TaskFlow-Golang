package tasks

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

func (s *Service) MountProjectRoutes(router chi.Router) {
	router.Get("/{projectID}/tasks", s.handleList)
	router.Post("/{projectID}/tasks", s.handleCreate)
}

func (s *Service) MountTaskRoutes(router chi.Router) {
	router.Patch("/{taskID}", s.handleUpdate)
	router.Post("/{taskID}/move", s.handleMove)
	router.Delete("/{taskID}", s.handleDelete)
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	page, limit := parsePage(r)
	filters := map[string]string{
		"status":   r.URL.Query().Get("status"),
		"assignee": r.URL.Query().Get("assignee"),
	}

	tasks, total, err := s.List(r.Context(), identity, projectID, filters, page, limit)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ListResponse{
		Tasks: tasks,
		Meta:  Meta{Page: page, Limit: limit, Total: total},
	})
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	var req CreateRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	task, err := s.Create(r.Context(), identity, projectID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, task)
}

func (s *Service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	var req UpdateRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	task, err := s.Update(r.Context(), identity, taskID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, task)
}

func (s *Service) handleMove(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	var req MoveRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	task, err := s.Move(r.Context(), identity, taskID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, task)
}

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	if err := s.Delete(r.Context(), identity, taskID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func parsePage(r *http.Request) (int, int) {
	page := 1
	limit := 12
	if raw := r.URL.Query().Get("page"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			page = parsed
		}
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}
	return page, limit
}
