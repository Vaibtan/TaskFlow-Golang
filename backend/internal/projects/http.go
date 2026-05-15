package projects

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

func (s *Service) MountRoutes(router chi.Router) {
	router.Get("/", s.handleList)
	router.Post("/", s.handleCreate)
	router.Get("/{projectID}", s.handleDetail)
	router.Patch("/{projectID}", s.handleUpdate)
	router.Delete("/{projectID}", s.handleDelete)
	router.Get("/{projectID}/stats", s.handleStats)
	router.Get("/{projectID}/insights", s.handleInsights)
	router.Get("/{projectID}/events", s.handleEvents)
}

func (s *Service) handleEvents(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	after := int64(0)
	if raw := r.URL.Query().Get("after"); raw != "" {
		if parsed, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil && parsed >= 0 {
			after = parsed
		}
	}
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}

	events, err := s.Events(r.Context(), identity, projectID, after, limit)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, events)
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	page, limit := parsePage(r)

	projects, total, err := s.List(r.Context(), identity, page, limit)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ListResponse{
		Projects: projects,
		Meta:     Meta{Page: page, Limit: limit, Total: total},
	})
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	var req UpsertRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	project, err := s.Create(r.Context(), identity, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, project)
}

func (s *Service) handleDetail(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	project, err := s.Detail(r.Context(), identity, projectID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, project)
}

func (s *Service) handleUpdate(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	var req UpsertRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	project, err := s.Update(r.Context(), identity, projectID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, project)
}

func (s *Service) handleDelete(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	if err := s.Delete(r.Context(), identity, projectID); err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusNoContent, nil)
}

func (s *Service) handleStats(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	stats, err := s.Stats(r.Context(), identity, projectID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, stats)
}

func (s *Service) handleInsights(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	projectID, err := uuid.Parse(chi.URLParam(r, "projectID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	window, err := parseInsightsWindow(r.URL.Query().Get("window"))
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	insights, err := s.Insights(r.Context(), identity, projectID, window)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, insights)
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

func parseInsightsWindow(raw string) (time.Duration, error) {
	switch raw {
	case "", "30d":
		return 30 * 24 * time.Hour, nil
	case "7d":
		return 7 * 24 * time.Hour, nil
	case "90d":
		return 90 * 24 * time.Hour, nil
	default:
		return 0, httpx.ValidationError(map[string]string{"window": "must be one of 7d, 30d, or 90d"})
	}
}
