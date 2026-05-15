//go:build integration
// +build integration

package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestWorkspaceMemberCanViewProjectAndLegacyAssigneePreserved(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Workspace Aware Project")

	var workspaceID uuid.UUID
	if err := pool.QueryRow(context.Background(), `select workspace_id from projects where id = $1`, projectID).Scan(&workspaceID); err != nil {
		t.Fatalf("load project workspace: %v", err)
	}

	// A plain workspace member who is neither owner nor a task assignee.
	memberToken := registerUser(t, server, "ws-member@example.com")
	memberID := lookupUserIDInDB(t, "ws-member@example.com")
	if _, err := pool.Exec(context.Background(), `
		insert into workspace_members (workspace_id, user_id, role) values ($1, $2, 'member')
	`, workspaceID, memberID); err != nil {
		t.Fatalf("insert workspace member: %v", err)
	}

	memberView := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID, memberToken, nil)
	if memberView.Code != http.StatusOK {
		t.Fatalf("expected workspace member to view project, got %d: %s", memberView.Code, memberView.Body.String())
	}

	// Legacy path: a task assignee who is NOT a workspace member must keep access.
	assigneeToken := registerUser(t, server, "legacy-assignee@example.com")
	_ = createTask(t, server, ownerToken, projectID, "Legacy assignee task", "legacy-assignee@example.com")

	assigneeView := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID, assigneeToken, nil)
	if assigneeView.Code != http.StatusOK {
		t.Fatalf("expected legacy task assignee to keep project access, got %d: %s", assigneeView.Code, assigneeView.Body.String())
	}

	// A user with no relationship to the workspace stays forbidden.
	outsiderToken := registerUser(t, server, "outsider@example.com")
	outsiderView := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID, outsiderToken, nil)
	if outsiderView.Code != http.StatusForbidden {
		t.Fatalf("expected outsider to be forbidden, got %d: %s", outsiderView.Code, outsiderView.Body.String())
	}
}

