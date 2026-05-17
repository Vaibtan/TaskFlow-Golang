# Plan: TaskFlow Implementation

> Source PRD: [docs/taskflow-prd.md](../docs/taskflow-prd.md)
> Collaboration decision log: [docs/design-decisions.md](../docs/design-decisions.md)

## Architectural decisions

- **Backend posture**: Go modular monolith with domain modules for auth, projects, tasks, users, and platform concerns
- **Frontend posture**: React + TypeScript with React Router, cached server state, optimistic task updates, and responsive board-first UX
- **Persistence**: PostgreSQL via Docker only, explicit up/down migrations, automatic migration on startup
- **Auth**: JWT bearer auth with bcrypt password hashing and route protection on both API and UI
- **Policy**: owner controls project metadata and task metadata, writable workspace members can create tasks, workspace viewers are read-only, assignees can change assigned task status and write assigned task descriptions through the document path, owner or creator can delete tasks
- **Testing**: vertical TDD slices with behavior-focused integration tests on backend and user-visible behavior tests on frontend
- **Observability split**: operational telemetry lives outside the product UI via Prometheus and Grafana; product-facing insights live inside the app
- **Metrics discipline**: Prometheus metrics use only low-cardinality labels such as route templates, status classes, actions, and bounded enums
- **Analytics correctness**: in-app project insights should be backed by explicit task lifecycle data such as completion timestamps and task events, not inferred loosely from `updated_at`
- **Distributed v1 posture**: keep project/task/workspace writes in the Go API, then add Redis, worker, and collab services around the write core
- **Realtime transport**: WebSocket only for collaboration v1
- **Realtime writes**: task metadata writes stay REST-only; WebSocket broadcasts committed domain events and carries collaborative document traffic
- **Event backbone**: Postgres transactional outbox plus Redis pub/sub first; NATS/Kafka can be introduced later after event contracts stabilize
- **Collaboration state**: Postgres snapshots and CRDT update logs are canonical; Redis is ephemeral; gateway memory is only a local hot cache
- **Tenant boundary**: workspace is the long-term membership, subscription, rate-limit, analytics, and shard key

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

Add low-risk polish after all required and hardening phases are stable: persisted dark mode and the first drag-and-drop status-changing interaction. Phase 16 later replaces the old patch-based drag path with server-owned ranked movement via `POST /tasks/:id/move`.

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

---

## Phase 12: Workspace and Membership Foundation

**User stories**: workspace ownership, member management, invite acceptance, role-aware project access

### What to build

Introduce workspaces as the root tenant and permission boundary. Existing projects should be attached to workspaces without breaking the current project workflow. Workspace owners/admins can add existing users or create pending email invites.

### Acceptance criteria

- [x] Existing users and seed data are migrated into default workspaces
- [x] Projects belong to a workspace
- [x] Workspace members support `owner`, `admin`, `member`, and `viewer`
- [x] Workspace owner/admin can add an existing user by email
- [x] Workspace owner/admin can create a pending invite for an unregistered email
- [x] Project/task authorization is workspace-aware and preserves existing valid flows
- [x] Docker startup and migrations remain automatic

---

## Phase 13: Project Events and Transactional Outbox

**User stories**: reliable board replay, durable activity source, async event delivery

### What to build

Create a durable ordered event stream for projects and a transactional outbox for publishing committed changes. Task, project, membership, and later comment mutations should write domain state and events in the same transaction.

### Acceptance criteria

- [x] `project_events` or `workspace_events` records committed domain events with per-project sequence numbers
- [x] `outbox_events` records relayable events in the same transaction as domain writes
- [x] Task create/update/delete emits durable project events
- [x] Project/member changes emit durable project or workspace events
- [x] Clients can request events after a last-seen sequence
- [x] Existing `task_events` remains analytics/activity data, not the realtime replay stream

---

## Phase 14: Redis and Realtime Gateway Skeleton

**User stories**: authenticated realtime connection, project subscription, cross-gateway fanout

### What to build

Add Redis to local Compose and introduce a separate Go collaboration gateway. The gateway authenticates WebSocket connections, authorizes subscriptions, tracks local connections, and relays project events through Redis pub/sub.

### Acceptance criteria

- [x] Docker Compose starts Redis, API, collab gateway, worker, frontend, Prometheus, and Grafana
- [x] Collab gateway exposes health and metrics endpoints
- [x] WebSocket connect requires a valid JWT
- [x] Client can subscribe and unsubscribe to an authorized project
- [x] Unauthorized subscriptions return protocol errors
- [x] Redis pub/sub delivers events across gateway instances locally
- [x] Gateway uses bounded per-connection send queues

---

## Phase 15: Live Board Updates and Reconnect

**User stories**: see other users' committed task changes, reconnect after network interruption

### What to build

Wire committed project events into the frontend board. Connected clients apply task create/update/delete/move events idempotently and recover missed events with replay or snapshot fallback.

### Acceptance criteria

- [x] Task create events appear on other connected clients without refresh
- [x] Task update/status move events appear on other connected clients without refresh
- [x] Task delete events remove cards on other connected clients
- [x] Client tracks last-seen project sequence
- [x] Reconnect replays missed project events when available
- [x] Snapshot fallback refreshes the board when replay is unavailable
- [x] Duplicate events are ignored by event ID or sequence

---

