# PRD: TaskFlow Full-Stack System

## Summary

Build TaskFlow as a high-quality modular monolith: one Go API, one React frontend, PostgreSQL running only through Docker, and a design that is small in product scope but strong in correctness, modularity, operability, and testability.

This is not a feature-maximization exercise. The system should feel intentionally designed by a senior engineer: clear domain boundaries, explicit authorization, predictable APIs, migration-first persistence, polished UX states, and a TDD-first implementation path.

## Key Decisions

- Backend is a Go modular monolith with deep domain modules for auth, projects, tasks, users, and platform concerns.
- Frontend is React + TypeScript with React Router, TanStack Query for cached server state and optimistic mutations, `@dnd-kit` for accessible board drag/drop, and Tailwind-based UI primitives.
- PostgreSQL is containerized only. No host-installed database is part of the supported local or review workflow.
- Docker Compose is the primary runtime path and must bring up database, API, frontend, and migration/seed flow with zero manual database setup.
- The original assignment baseline did not require realtime. The post-assignment roadmap now implements realtime incrementally through Redis, a separate collaboration gateway, a worker relay, live board updates, and a durable task-description document model.
- TDD is mandatory for implementation. Delivery will follow vertical red-green-refactor slices, not horizontal layer-by-layer buildout.
- The assignment ships as a modular monolith, but the long-term platform direction is a distributed system with a strong Postgres-backed write core and separately scalable realtime, search, notification, and analytics planes.
- Detailed post-assignment collaboration decisions are recorded in [design-decisions.md](design-decisions.md) and should be treated as the decision log for future sessions.

## Product and Domain Model

- `User`: `id`, `name`, `email`, `password_hash`, `created_at`
- `Workspace`: `id`, `name`, `owner_id`, `is_personal`, `created_at`
- `WorkspaceMember`: `workspace_id`, `user_id`, `role`, `created_at`
- `WorkspaceInvite`: `id`, `workspace_id`, `email`, `role`, `invited_by`, `status`, `created_at`
- `Project`: `id`, `workspace_id`, `name`, `description`, `owner_id`, `created_at`, `event_seq`
- `Task`: `id`, `title`, `description` (latest document projection), `status`, `priority`, `project_id`, `assignee_id`, `created_by`, `rank`, `due_date`, `created_at`, `updated_at`
- `CollabDocument`: `id`, `task_id`, `text_projection`, `snapshot`, `snapshot_version`, `update_seq`, `created_at`, `updated_at`
- `CollabDocumentUpdate`: `id`, `document_id`, `seq`, `kind`, `payload`, `actor_id`, `created_at`
- `ProjectEvent`: `id`, `project_id`, `sequence`, `event_type`, `actor_id`, `payload`, `occurred_at`
- `OutboxEvent`: `id`, `event_id`, `aggregate_type`, `aggregate_id`, `event_type`, `payload`, `created_at`, `published_at`, `attempts`

### Authorization model

- Project owner has full control over project metadata and task metadata in the project.
- Workspace membership widens project visibility; `viewer` members are read-only.
- Workspace `owner`, `admin`, and `member` roles can create tasks in accessible workspace projects. A user with no workspace membership can still use the legacy task-assignee access path where preserved.
- Project owner can edit task metadata. Task descriptions are edited through the description document endpoint, not `PATCH /tasks/:id`.
- Assignees can update the `status` of tasks assigned to them and can write their assigned task's description document.
- Task deletion is allowed for project owner or task creator.
- `401` is reserved for unauthenticated requests. `403` is reserved for authenticated but forbidden actions.

### Assignment baseline model

- Task assignment uses a lightweight authenticated user search API.
- The original assignment baseline had no separate membership or invite system.
- Project participation was derived from ownership and assigned work.
- The current post-assignment system adds explicit workspace membership and workspace-scoped invites while preserving the legacy owner/assignee access paths. The detailed source of truth is [design-decisions.md](design-decisions.md).

## Public APIs and Interfaces