func TestWorkspaceOwnerAddsExistingUserByEmail(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Eng Org"})
	if createRecorder.Code != http.StatusCreated {
		t.Fatalf("create workspace: %d %s", createRecorder.Code, createRecorder.Body.String())
	}
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createRecorder.Body.Bytes(), &ws); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}

	memberToken := registerUser(t, server, "added-member@example.com")

	addRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "added-member@example.com",
		"role":  "member",
	})
	if addRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201 adding member, got %d: %s", addRecorder.Code, addRecorder.Body.String())
	}

	membersRecorder := doJSONRequest(t, server, http.MethodGet, "/workspaces/"+ws.ID+"/members", ownerToken, nil)
	if membersRecorder.Code != http.StatusOK {
		t.Fatalf("list members: %d %s", membersRecorder.Code, membersRecorder.Body.String())
	}
	var members struct {
		Members []struct {
			Email string `json:"email"`
			Role  string `json:"role"`
		} `json:"members"`
	}
	if err := json.Unmarshal(membersRecorder.Body.Bytes(), &members); err != nil {
		t.Fatalf("unmarshal members: %v", err)
	}
	foundMember := false
	for _, m := range members.Members {
		if m.Email == "added-member@example.com" && m.Role == "member" {
			foundMember = true
		}
	}
	if !foundMember {
		t.Fatalf("added member not present: %+v", members.Members)
	}

	// The added member should now see the workspace in their own list.
	listRecorder := doJSONRequest(t, server, http.MethodGet, "/workspaces", memberToken, nil)
	var list struct {
		Workspaces []struct {
			ID string `json:"id"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal member list: %v", err)
	}
	seen := false
	for _, w := range list.Workspaces {
		if w.ID == ws.ID {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("added member cannot see workspace %s in %+v", ws.ID, list.Workspaces)
	}
}

func TestWorkspacePlainMemberCannotAddMembers(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Gated Org"})
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createRecorder.Body.Bytes(), &ws)

	plainToken := registerUser(t, server, "plain@example.com")
	addPlain := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "plain@example.com",
		"role":  "member",
	})
	if addPlain.Code != http.StatusCreated {
		t.Fatalf("seed plain member: %d %s", addPlain.Code, addPlain.Body.String())
	}

	_ = registerUser(t, server, "victim@example.com")
	forbidden := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", plainToken, map[string]string{
		"email": "victim@example.com",
		"role":  "member",
	})
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected plain member to be forbidden from adding members, got %d: %s", forbidden.Code, forbidden.Body.String())
	}
}

func TestWorkspaceAddMemberRejectsUnregisteredEmail(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Org With Invites"})
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createRecorder.Body.Bytes(), &ws)

	recorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "nobody@example.com",
		"role":  "member",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unregistered email, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestWorkspaceMemberSeesWorkspaceProjectsInList(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)

	wsRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Shared Org"})
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(wsRecorder.Body.Bytes(), &ws); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}

	projRecorder := doJSONRequest(t, server, http.MethodPost, "/projects", ownerToken, map[string]string{
		"name":         "Shared Project",
		"workspace_id": ws.ID,
	})
	if projRecorder.Code != http.StatusCreated {
		t.Fatalf("create workspace project: %d %s", projRecorder.Code, projRecorder.Body.String())
	}
	var project struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(projRecorder.Body.Bytes(), &project); err != nil {
		t.Fatalf("unmarshal project: %v", err)
	}

	memberToken := registerUser(t, server, "list-member@example.com")
	addRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "list-member@example.com",
		"role":  "member",
	})
	if addRecorder.Code != http.StatusCreated {
		t.Fatalf("add member: %d %s", addRecorder.Code, addRecorder.Body.String())
	}

	listRecorder := doJSONRequest(t, server, http.MethodGet, "/projects", memberToken, nil)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list projects: %d %s", listRecorder.Code, listRecorder.Body.String())
	}
	var list struct {
		Projects []struct {
			ID string `json:"id"`
		} `json:"projects"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	found := false
	for _, p := range list.Projects {
		if p.ID == project.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("workspace member cannot see workspace project %s in list %+v (total=%d)", project.ID, list.Projects, list.Meta.Total)
	}
	if list.Meta.Total < 1 {
		t.Fatalf("expected list total to count workspace project, got %d", list.Meta.Total)
	}
}

func TestWorkspaceViewerAssigneeStillCannotCreateTasks(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Viewer Assignee Project")

	var workspaceID uuid.UUID
	if err := pool.QueryRow(context.Background(), `select workspace_id from projects where id = $1`, projectID).Scan(&workspaceID); err != nil {
		t.Fatalf("load project workspace: %v", err)
	}

	viewerToken := registerUser(t, server, "viewer-assignee@example.com")
	viewerID := lookupUserIDInDB(t, "viewer-assignee@example.com")
	if _, err := pool.Exec(context.Background(), `
		insert into workspace_members (workspace_id, user_id, role) values ($1, $2, 'viewer')
	`, workspaceID, viewerID); err != nil {
		t.Fatalf("insert viewer member: %v", err)
	}

	// Owner assigns the viewer a task: the viewer is now BOTH a workspace
	// viewer and a task assignee. Explicit viewer role must remain read-only.
	_ = createTask(t, server, ownerToken, projectID, "Task assigned to viewer", "viewer-assignee@example.com")

	createAttempt := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", viewerToken, map[string]string{
		"title":    "Viewer assignee should not create this",
		"priority": "low",
	})
	if createAttempt.Code != http.StatusForbidden {
		t.Fatalf("expected viewer-assignee task create forbidden, got %d: %s", createAttempt.Code, createAttempt.Body.String())
	}
}