## Phase 16: Transactional Task Ordering

**User stories**: deterministic task order, collaborative drag/status sync

### What to build

Add server-owned LexoRank-style task ordering inside each project/status column. Drag/drop sends movement intent through REST, the API computes the canonical rank transactionally, and realtime broadcasts the committed move.

### Acceptance criteria

- [x] Tasks have a stable rank inside each project/status column
- [x] Board queries order by status and rank
- [x] Drag/drop sends target status and neighboring task context
- [x] Server computes rank; clients do not write canonical ranks directly
- [x] Concurrent inserts into the same gap result in deterministic distinct ranks
- [x] Realtime broadcasts `task.moved` after commit
- [x] Column rebalance is supported when ranks become too dense

---

## Phase 17: Collaborative Task Description Documents

**User stories**: durable Markdown document foundation, document recovery, description projection

### What to build

Introduce the collaborative document model for task descriptions. Documents are lazily created from existing task descriptions, REST text updates are appended to a durable log, count-based snapshots compact replay cost, and `tasks.description` becomes a projection. Phase 18 adds the multi-client editor, Yjs-style WebSocket updates, presence, and durable ACK flow.

### Acceptance criteria

- [x] Opening the task description surface creates or loads the task description document
- [x] Existing scalar descriptions initialize the first document snapshot
- [x] Every content update is appended to `collab_document_updates`
- [x] `collab_documents` stores latest typed snapshot metadata and text projection
- [x] `tasks.description` is updated from the document projection
- [x] REST description writes go through the collaborative document path
- [x] Snapshot and compaction policy retains a safe update tail

---

## Phase 18: Collaborative Editor UI and Presence

**User stories**: edit Markdown together, see typing/cursors, recover after reconnect

### What to build

Add the frontend collaborative Markdown editor and WebSocket protocol handling for document sync, per-message ACKs, cursor updates, typing state, presence, and reconnect/catch-up.

### Acceptance criteria

- [x] Editor connects to the collab gateway using the versioned WebSocket envelope
- [x] Document updates are acknowledged with durable sequence numbers
- [x] Multiple clients can edit the same task description concurrently
- [x] WebSocket writes persist a full Yjs snapshot so new/reconnecting clients have a causal baseline
- [x] Cursor and typing state is visible while users are active
- [x] Presence expires automatically when clients disconnect unexpectedly
- [x] Token expiry closes the socket and reconnect uses the normal auth flow
- [x] Replay or snapshot fallback restores editor state after reconnect

---

## Phase 19: Task Comments and Activity Feed

**User stories**: discuss task work, see recent project activity, receive realtime comment updates

### What to build

Add flat task-scoped Markdown comments through REST and broadcast comment create/update/delete events through the project event stream. Build activity feed reads from durable project events.

### Acceptance criteria

- [ ] Users with write access can create task comments
- [ ] Comment author, admin, or owner can edit/delete comments
- [ ] Viewers can read comments but cannot write them
- [ ] Comment changes emit project events and outbox events
- [ ] Connected project clients receive realtime comment updates
- [ ] Project activity feed reads from durable project events

---

## Phase 20: Notifications Worker

**User stories**: receive in-app notifications for assignments, comments, and invite events

### What to build

Create an async notification path from outbox events. The worker applies notification rules, writes notifications, and broadcasts online notifications through the realtime gateway.

### Acceptance criteria

- [ ] Notification worker consumes committed outbox events
- [ ] Assignee receives notification when assigned a task
- [ ] Task creator/assignee receives notification when someone comments
- [ ] Invite acceptance or access changes can notify workspace admins
- [ ] Notifications are stored durably and can be listed by the current user
- [ ] Online users receive `notification.created` over WebSocket

---

## Phase 21: Redis-Backed Rate Limiting

**User stories**: fair API usage, protected auth endpoints, protected collaboration gateway

### What to build

Add distributed rate limits using Redis. General REST traffic uses token bucket. Auth and expensive endpoints use GCRA. WebSocket connection attempts, subscriptions, durable document updates, and ephemeral traffic have separate policies.

### Acceptance criteria

- [ ] General authenticated REST API uses Redis-backed token bucket
- [ ] Auth and expensive endpoints use Redis-backed GCRA
- [ ] WebSocket connection attempts are limited by IP and user
- [ ] Active connections and subscriptions have per-user limits
- [ ] Durable document updates have per-user/document limits
- [ ] Ephemeral cursor/typing traffic is throttled or coalesced
- [ ] Rate-limit rejections emit metrics and structured errors

---

## Phase 22: Distributed Observability Hardening

**User stories**: observe API, collab, worker, Redis, outbox, realtime health

### What to build

Extend telemetry and dashboards for the distributed local stack. Add service-level metrics for collab gateway, worker, Redis usage, outbox lag, replay behavior, backpressure, and collaboration traffic.

### Acceptance criteria

- [ ] API, collab gateway, and worker expose Prometheus metrics
- [ ] Outbox lag and retry counts are visible
- [ ] WebSocket connection count, subscription count, and reconnect rate are visible
- [ ] Slow-client disconnects and dropped/coalesced ephemeral messages are visible
- [ ] Document update latency and snapshot/compaction activity are visible
- [ ] Redis-dependent features expose failure/degradation metrics
- [ ] Grafana dashboard includes distributed collaboration panels