- `POST /auth/register`
- `POST /auth/login`
- `GET /projects?page=&limit=`
- `POST /projects`
- `GET /projects/:id`
- `PATCH /projects/:id`
- `DELETE /projects/:id`
- `GET /projects/:id/events?after=&limit=`
- `GET /projects/:id/tasks?status=&assignee=&page=&limit=`
- `POST /projects/:id/tasks`
- `PATCH /tasks/:id`
- `POST /tasks/:id/move`
- `GET /tasks/:id/description`
- `PUT /tasks/:id/description`
- `DELETE /tasks/:id`
- `GET /projects/:id/stats`
- `GET /projects/:id/insights?window=7d|30d|90d`
- `GET /users?query=`
- `GET /workspaces`
- `POST /workspaces`
- `GET /workspaces/:id/members`
- `POST /workspaces/:id/members`
- `GET /workspaces/:id/invites`
- `POST /workspaces/:id/invites`
- `GET /healthz`
- `GET /readyz`
- `GET /metrics`
- `WS /ws?token=<jwt>` through the frontend same-origin proxy, backed by the collab gateway

### Response rules

- Auth responses return JWT plus user summary.
- Validation failures return `{ "error": "validation failed", "fields": { ... } }`.
- Not found returns `{ "error": "not found" }`.
- List endpoints return collection payloads and pagination metadata when pagination is supplied.
- Stats returns counts by status and by assignee.
- All non-auth endpoints require bearer auth.
- Health and readiness checks should exist for container orchestration and local diagnostics.

## Module Design

- **Auth module**: registration, login, bcrypt hashing, JWT issuance, auth middleware, identity extraction
- **Projects module**: list/detail/create/update/delete, visibility rules, stats aggregation
- **Tasks module**: create/update/delete, task policy enforcement, status transitions, task filters, ranked move/reorder operations
- **Collab documents module**: lazy task-description document creation, append-only update persistence, snapshot/projection storage, and `tasks.description` projection writes
- **Users module**: assignee search
- **Workspaces module**: personal workspace provisioning, workspace list/create, member management, invite creation
- **Events module**: typed project event constructors, per-project sequence allocation, transactional outbox writes
- **Relay worker**: outbox polling with `SKIP LOCKED`, Redis publication, publish retry attempts, relay metrics
- **Collab gateway**: JWT WebSocket auth, project subscription authorization, Redis-driven fanout, bounded send queues
- **Platform module**: config, DB lifecycle, migrations, seeding, logging, HTTP server, graceful shutdown, Redis bus abstraction, operational endpoints

- **Session frontend module**: auth screens, token persistence, current-user state, protected routes
- **Projects workspace module**: projects list, project detail, board layout, filters, stats display
- **Task interaction module**: task modal, document-backed description load/save, optimistic status update, rollback handling, assignee search, ranked drag/drop
- **API client module**: typed requests, auth header injection, error normalization, retry policy
- **UI shell module**: navbar, loading states, error states, empty states, responsive layout, dark mode persistence

## Scalability Direction

### Architectural stance

TaskFlow should evolve into a distributed platform, but not by decomposing core CRUD logic too early. The right path is:

- Keep project/task/workspace writes in a modular monolith for longer than most teams expect.
- Make the system distributed around the write core first: stateless API replicas, Redis, background workers, search indexing, analytics pipelines, and a dedicated realtime delivery tier.
- Extract services only where scaling characteristics, availability needs, or workload shape clearly diverge from the transactional core.

### Target architecture

- **Core write plane**: Go API replicas behind a load balancer, backed by PostgreSQL as the source of truth for projects, tasks, memberships, and transactional workflow state.
- **Read/reactive plane**: durable domain events published from the write path via a transactional outbox, then consumed by downstream systems for realtime fanout, notifications, search, and analytics.
- **Realtime plane**: separate WebSocket gateway tier responsible for subscriptions, fanout, reconnect handling, and workspace-level presence signals.
- **Cache and coordination plane**: Redis cluster for distributed rate limiting, hot read caching, ephemeral coordination, and short-lived fanout state.
- **Search plane**: OpenSearch or Elasticsearch for task/project/user search and advanced filtering beyond transactional SQL queries.
- **Async processing plane**: background worker fleet consuming a durable queue or event bus for notifications, rollups, webhooks, exports, and indexing.
- **Asset plane**: object storage plus CDN for attachments, avatars, and exported artifacts.
- **Observability plane**: Prometheus, Grafana, logs, traces, and service-level dashboards separated from product-facing analytics.

### Recommended extraction order

The first capabilities to separate from the core API should be:

- **Realtime delivery**
- **Notifications**
- **Search indexing and query**
- **Analytics and rollups**
- **Attachments and file processing**