func TestProjectCreateRespectsWorkspaceSelection(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	ownerID := lookupUserIDInDB(t, "test@example.com")
	personalID := personalWorkspaceID(t, server, pool, ownerToken, ownerID)

	// Explicitly created workspace the seed user owns.
	wsRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Team Alpha"})
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(wsRecorder.Body.Bytes(), &ws); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}

	scoped := doJSONRequest(t, server, http.MethodPost, "/projects", ownerToken, map[string]string{
		"name":         "Scoped Project",
		"workspace_id": ws.ID,
	})
	if scoped.Code != http.StatusCreated {
		t.Fatalf("create scoped project: %d %s", scoped.Code, scoped.Body.String())
	}
	var scopedProject struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(scoped.Body.Bytes(), &scopedProject); err != nil {
		t.Fatalf("unmarshal scoped project: %v", err)
	}
	if scopedProject.WorkspaceID != ws.ID {
		t.Fatalf("expected project in workspace %s, got %s", ws.ID, scopedProject.WorkspaceID)
	}

	defaulted := doJSONRequest(t, server, http.MethodPost, "/projects", ownerToken, map[string]string{
		"name": "Defaulted Project",
	})
	var defaultedProject struct {
		WorkspaceID string `json:"workspace_id"`
	}
	if err := json.Unmarshal(defaulted.Body.Bytes(), &defaultedProject); err != nil {
		t.Fatalf("unmarshal defaulted project: %v", err)
	}
	if defaultedProject.WorkspaceID != personalID.String() {
		t.Fatalf("expected default to personal workspace %s, got %s", personalID, defaultedProject.WorkspaceID)
	}

	// A workspace the seed user is not a member of.
	otherToken := registerUser(t, server, "other-owner@example.com")
	otherWS := doJSONRequest(t, server, http.MethodPost, "/workspaces", otherToken, map[string]string{"name": "Foreign Org"})
	var foreign struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(otherWS.Body.Bytes(), &foreign); err != nil {
		t.Fatalf("unmarshal foreign workspace: %v", err)
	}
	forbidden := doJSONRequest(t, server, http.MethodPost, "/projects", ownerToken, map[string]string{
		"name":         "Trespassing Project",
		"workspace_id": foreign.ID,
	})
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected 403 creating project in foreign workspace, got %d: %s", forbidden.Code, forbidden.Body.String())
	}
}

func TestWorkspaceViewerCanReadButCannotCreateTasks(t *testing.T) {
	server := newTestServer(t)
	pool := openTestPool(t)

	ownerToken := loginSeedUser(t, server)
	projectID := createProject(t, server, ownerToken, "Viewer Scoped Project")

	var workspaceID uuid.UUID
	if err := pool.QueryRow(context.Background(), `select workspace_id from projects where id = $1`, projectID).Scan(&workspaceID); err != nil {
		t.Fatalf("load project workspace: %v", err)
	}

	viewerToken := registerUser(t, server, "viewer@example.com")
	viewerID := lookupUserIDInDB(t, "viewer@example.com")
	if _, err := pool.Exec(context.Background(), `
		insert into workspace_members (workspace_id, user_id, role) values ($1, $2, 'viewer')
	`, workspaceID, viewerID); err != nil {
		t.Fatalf("insert viewer member: %v", err)
	}

	if r := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID, viewerToken, nil); r.Code != http.StatusOK {
		t.Fatalf("expected viewer to read project, got %d: %s", r.Code, r.Body.String())
	}
	if r := doJSONRequest(t, server, http.MethodGet, "/projects/"+projectID+"/tasks", viewerToken, nil); r.Code != http.StatusOK {
		t.Fatalf("expected viewer to read tasks, got %d: %s", r.Code, r.Body.String())
	}

	viewerCreate := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", viewerToken, map[string]string{
		"title":    "Viewer should not create this",
		"priority": "low",
	})
	if viewerCreate.Code != http.StatusForbidden {
		t.Fatalf("expected viewer task create forbidden, got %d: %s", viewerCreate.Code, viewerCreate.Body.String())
	}

	// A regular member in the same workspace can still create tasks.
	memberToken := registerUser(t, server, "writer@example.com")
	memberID := lookupUserIDInDB(t, "writer@example.com")
	if _, err := pool.Exec(context.Background(), `
		insert into workspace_members (workspace_id, user_id, role) values ($1, $2, 'member')
	`, workspaceID, memberID); err != nil {
		t.Fatalf("insert writer member: %v", err)
	}
	memberCreate := doJSONRequest(t, server, http.MethodPost, "/projects/"+projectID+"/tasks", memberToken, map[string]string{
		"title":    "Member can create this",
		"priority": "low",
	})
	if memberCreate.Code != http.StatusCreated {
		t.Fatalf("expected member task create to succeed, got %d: %s", memberCreate.Code, memberCreate.Body.String())
	}
}

