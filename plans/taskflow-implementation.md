# Plan: TaskFlow Implementation

> Source PRD: [docs/taskflow-prd.md](../docs/taskflow-prd.md)

## Architectural decisions

- **Backend posture**: Go modular monolith with domain modules for auth, projects, tasks, users, and platform concerns
- **Frontend posture**: React + TypeScript with React Router, cached server state, optimistic task updates, and responsive board-first UX
- **Persistence**: PostgreSQL via Docker only, explicit up/down migrations, automatic migration on startup
- **Auth**: JWT bearer auth with bcrypt password hashing and route protection on both API and UI
- **Policy**: owner controls project metadata and all task fields, visible collaborators can create tasks, assignees can change only their assigned task status, owner or creator can delete tasks
- **Testing**: vertical TDD slices with behavior-focused integration tests on backend and user-visible behavior tests on frontend
- **Observability split**: operational telemetry lives outside the product UI via Prometheus and Grafana; product-facing insights live inside the app
- **Metrics discipline**: Prometheus metrics use only low-cardinality labels such as route templates, status classes, actions, and bounded enums
- **Analytics correctness**: in-app project insights should be backed by explicit task lifecycle data such as completion timestamps and task events, not inferred loosely from `updated_at`

---

## Phase 1: Auth Tracer Bullet

**User stories**: registration, login, token persistence, protected routes

### What to build

Deliver the complete authentication path end to end: register and login APIs, JWT issuance, password hashing, auth middleware, frontend auth forms, persisted session state, and route protection.

### Acceptance criteria

- [x] User can register with valid name, email, and password
- [x] User can log in and receive a JWT plus user payload
- [x] Protected API routes reject unauthenticated requests with `401`
- [x] Frontend persists session across refreshes and redirects unauthenticated users to `/login`

---

## Phase 2: Project Access Tracer Bullet

**User stories**: create project, list accessible projects, open project detail

### What to build

Deliver project creation and visibility rules end to end. A user can create a project, see owned projects and projects where they are an assignee, and load project details.

### Acceptance criteria

- [x] Authenticated user can create a project
- [x] Projects list shows owned projects and participated projects
- [x] Project detail is visible only to the owner or assigned collaborators
- [x] Project detail response includes project data plus tasks

---

## Phase 3: Task Lifecycle Tracer Bullet

**User stories**: create tasks, edit tasks, filter tasks, assign users, delete tasks

### What to build

Deliver task management end to end: assignee search, task creation, task editing, task filters, task deletion, and authorization behavior for owners, creators, and assignees.

### Acceptance criteria

- [x] Visible collaborator can create a task in an accessible project
- [x] Owner can edit any task field
- [x] Assignee can update only the status of their assigned task
- [x] Owner or task creator can delete a task
- [x] Task list supports `status` and `assignee` filters

---

## Phase 4: UX Correctness Tracer Bullet

**User stories**: board view, optimistic status updates, visible feedback states, responsive layout

### What to build

Deliver the primary project workspace UX with grouped status columns, task modal flows, optimistic status changes, loading/error/empty states, and responsive behavior for mobile and desktop layouts.

### Acceptance criteria

- [x] Project detail shows tasks grouped by status
- [x] Drag or quick status change updates the UI optimistically
- [x] Failed optimistic mutation rolls the UI back and shows an error
- [x] No view fails silently or renders a blank state without explanation

---

## Phase 5: Hardening Tracer Bullet

**User stories**: stats, pagination, seeded evaluation path, operational reliability

### What to build

Deliver the operational and reviewer-facing polish: project stats endpoint, paginated list endpoints, seed flow, structured logs, graceful shutdown, health endpoints, Docker runtime, and README.

### Acceptance criteria

- [x] `docker compose up` starts PostgreSQL, API, and frontend with no manual DB setup
- [x] Seeded credentials allow immediate login after startup
- [x] Stats endpoint returns counts by status and assignee
- [x] Paginated endpoints return deterministic paging metadata
- [x] README documents setup, architecture, API surface, and tradeoffs

---

## Phase 6: Optional Polish

**User stories**: dark mode and richer task interaction

### What to build

