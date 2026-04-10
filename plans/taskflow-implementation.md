# Plan: TaskFlow Implementation

> Source PRD: [docs/taskflow-prd.md](../docs/taskflow-prd.md)

## Architectural decisions

- **Backend posture**: Go modular monolith with domain modules for auth, projects, tasks, users, and platform concerns
- **Frontend posture**: React + TypeScript with React Router, cached server state, optimistic task updates, and responsive board-first UX
- **Persistence**: PostgreSQL via Docker only, explicit up/down migrations, automatic migration on startup
- **Auth**: JWT bearer auth with bcrypt password hashing and route protection on both API and UI
- **Policy**: owner controls project metadata and all task fields, visible collaborators can create tasks, assignees can change only their assigned task status, owner or creator can delete tasks
- **Testing**: vertical TDD slices with behavior-focused integration tests on backend and user-visible behavior tests on frontend

---

## Phase 1: Auth Tracer Bullet

**User stories**: registration, login, token persistence, protected routes

### What to build

Deliver the complete authentication path end to end: register and login APIs, JWT issuance, password hashing, auth middleware, frontend auth forms, persisted session state, and route protection.

### Acceptance criteria

- [ ] User can register with valid name, email, and password
- [ ] User can log in and receive a JWT plus user payload
- [ ] Protected API routes reject unauthenticated requests with `401`
- [ ] Frontend persists session across refreshes and redirects unauthenticated users to `/login`

---

## Phase 2: Project Access Tracer Bullet

**User stories**: create project, list accessible projects, open project detail

### What to build

Deliver project creation and visibility rules end to end. A user can create a project, see owned projects and projects where they are an assignee, and load project details.

### Acceptance criteria

- [ ] Authenticated user can create a project
- [ ] Projects list shows owned projects and participated projects
- [ ] Project detail is visible only to the owner or assigned collaborators
- [ ] Project detail response includes project data plus tasks

---

## Phase 3: Task Lifecycle Tracer Bullet

**User stories**: create tasks, edit tasks, filter tasks, assign users, delete tasks

### What to build

Deliver task management end to end: assignee search, task creation, task editing, task filters, task deletion, and authorization behavior for owners, creators, and assignees.

### Acceptance criteria

- [ ] Visible collaborator can create a task in an accessible project
- [ ] Owner can edit any task field
- [ ] Assignee can update only the status of their assigned task
- [ ] Owner or task creator can delete a task
- [ ] Task list supports `status` and `assignee` filters

---

## Phase 4: UX Correctness Tracer Bullet

**User stories**: board view, optimistic status updates, visible feedback states, responsive layout

### What to build

Deliver the primary project workspace UX with grouped status columns, task modal flows, optimistic status changes, loading/error/empty states, and responsive behavior for mobile and desktop layouts.

### Acceptance criteria

- [ ] Project detail shows tasks grouped by status
- [ ] Drag or quick status change updates the UI optimistically
- [ ] Failed optimistic mutation rolls the UI back and shows an error
- [ ] No view fails silently or renders a blank state without explanation

---

## Phase 5: Hardening Tracer Bullet

**User stories**: stats, pagination, seeded evaluation path, operational reliability

### What to build

Deliver the operational and reviewer-facing polish: project stats endpoint, paginated list endpoints, seed flow, structured logs, graceful shutdown, health endpoints, Docker runtime, and README.

### Acceptance criteria

- [ ] `docker compose up` starts PostgreSQL, API, and frontend with no manual DB setup
- [ ] Seeded credentials allow immediate login after startup
- [ ] Stats endpoint returns counts by status and assignee
- [ ] Paginated endpoints return deterministic paging metadata
- [ ] README documents setup, architecture, API surface, and tradeoffs

---

## Phase 6: Optional Polish

**User stories**: dark mode and richer task interaction

### What to build

Add low-risk polish after all required and hardening phases are stable: persisted dark mode and drag-and-drop status changes built on the existing task status mutation contract.

### Acceptance criteria

- [ ] Theme preference persists across sessions
- [ ] Drag-and-drop moves tasks across status columns
- [ ] Optional polish does not complicate the core data or API model
