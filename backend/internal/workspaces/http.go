package workspaces

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/auth"
	"github.com/Vaibtan/TaskFlow-Golang/backend/internal/platform/httpx"
)

func (s *Service) MountRoutes(router chi.Router) {
	router.Get("/", s.handleList)
	router.Post("/", s.handleCreate)
	router.Get("/{workspaceID}/members", s.handleListMembers)
	router.Post("/{workspaceID}/members", s.handleAddMember)
	router.Get("/{workspaceID}/invites", s.handleListInvites)
	router.Post("/{workspaceID}/invites", s.handleCreateInvite)
}

func (s *Service) handleListInvites(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	workspaceID, err := parseWorkspaceID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	invites, err := s.ListInvites(r.Context(), identity, workspaceID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, InvitesResponse{Invites: invites})
}

func (s *Service) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	workspaceID, err := parseWorkspaceID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	var req CreateInviteRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	invite, err := s.CreateInvite(r.Context(), identity, workspaceID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, invite)
}

func parseWorkspaceID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "workspaceID"))
	if err != nil {
		return uuid.Nil, httpx.NotFoundError()
	}
	return id, nil
}

func (s *Service) handleListMembers(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	workspaceID, err := parseWorkspaceID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	members, err := s.Members(r.Context(), identity, workspaceID)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, MembersResponse{Members: members})
}

func (s *Service) handleAddMember(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())
	workspaceID, err := parseWorkspaceID(r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	var req AddMemberRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	member, err := s.AddMember(r.Context(), identity, workspaceID, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, member)
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())

	var req CreateRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.WriteError(w, r, httpx.ValidationError(map[string]string{"body": "is invalid"}))
		return
	}

	workspace, err := s.Create(r.Context(), identity, req)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, workspace)
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	identity, _ := auth.IdentityFromContext(r.Context())

	workspaces, err := s.List(r.Context(), identity)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}

	httpx.WriteJSON(w, http.StatusOK, ListResponse{Workspaces: workspaces})
}