Add low-risk polish after all required and hardening phases are stable: persisted dark mode and drag-and-drop status changes built on the existing task status mutation contract.

### Acceptance criteria

- [x] Theme preference persists across sessions
- [x] Drag-and-drop moves tasks across status columns
- [x] Optional polish does not complicate the core data or API model

---

## Phase 7: Operational Metrics Foundation

**User stories**: service health visibility, request latency visibility, backend capacity visibility

### What to build

Deliver the first observability slice end to end: a scrapeable metrics endpoint, HTTP request instrumentation, normalized route labeling, and database pool visibility. This phase is for operators and developers, not end users.

### Acceptance criteria

- [x] API exposes a Prometheus-compatible metrics endpoint
- [x] Request rate, request latency, and in-flight request metrics are available for all HTTP routes
- [x] Route labels use normalized route patterns rather than raw request paths
- [x] Database pool usage and wait-time metrics are exposed
- [x] Go runtime and process metrics are visible alongside application metrics

---

## Phase 8: Domain Metrics and Workflow Signals

**User stories**: auth reliability visibility, project mutation visibility, task workflow visibility

### What to build

Deliver business-relevant operational signals across auth, projects, and tasks. Track success and failure outcomes for auth and mutation flows, plus bounded workflow movement across task statuses.

### Acceptance criteria

- [x] Login and registration attempts are counted by endpoint and result
- [x] Project create, update, and delete operations are counted by action and result
- [x] Task create, update, and delete operations are counted by action and result
- [x] Task status transitions are counted by `from_status` and `to_status`
- [x] No telemetry uses high-cardinality labels such as user IDs, emails, project IDs, or task IDs

---

## Phase 9: Monitoring Stack and Ops Dashboard

**User stories**: local observability stack, operational dashboard, baseline alert readiness

### What to build

Deliver a local monitoring stack around the existing app with Prometheus and Grafana, plus a preprovisioned operational dashboard that makes the API and database health legible during development and demos.

### Acceptance criteria

- [x] Docker Compose can start Prometheus and Grafana alongside the existing stack
- [x] Prometheus scrapes the API metrics endpoint successfully
- [x] Grafana is provisioned automatically with the Prometheus datasource
- [x] An operational dashboard includes traffic, error rate, latency, DB pool, goroutine, memory, and task/auth activity panels
- [x] Dashboard panels remain useful at the service level and do not rely on high-cardinality labels

---

## Phase 10: Product Insights Data Model

**User stories**: accurate throughput reporting, accurate cycle-time reporting, recent activity tracking

### What to build

Deliver the data model needed for in-app analytics. Record explicit task lifecycle milestones so project insights are based on durable domain events rather than approximate timestamps.

### Acceptance criteria

- [x] Tasks record an explicit completion timestamp when they transition into `done`
- [x] The system records task lifecycle events such as create, status change, assignee change, update, and delete
- [x] Task mutation flows write domain changes and analytics events consistently
- [x] The schema supports recent activity, throughput, and cycle-time queries without relying on raw log parsing
- [x] Migrations include both up and down paths for the new analytics schema

---

## Phase 11: Project Insights API and UI

**User stories**: project health dashboard, assignee workload visibility, throughput visibility

### What to build

Deliver an in-app insights experience for project owners and collaborators. Expose a project insights API and a frontend dashboard view with summary cards, trend charts, assignee workload, and recent activity.

### Acceptance criteria

- [x] The backend exposes a project insights endpoint with summary, workload, throughput, and activity data
- [x] The frontend provides a project insights view or tab inside the project workspace
- [x] The dashboard shows total tasks, overdue tasks, completion trend, workload by assignee, and average cycle time
- [x] Empty, loading, and error states are explicit and consistent with the rest of the app
- [x] Product insights remain separate from operational telemetry concerns and do not depend on Prometheus as their primary datastore

---

## Recommended Execution Order for Telemetry

- [x] Complete Phase 7 before adding any dashboarding
- [x] Complete Phase 8 before provisioning Grafana panels that depend on domain metrics
- [x] Complete Phase 9 before considering any in-app analytics work
- [x] Complete Phase 10 before building cycle-time or throughput charts in the product UI
- [x] Treat Phase 11 as optional until operational telemetry is stable and useful