The project/task/workspace transactional core should remain together until real scale or organizational pressure makes further decomposition worth the cost.

### Data and partitioning strategy

- PostgreSQL remains the system of record for the core write path.
- Add read replicas before considering write sharding.
- Use the transactional outbox pattern before introducing heavier CDC-based complexity.
- Make **workspace or organization** the long-term tenancy and partitioning key.
- Keep IDs globally unique so future shard routing remains straightforward.
- Avoid product features that require cross-workspace transactions.
- Prefer a single write region first; add multi-region reads and edge delivery before any active-active write topology.

### Rate limiting strategy

Rate limiting should be distributed and policy-aware:

- **Redis-backed token bucket** for general authenticated API traffic, where short human-driven bursts are normal and acceptable.
- **Redis-backed GCRA** for auth and expensive endpoints, where smoother enforcement and stricter fairness matter more than burst tolerance.
- Add **concurrency limits** for expensive operations such as insights generation, exports, or large search/index workloads, because request-rate limits alone do not protect CPU-heavy endpoints.
- Apply coarse-grained edge or WAF limits in front of the application, then enforce business-aware limits inside the app.

### Scaling principles

- Separate stateful and stateless components early.
- Prefer asynchronous fanout and read model updates over synchronous cross-service coupling.
- Keep the write path simple, transactional, and strongly consistent.
- Treat search, insights, activity feeds, and notifications as derived systems, not part of the canonical write transaction.
- Delay database sharding until there is clear hot-tenant evidence and operational maturity to support it.
- Do not split the system into microservices per entity; split by workload shape and operational boundary instead.

## Collaboration and Distributed V1 Scope

The post-assignment v1 collaboration roadmap extends TaskFlow into a local-first distributed system. Docker Compose remains the first supported environment for every new dependency and service. Production deployment to GCP and Cloudflare should happen only after the local distributed stack is stable.

### V1 collaboration features

- Workspace and membership model with roles: `owner`, `admin`, `member`, and `viewer`
- Workspace-scoped invites for existing users and unregistered email addresses
- Project subscription channels for live board updates
- Task create, update, delete, and move broadcasts after committed REST writes
- Drag/status sync across connected clients using REST commits and WebSocket broadcasts
- LexoRank-style task ordering inside each project/status column
- Collaborative Markdown editing for task descriptions
- Task-scoped flat Markdown comments with realtime create/update/delete broadcasts
- Presence, typing, and cursor state inside active task description editors
- Reconnect/catch-up for missed project events and document updates
- Snapshot fallback when replay is unavailable or compacted
- In-app notifications generated asynchronously from committed events
- Redis-backed rate limiting for REST, WebSocket connection attempts, durable collaboration updates, and noisy ephemeral messages

### Explicitly out of scope for collaboration v1

- Full offline editing
- CRDT editing for every task scalar field
- Collaborative task form editing
- CRDT board ordering
- Text-anchored comment annotations
- Cloudflare Durable Objects as a required dependency
- NATS, Kafka, or JetStream as required initial dependencies

### Collaboration source of truth

- PostgreSQL is canonical for project/task/workspace writes, collaborative document snapshots, and append-only CRDT update logs.
- `tasks.description` remains a denormalized latest Markdown projection, not the canonical collaborative document state.
- Redis stores ephemeral presence, cursor, typing, pub/sub fanout, and rate-limit state.
- Collaboration gateway memory is only a hot cache for active connections and active documents.
- Content updates must be persisted before being acknowledged or broadcast as durable document updates.

### Collaboration data model

Already-added durable models:

- `workspaces`
- `workspace_members`
- `workspace_invites`
- `project_events`
- `outbox_events`
- `collab_documents`
- `collab_document_updates`

Future migrations should add these durable models:

- `task_comments`
- `notifications`

Existing `task_events` should remain product analytics/activity data. It should not become the replay stream for realtime clients.

### Realtime protocol and consistency

- V1 realtime transport is WebSocket only.
- WebSocket uses a versioned generic JSON envelope.
- Task metadata mutations remain REST-only in v1; WebSocket broadcasts committed results.
- Collaborative document updates, cursor changes, typing state, presence, subscriptions, and acknowledgements use WebSocket.
- Project events are ordered per project with monotonically increasing sequence numbers.
- Delivery is at-least-once; clients must deduplicate by event ID and apply events by sequence.
- Reconnect sends last-seen project/document sequence and receives replay or snapshot fallback.
- Durable messages use per-message acknowledgements.
- Presence, cursor, and typing messages are ephemeral and do not require acknowledgement.

