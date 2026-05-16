package collabdoc

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

// MountTaskRoutes registers the description-document routes under the
// task router (mounted at /tasks).
func (s *Service) MountTaskRoutes(router chi.Router) {
	router.Get("/{taskID}/description", s.handleGet)
	router.Put("/{taskID}/description", s.handleWrite)
}

type writeRequest struct {
	Text string `json:"text"`
}

func (s *Service) handleGet(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	doc, err := s.Get(r.Context(), identity, taskID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, doc)
}

func (s *Service) handleWrite(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	taskID, err := uuid.Parse(chi.URLParam(r, "taskID"))
	if err != nil {
		httpx.WriteError(w, r, httpx.NotFoundError())
		return
	}

	var req writeRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	doc, err := s.Write(r.Context(), identity, taskID, req.Text)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, doc)
}