func TestWorkspaceOwnerCreatesPendingInviteForUnregisteredEmail(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Invite Org"})
	var ws struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(createRecorder.Body.Bytes(), &ws); err != nil {
		t.Fatalf("unmarshal workspace: %v", err)
	}

	inviteRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/invites", ownerToken, map[string]string{
		"email": "future-user@example.com",
		"role":  "member",
	})
	if inviteRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating invite, got %d: %s", inviteRecorder.Code, inviteRecorder.Body.String())
	}
	var invite struct {
		Email  string `json:"email"`
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(inviteRecorder.Body.Bytes(), &invite); err != nil {
		t.Fatalf("unmarshal invite: %v", err)
	}
	if invite.Email != "future-user@example.com" || invite.Role != "member" || invite.Status != "pending" {
		t.Fatalf("unexpected invite payload: %+v", invite)
	}

	listRecorder := doJSONRequest(t, server, http.MethodGet, "/workspaces/"+ws.ID+"/invites", ownerToken, nil)
	if listRecorder.Code != http.StatusOK {
		t.Fatalf("list invites: %d %s", listRecorder.Code, listRecorder.Body.String())
	}
	var invites struct {
		Invites []struct {
			Email  string `json:"email"`
			Status string `json:"status"`
		} `json:"invites"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &invites); err != nil {
		t.Fatalf("unmarshal invites: %v", err)
	}
	found := false
	for _, i := range invites.Invites {
		if i.Email == "future-user@example.com" && i.Status == "pending" {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending invite not listed: %+v", invites.Invites)
	}
}

func TestWorkspacePlainMemberCannotCreateInvite(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Invite Gated Org"})
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createRecorder.Body.Bytes(), &ws)

	plainToken := registerUser(t, server, "invite-plain@example.com")
	addPlain := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/members", ownerToken, map[string]string{
		"email": "invite-plain@example.com",
		"role":  "member",
	})
	if addPlain.Code != http.StatusCreated {
		t.Fatalf("seed plain member: %d %s", addPlain.Code, addPlain.Body.String())
	}

	forbidden := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/invites", plainToken, map[string]string{
		"email": "someone@example.com",
		"role":  "member",
	})
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("expected plain member forbidden from inviting, got %d: %s", forbidden.Code, forbidden.Body.String())
	}
}

func TestWorkspaceInviteRejectsAlreadyRegisteredEmail(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{"name": "Invite Dedupe Org"})
	var ws struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(createRecorder.Body.Bytes(), &ws)

	_ = registerUser(t, server, "already-here@example.com")
	recorder := doJSONRequest(t, server, http.MethodPost, "/workspaces/"+ws.ID+"/invites", ownerToken, map[string]string{
		"email": "already-here@example.com",
		"role":  "member",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 inviting registered email, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestCreateWorkspaceMakesCreatorOwner(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)

	createRecorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{
		"name": "Platform Team",
	})
	if createRecorder.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", createRecorder.Code, createRecorder.Body.String())
	}

	var created struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Role       string `json:"role"`
		IsPersonal bool   `json:"is_personal"`
	}
	if err := json.Unmarshal(createRecorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal create response: %v", err)
	}
	if created.ID == "" || created.Name != "Platform Team" {
		t.Fatalf("unexpected created workspace: %+v", created)
	}
	if created.Role != "owner" {
		t.Fatalf("expected creator role owner, got %q", created.Role)
	}
	if created.IsPersonal {
		t.Fatalf("explicitly created workspace must not be personal")
	}

	listRecorder := doJSONRequest(t, server, http.MethodGet, "/workspaces", ownerToken, nil)
	var list struct {
		Workspaces []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(listRecorder.Body.Bytes(), &list); err != nil {
		t.Fatalf("unmarshal list response: %v", err)
	}
	found := false
	for _, ws := range list.Workspaces {
		if ws.ID == created.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("created workspace %s not present in list %+v", created.ID, list.Workspaces)
	}
}

func TestCreateWorkspaceRejectsBlankName(t *testing.T) {
	server := newTestServer(t)
	ownerToken := loginSeedUser(t, server)

	recorder := doJSONRequest(t, server, http.MethodPost, "/workspaces", ownerToken, map[string]string{
		"name": "   ",
	})
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for blank name, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestSeedUserHasPersonalWorkspace(t *testing.T) {
	server := newTestServer(t)

	ownerToken := loginSeedUser(t, server)

	recorder := doJSONRequest(t, server, http.MethodGet, "/workspaces", ownerToken, nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var response struct {
		Workspaces []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"workspaces"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal workspaces response: %v", err)
	}

	if len(response.Workspaces) != 1 {
		t.Fatalf("expected exactly 1 personal workspace, got %+v", response.Workspaces)
	}
	if response.Workspaces[0].Role != "owner" {
		t.Fatalf("expected seed user to be owner of personal workspace, got role %q", response.Workspaces[0].Role)
	}
	if response.Workspaces[0].ID == "" || response.Workspaces[0].Name == "" {
		t.Fatalf("expected workspace id and name to be populated, got %+v", response.Workspaces[0])
	}
}