### Realtime authorization

- WebSocket connection requires a valid JWT.
- Every project and document subscription is authorized server-side.
- Permission-changing events must revoke or downgrade existing subscriptions.
- Token expiry closes the connection in v1; clients reconnect after refreshing auth through the normal auth path.
- Document permissions inherit from workspace/project/task permissions. V1 does not add separate document ACLs.

### Local distributed deployment

The local Docker Compose stack should grow to include:

- `redis` for presence, pub/sub, rate limiting, and ephemeral coordination
- `api` for REST writes, workspace/membership policy, project events, and outbox inserts
- `worker` for outbox relay now, then notifications, projections, and other async processors
- `collab` for WebSocket sessions, current project-event subscriptions, and future CRDT sync, presence, cursor, typing, and reconnect/catch-up
- `frontend` for the collaborative editor, live board updates, notifications, and reconnect handling
- `prometheus` and `grafana` for API, worker, collab, Redis, and outbox observability

Optional local services for later phases include OpenSearch, MinIO, MailHog, and NATS JetStream.

### Production deployment direction

- GCP is the primary origin platform for production.
- Cloud Run should host the Go API, Go collaboration gateway, and worker services.
- Cloud SQL should host PostgreSQL.
- Memorystore should host Redis.
- Pub/Sub can be used after the Postgres outbox relay abstraction is stable.
- Cloud Storage should back attachments later.
- Cloudflare should provide DNS, TLS, CDN, WAF, bot protection, edge-level rate limiting, and reverse proxying to GCP.
- Cloudflare Durable Objects can be evaluated later for edge-hosted collaboration rooms, but they are not required for v1.

## TDD Delivery Strategy

### Slice 1: Auth tracer bullet

- Register, login, bcrypt, JWT, middleware, protected route redirect, persisted session

### Slice 2: Project access tracer bullet

- Project create/list/detail with visibility rules for owner and assigned collaborators

### Slice 3: Task lifecycle tracer bullet

- Task create, edit, status transition, delete, assignee lookup, filter behavior

### Slice 4: UX correctness tracer bullet

- Visible loading/error/empty states, optimistic status mutation, rollback on failure, mobile/desktop behavior

### Slice 5: Hardening tracer bullet

- Pagination, stats endpoint, health/readiness, seed flow, structured logging, graceful shutdown

### Slice 6: Optional polish

- Drag-and-drop status/reorder movement using the dedicated `POST /tasks/:id/move` contract
- Dark mode persistence if not already completed in slice 4 or 5

## Test Plan

- Backend tests should be integration-heavy and exercise public HTTP behavior against a real Dockerized PostgreSQL instance.
- Frontend tests should verify user-visible behavior through routes, forms, queries, and mutations rather than component internals.
- Highest-priority behaviors are auth success/failure, authorization boundaries, task lifecycle rules, optimistic status change rollback, filter correctness, and visible failure states.
- Good tests must survive internal refactors to handlers, hooks, repositories, and component structure.
- Required acceptance scenarios:
- User can register and log in, then access protected routes.
- Unauthenticated requests are rejected with `401`.
- Authenticated but forbidden project/task actions return `403`.
- Owner can create/update/delete project and edit task metadata.
- Writable workspace member can create a task in a project they can access; workspace viewer remains read-only.
- Assignee can update the status and description document of their assigned task.
- Owner or task creator can delete a task.
- Task filters by status and assignee behave correctly.
- Optimistic status update reverts on server failure.
- Seeded credentials allow immediate evaluation after `docker compose up`.

## Assumptions and Defaults

- Monorepo layout is `/backend` and `/frontend` with root `docker-compose.yml`.
- PostgreSQL runs only in Docker for local development, review, and integration-test workflows.
- Migrations are explicit up/down files and run automatically on container start if feasible.
- Seed data includes one known user, one project, and three tasks with different statuses.
- Required assignment scope ships before optional polish.
- The PRD source of truth should be saved as `docs/taskflow-prd.md`.
- The derived implementation checklist plan should be generated as `plans/taskflow-implementation.md`.
