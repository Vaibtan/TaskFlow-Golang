# TaskFlow

TaskFlow is a full-stack task management system built for the take-home assignment in [TASK.md](TASK.md). It includes JWT authentication, workspace/project/task management, relational authorization rules, PostgreSQL migrations, Docker-first local setup, Prometheus and Grafana telemetry, realtime board updates, document-backed task descriptions, and a responsive React workspace with in-app project insights.

## 1. Overview

- **Backend**: Go modular monolith, `chi`, `pgx`, `golang-migrate`, `slog`, Prometheus instrumentation
- **Frontend**: React + TypeScript, React Router, TanStack Query, Zod, and a custom component system built with Tailwind-based UI primitives
- **Database**: PostgreSQL, run through Docker only
- **Monitoring**: Prometheus + Grafana for operational telemetry, plus an in-app project insights dashboard
- **Realtime**: Redis pub/sub, a separate Go collaboration WebSocket gateway, and a Go outbox-relay worker around the transactional write core
- **Runtime**: Docker Compose brings up PostgreSQL, Redis, API, collaboration gateway, worker, frontend, Prometheus, and Grafana

## Implemented Components

### Backend

- **Auth module**: registration, login, bcrypt hashing, JWT issuance, bearer auth middleware
- **Projects module**: create, list, detail, update, delete, stats, and insights APIs
- **Tasks module**: create, update, delete, filters, assignee validation, authorization, task event recording, and server-owned ranked board movement
- **Collab documents module**: lazy task-description document creation, append-only document update log, typed snapshot/projection storage, and `tasks.description` projection updates
- **Users module**: authenticated assignee search by name or email
- **Workspaces module**: personal workspaces, workspace membership, role-gated member management, and pending invites
- **Events module**: durable per-project event stream and transactional outbox written in the same transaction as domain changes
- **Collaboration gateway** (`cmd/collab`): JWT-authenticated WebSocket service with a versioned envelope protocol, per-project subscription authorization, Redis-driven fanout, and bounded per-connection send queues
- **Outbox relay worker** (`cmd/worker`): single publisher that drains the outbox and republishes committed events onto Redis pub/sub so every gateway instance can fan them out
- **Platform module**: config loading, DB connection, migrations, seed flow, structured logging, graceful shutdown, health and readiness checks, Prometheus metrics, Redis bus abstraction

### Frontend

- **Session flow**: register, login, persisted auth, protected routes
- **Projects workspace**: projects list, project detail shell, board-first task view
- **Task interactions**: create/edit modal, document-backed description load/save, assignee search, optimistic status updates, and ranked drag-and-drop status/reorder movement
- **Insights view**: project summary cards, status and priority distributions, throughput trend, assignee workload, recent activity
- **UI foundation**: responsive layout, explicit loading/error/empty states, dark mode persistence

### Data and Analytics

- **Schema migrations**: versioned up/down SQL migrations managed at API startup
- **Seed data**: idempotent demo user, demo project, demo tasks, and seed task events
- **Lifecycle analytics**: `completed_at` tracking plus `task_events` for create, update, status change, assignee change, and delete
- **Collaboration document storage**: `collab_documents` plus append-only `collab_document_updates`; `tasks.description` is the latest Markdown projection for list/detail reads

### Operations

- **Prometheus metrics**: HTTP traffic, latency, in-flight requests, auth/project/task counters, DB pool metrics, Go runtime metrics
- **Grafana dashboard**: preprovisioned operational dashboard for local review and debugging
- **Realtime metrics**: collaboration gateway and worker each expose `/healthz`, `/readyz`, and a Prometheus `/metrics` endpoint (relay publish/drain counters, Go runtime metrics)
- **Docker stack**: PostgreSQL, Redis, API, collaboration gateway, worker, frontend, Prometheus, and Grafana

## Current System Design Diagram

This diagram shows the system that is implemented today. The post-assignment distributed collaboration architecture is documented later in this README and in the saved planning docs.

```mermaid
flowchart LR
    U[User Browser]
    FE[React Frontend<br/>Nginx-served SPA]
    API[Go API<br/>chi modular monolith]
    DB[(PostgreSQL)]
    REDIS[(Redis)]
    COLLAB[Go Collab Gateway<br/>WebSocket]
    WORKER[Go Worker<br/>Outbox Relay]
    PROM[Prometheus]
    GRAF[Grafana]

    subgraph Backend Modules
        AUTH[Auth]
        PROJ[Projects]
        TASK[Tasks]
        COLLABDOC[Collab Documents]
        USERS[Users]
        EVENTS[Events<br/>project_events, outbox]
        WORKSPACES[Workspaces]
        PLATFORM[Platform<br/>config, migrations, logging, metrics]
    end

    subgraph Product Analytics
        TASKS_TABLE[(tasks)]
        EVENTS_TABLE[(task_events)]
        PROJECT_EVENTS[(project_events)]
        OUTBOX[(outbox_events)]
        COLLAB_DOCS[(collab_documents)]
        COLLAB_UPDATES[(collab_document_updates)]
    end

    U -->|HTTP| FE
    FE -->|/api| API
    API --> AUTH
    API --> PROJ
    API --> TASK
    API --> COLLABDOC
    API --> USERS
    API --> WORKSPACES
    API --> EVENTS
    API --> PLATFORM
    AUTH --> DB
    PROJ --> DB
    TASK --> DB
    COLLABDOC --> DB
    USERS --> DB
    WORKSPACES --> DB
    EVENTS --> DB
    DB --> TASKS_TABLE
    DB --> EVENTS_TABLE
    DB --> PROJECT_EVENTS
    DB --> OUTBOX
    DB --> COLLAB_DOCS
    DB --> COLLAB_UPDATES
    WORKER -->|poll outbox| DB
    WORKER -->|publish committed events| REDIS
    FE -->|/ws| COLLAB
    COLLAB -->|subscribe fanout| REDIS
    API -->|/metrics| PROM
    COLLAB -->|/metrics| PROM
    WORKER -->|/metrics| PROM
    PROM --> GRAF
    FE -->|Insights API| API
```

## 2. Current Architecture Decisions

- I kept the backend as a modular monolith instead of over-engineering it into multiple services. That keeps the system easier to reason about while still allowing clear domain boundaries across auth, projects, tasks, users, and platform concerns.
- PostgreSQL is managed only through Docker so the project stays reproducible and reviewers do not need a host database install.
- Migrations run automatically on API startup, and seeding is idempotent. That keeps `docker compose up` as the primary happy path.
- Operational telemetry is intentionally separate from product analytics. Prometheus and Grafana track service health and API behavior, while the app's project insights tab is backed by explicit task lifecycle data in PostgreSQL.
- Authorization is explicit and deliberate.
- Project owner controls project metadata and task metadata.
- Writable workspace members can create tasks in accessible projects; workspace viewers are read-only; legacy assignee visibility is preserved for non-members.
- Assignees can update assigned task status and write assigned task descriptions through the document endpoint.
- Owner or task creator can delete tasks.
- The frontend is board-first because task status is the most important state transition in this product. Filters, optimistic status updates, and visible loading/error/empty states are treated as core UX, not polish.
- The backend records task lifecycle events and completion timestamps so throughput, recent activity, workload, and cycle-time reporting are based on durable domain data rather than guessed from `updated_at`.
- Realtime board updates are implemented through a separate WebSocket collaboration gateway, Redis pub/sub, and an outbox relay worker. The durable task-description document model and the live collaborative Markdown editor (Yjs + CodeMirror 6) with per-message ACKs, presence/cursors, reconnect, and snapshot fallback are implemented. Task comments and an activity feed are the next major feature.

## 3. Planned Distributed Direction

TaskFlow is now moving beyond the assignment baseline toward a scalable collaborative task platform. Workspaces, durable project events, transactional outbox, Redis fanout, the collaboration gateway, the worker relay, live board updates, and server-owned board ranking are implemented locally. The remaining distributed items should continue to be implemented Docker-first before any production deployment.

- Use WebSocket-only realtime for v1 collaboration. WebSocket handles project subscriptions and live board event fanout, and (Phase 18, implemented) per-task collaborative document sync: presence, cursor/typing state, incremental Yjs updates, per-message acknowledgements, reconnect/catch-up with snapshot fallback, backpressure, and protocol errors. Live document fanout is incremental-only; the canonical Yjs snapshot is delivered on (re)subscribe.
- Keep task metadata writes REST-only in v1. The API commits task changes transactionally, and the realtime gateway broadcasts the committed results through the outbox/Redis path.
- Continue using server-owned rank values for board ordering; board ordering is not CRDT state.
- The durable task-description document model is in place: PostgreSQL stores typed document snapshots (`text` for REST writes, `yjs` for collaborative editor writes) plus append-only update logs, and `tasks.description` remains a denormalized latest-text projection.
- Route all task description writes through the document path. REST `PATCH /tasks/:id` rejects `description` and does not rewrite the description projection during unrelated metadata/status edits.
- Add flat task comments with realtime broadcasts, an async notification worker, search/indexing pipeline, attachment service, workspace analytics rollups, and shard-ready tenancy boundaries.
- Add Redis-backed rate limiting: token bucket for general authenticated API traffic, GCRA for auth and expensive endpoints, and separate policies for WebSocket connections, subscriptions, durable document updates, and ephemeral messages.
- Use GCP as the production origin platform after the local distributed stack is stable: Cloud Run for API/collab/worker, Cloud SQL for PostgreSQL, Memorystore for Redis, and Cloudflare for DNS, TLS, CDN, WAF, bot protection, and edge-level rate limiting.
- Keep NATS JetStream, Kafka, Cloud Pub/Sub, OpenSearch, MinIO, and Cloudflare Durable Objects as later options after local event contracts and collaboration behavior are proven.

### Planned Distributed Architecture

```mermaid
flowchart LR
    U[User Browser]
    FE[React Frontend]
    API[Go API<br/>REST write core]
    COLLAB[Go Collab Gateway<br/>WebSocket]
    WORKER[Go Worker]
    DB[(PostgreSQL<br/>domain data, outbox, CRDT logs)]
    REDIS[(Redis<br/>presence, pub/sub, rate limits)]
    SEARCH[(Search Index<br/>future)]
    OBJ[(Attachment Storage<br/>future)]
    PROM[Prometheus]
    GRAF[Grafana]
    CF[Cloudflare Edge<br/>future production]

    U --> CF
    CF --> FE
    FE -->|REST /api| API
    FE -->|WebSocket| COLLAB
    API --> DB
    API --> REDIS
    API --> OBJ
    API -->|outbox rows| DB
    WORKER -->|poll/relay outbox| DB
    WORKER --> REDIS
    WORKER --> SEARCH
    WORKER --> OBJ
    COLLAB --> DB
    COLLAB --> REDIS
    API --> PROM
    COLLAB --> PROM
    WORKER --> PROM
    PROM --> GRAF
```

## 4. Running Locally

- Docker Desktop or Docker Engine with Docker Compose
- Optional for backend-only local development: Go `1.24.13`
- Optional for frontend tooling and tests: Node.js `22.x` and npm

PostgreSQL is supported through Docker only. There is no host-installed database workflow for this repo.

### Environment Setup

Clone the repo:

```bash
git clone https://github.com/Vaibtan/TaskFlow-Golang.git
cd TaskFlow-Golang
```

Create the local environment file:

PowerShell:

```powershell
Copy-Item .env.example .env
```

Bash:

```bash
cp .env.example .env
```

Review `.env` and set a real `JWT_SECRET` before running the app.

### Required Environment Variables

The `.env.example` file is the source of truth. The important variables are:

| Variable | Purpose |
|---|---|
| `POSTGRES_DB` | PostgreSQL database name |
| `POSTGRES_USER` | PostgreSQL user |
| `POSTGRES_PASSWORD` | PostgreSQL password |
| `POSTGRES_PORT` | Host port mapped to PostgreSQL |
| `REDIS_PORT` | Host port mapped to Redis |
| `JWT_SECRET` | Required secret for signing JWT tokens |
| `SEED_USER_NAME` | Demo user display name |
| `SEED_USER_EMAIL` | Demo user login email |
| `SEED_USER_PASSWORD` | Demo user login password |

### Supported Local Run Modes

### Option A: Full stack with Docker Compose

This is the primary and fully supported local workflow.

```bash
docker compose up --build -d
```

Startup sequence:

1. PostgreSQL and Redis start and expose health checks.
2. The Go API waits for PostgreSQL, runs migrations, restores seed data, and exposes health and metrics endpoints.
3. The collaboration gateway and outbox-relay worker wait for the API (schema ready) and Redis, then start.
4. The frontend starts behind Nginx and proxies `/api` requests to the API.
5. Prometheus scrapes API, collaboration gateway, and worker `/metrics` endpoints.
6. Grafana provisions its Prometheus datasource and dashboard.

Applications and dashboards:

- Frontend: `http://localhost:3000`
- API: `http://localhost:8080`
- Health check: `http://localhost:8080/healthz`
- Readiness check: `http://localhost:8080/readyz`
- Metrics endpoint: `http://localhost:8080/metrics`
- Collaboration gateway: `ws://localhost:8090/ws` (auth via `Authorization: Bearer <jwt>` header or `?token=<jwt>`); health/metrics on `http://localhost:8090/healthz` and `/metrics`
- Worker (outbox relay): health/metrics on `http://localhost:8091/healthz` and `/metrics`
- Prometheus: `http://localhost:9090`
- Grafana: `http://localhost:3001` (`admin` / `admin`)

Useful commands:

```bash
docker compose logs -f
docker compose down
docker compose down -v
```

`docker compose down -v` removes the PostgreSQL volume and recreates the database from scratch on the next startup.

### Option B: Run PostgreSQL in Docker and the Go API locally

Use this if you want to develop or debug the backend with your local Go toolchain.

Start only PostgreSQL:

```bash
docker compose up -d db
```

Then run the API from the `backend` directory with the same settings used by Docker Compose.

PowerShell:

```powershell
cd backend
$env:APP_ENV = "development"
$env:PORT = "8080"
$env:DATABASE_URL = "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable"
$env:JWT_SECRET = "replace-me-with-a-long-random-secret"
$env:SEED_USER_NAME = "TaskFlow Demo"
$env:SEED_USER_EMAIL = "test@example.com"
$env:SEED_USER_PASSWORD = "password123"
go run ./cmd/api
```

Bash:

```bash
cd backend
APP_ENV=development \
PORT=8080 \
DATABASE_URL=postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable \
JWT_SECRET=replace-me-with-a-long-random-secret \
SEED_USER_NAME="TaskFlow Demo" \
SEED_USER_EMAIL=test@example.com \
SEED_USER_PASSWORD=password123 \
go run ./cmd/api
```

Notes:

- This mode supports backend development and API testing locally.
- The frontend is not currently wired for standalone `npm run dev`. The production frontend talks to the backend through the Nginx `/api` proxy inside Docker.
- If you want to use the frontend UI, use the full Docker Compose workflow above.

### End-to-End Verification

After `docker compose up --build -d`, verify the full system:

```bash
docker compose ps
```

Check the API:

```bash
curl http://localhost:8080/healthz
curl http://localhost:8080/readyz
curl http://localhost:8080/metrics
```

Check the operational stack:

- Open `http://localhost:9090` and confirm the `up` targets for `taskflow-api`, `taskflow-collab`, and `taskflow-worker`
- Open `http://localhost:3001` and confirm the TaskFlow dashboard loads

Check the product:

- Open `http://localhost:3000`
- Log in with the seeded user credentials below
- Open a project board
- Create or move a task
- Switch to the `Insights` view and confirm throughput, workload, and activity are visible

## 5. Running Migrations

Migrations run automatically when the API starts.

The seed flow is idempotent and restores the demo user/project/task data on startup.

If you want to recreate the database state from scratch:

```bash
docker compose down -v
docker compose up --build -d
```

## 6. Test Credentials

```text
Email:    test@example.com
Password: password123
```

These credentials are seeded automatically on startup.

## 7. API Reference

### Auth

- `POST /auth/register`
- `POST /auth/login`

Example register request:

```json
{
  "name": "Jane Doe",
  "email": "jane@example.com",
  "password": "password123"
}
```

Example auth response:

```json
{
  "token": "<jwt>",
  "user": {
    "id": "uuid",
    "name": "Jane Doe",
    "email": "jane@example.com",
    "created_at": "2026-04-11T00:00:00Z"
  }
}
```

Example login request:

```json
{
  "email": "jane@example.com",
  "password": "password123"
}
```

### Projects

- `GET /projects?page=&limit=`
- `POST /projects`
- `GET /projects/:id`
- `PATCH /projects/:id`
- `DELETE /projects/:id`
- `GET /projects/:id/stats`
- `GET /projects/:id/insights?window=7d|30d|90d`

Example create project request:

```json
{
  "name": "Launch planning",
  "description": "Coordinate release tasks"
}
```

Example project response:

```json
{
  "id": "uuid",
  "name": "Launch planning",
  "description": "Coordinate release tasks",
  "owner_id": "uuid",
  "created_at": "2026-04-11T00:00:00Z"
}
```

Example project detail response:

```json
{
  "id": "uuid",
  "name": "Launch planning",
  "description": "Coordinate release tasks",
  "owner_id": "uuid",
  "created_at": "2026-04-11T00:00:00Z",
  "tasks": [
    {
      "id": "uuid",
      "title": "Create deployment checklist",
      "status": "todo",
      "priority": "high",
      "project_id": "uuid",
      "assignee_id": "uuid",
      "created_by": "uuid",
      "due_date": "2026-04-20",
      "created_at": "2026-04-11T00:00:00Z",
      "updated_at": "2026-04-11T00:00:00Z"
    }
  ]
}
```

Example update project request:

```json
{
  "name": "Launch planning v2",
  "description": "Refined scope and execution notes"
}
```

Example update project response:

```json
{
  "id": "uuid",
  "name": "Launch planning v2",
  "description": "Refined scope and execution notes",
  "owner_id": "uuid",
  "created_at": "2026-04-11T00:00:00Z"
}
```

Example delete project response:

```text
204 No Content
```

Example stats response:

```json
{
  "by_status": {
    "todo": 1,
    "in_progress": 1,
    "done": 1
  },
  "by_assignee": [
    {
      "assignee_id": "uuid",
      "name": "TaskFlow Demo",
      "count": 3
    }
  ]
}
```

Example insights response:

```json
{
  "summary": {
    "total_tasks": 6,
    "overdue_tasks": 1,
    "completed_in_window": 2,
    "average_cycle_time_days": 3.5
  },
  "by_status": {
    "todo": 2,
    "in_progress": 2,
    "done": 2
  },
  "by_priority": {
    "low": 1,
    "medium": 3,
    "high": 2
  },
  "workload_by_assignee": [
    {
      "assignee_id": "uuid",
      "name": "TaskFlow Demo",
      "total": 4,
      "overdue": 1
    }
  ],
  "throughput": [
    {
      "date": "2026-04-11",
      "completed": 1
    },
    {
      "date": "2026-04-12",
      "completed": 1
    }
  ],
  "recent_activity": [
    {
      "event_type": "task_status_changed",
      "task_id": "uuid",
      "task_title": "Validate API contract",
      "actor_name": "TaskFlow Demo",
      "occurred_at": "2026-04-12T10:30:00Z",
      "from_status": "in_progress",
      "to_status": "done"
    }
  ]
}
```

Example list tasks request:

```text
GET /projects/uuid/tasks?status=in_progress&assignee=uuid&page=1&limit=12
```

### Tasks

- `GET /projects/:id/tasks?status=&assignee=&page=&limit=`
- `POST /projects/:id/tasks`
- `PATCH /tasks/:id`
- `POST /tasks/:id/move`
- `GET /tasks/:id/description`
- `PUT /tasks/:id/description`
- `DELETE /tasks/:id`

Example create task request:

```json
{
  "title": "Validate API contract",
  "description": "Review all task endpoints from the UI",
  "status": "in_progress",
  "priority": "medium",
  "assignee_id": "uuid",
  "due_date": "2026-04-22"
}
```

Example task response:

```json
{
  "id": "uuid",
  "title": "Validate API contract",
  "description": "Review all task endpoints from the UI",
  "status": "in_progress",
  "priority": "medium",
  "project_id": "uuid",
  "assignee_id": "uuid",
  "created_by": "uuid",
  "rank": "000001",
  "due_date": "2026-04-22",
  "created_at": "2026-04-11T00:00:00Z",
  "updated_at": "2026-04-11T00:00:00Z"
}
```

Example filtered task list response:

```json
{
  "tasks": [
    {
      "id": "uuid",
      "title": "Validate API contract",
      "description": "Review all task endpoints from the UI",
      "status": "in_progress",
      "priority": "medium",
      "project_id": "uuid",
      "assignee_id": "uuid",
      "created_by": "uuid",
      "rank": "000001",
      "due_date": "2026-04-22",
      "created_at": "2026-04-11T00:00:00Z",
      "updated_at": "2026-04-11T00:00:00Z"
    }
  ],
  "meta": {
    "page": 1,
    "limit": 12,
    "total": 1
  }
}
```

Example move task request:

```json
{
  "status": "done",
  "previous_task_id": "uuid-or-null",
  "next_task_id": null
}
```

`POST /tasks/:id/move` is the ranked board movement endpoint. The server computes `rank`; clients never send one. `PATCH /tasks/:id` still supports metadata edits and status-dropdown updates; status-changing PATCHes append the task to the target column with a server-computed rank. `PATCH /tasks/:id` rejects `description`; description writes use the document endpoint below.

Example description document response:

```json
{
  "text": "Review all task endpoints from the UI",
  "version": 1,
  "updated_at": "2026-04-12T00:00:00Z"
}
```

Example description document update:

```json
{
  "text": "Review all task endpoints from the UI and update checklist notes"
}
```

`GET /tasks/:id/description` lazily creates the document from the scalar task description if needed. `PUT /tasks/:id/description` appends a text document update, advances the document version, updates the text projection, and bumps the task's `updated_at`. Collaborative WebSocket writes persist an incremental Yjs update plus a full typed Yjs snapshot so reconnecting clients have a causally valid baseline.

Example update task request:

```json
{
  "title": "Validate API contract thoroughly",
  "status": "done",
  "priority": "high",
  "assignee_id": "uuid",
  "due_date": "2026-04-24"
}
```

Example update task response:

```json
{
  "id": "uuid",
  "title": "Validate API contract thoroughly",
  "description": "Review all task endpoints from the UI",
  "status": "done",
  "priority": "high",
  "project_id": "uuid",
  "assignee_id": "uuid",
  "created_by": "uuid",
  "rank": "000123",
  "due_date": "2026-04-24",
  "created_at": "2026-04-11T00:00:00Z",
  "updated_at": "2026-04-12T00:00:00Z"
}
```

Example delete task response:

```text
204 No Content
```

### Users

- `GET /users?query=`

Used by the task form to search assignees by name or email.

Example user search response:

```json
{
  "users": [
    {
      "id": "uuid",
      "name": "TaskFlow Demo",
      "email": "test@example.com"
    }
  ]
}
```

### Observability

- `GET /metrics`

Used by Prometheus to scrape operational telemetry such as request rate, latency, in-flight requests, auth/project/task mutation counters, DB pool health, and Go runtime metrics.

### Error responses

Validation errors:

```json
{
  "error": "validation failed",
  "fields": {
    "email": "is required"
  }
}
```

Unauthenticated:

```json
{
  "error": "unauthorized"
}
```

Forbidden:

```json
{
  "error": "forbidden"
}
```

Not found:

```json
{
  "error": "not found"
}
```

## 8. Implementation Roadmap

The assignment baseline is implemented. The next work is tracked as checklist phases in [plans/taskflow-implementation.md](plans/taskflow-implementation.md), with product direction in [docs/taskflow-prd.md](docs/taskflow-prd.md) and detailed collaboration decisions in [docs/design-decisions.md](docs/design-decisions.md).

Near-term roadmap:

- Realtime comments and project activity feed from durable project events
- Notifications generated asynchronously from committed outbox events
- Search/indexing, attachments, and workspace analytics rollups
- Redis-backed rate limiting for REST and collaboration traffic
- Expanded observability for API, worker, Redis, collab gateway, outbox lag, replay behavior, and WebSocket health

## 9. Running Tests

Frontend:

```bash
cd frontend
npm install
npm test
npm run build
npm run lint
```

Backend:

The backend unit tests do not require PostgreSQL:

```bash
cd backend
go test ./...
go vet ./...
```

The backend integration tests expect PostgreSQL to be running. Start PostgreSQL first:

```bash
docker compose up -d db
cd backend
```

Integration packages share one Postgres database and isolate with
`truncate ... cascade`, so they must run **serially across packages**
(`-p 1`); running packages in parallel lets one package's truncate wipe
another's in-flight fixtures.

PowerShell:

```powershell
$env:TASKFLOW_TEST_DATABASE_URL = "postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable"
go test -tags integration -p 1 ./...
```

Bash:

```bash
TASKFLOW_TEST_DATABASE_URL=postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable go test -tags integration -p 1 ./...
```

Optional full local verification order:

```bash
docker compose up --build -d
cd backend && go test ./...
cd backend && TASKFLOW_TEST_DATABASE_URL=postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable go test -tags integration -p 1 ./...
cd frontend && npm test
cd frontend && npm run build
cd frontend && npm run lint
```

## 10. Repository Layout

```text
backend/                 Go API, migrations, seeds, Dockerfile
frontend/                React app and frontend Dockerfile
ops/prometheus/          Prometheus scrape configuration
ops/grafana/             Grafana provisioning and dashboard JSON
docs/                    PRD, design decisions, and supporting documentation
plans/                   Checklist-based implementation plans
docker-compose.yml       Local orchestration for the full stack
TASK.md                  Assignment requirements
```

## 11. Saved Planning Docs

- PRD: [docs/taskflow-prd.md](docs/taskflow-prd.md)
- Design decisions: [docs/design-decisions.md](docs/design-decisions.md)
- Implementation plan: [plans/taskflow-implementation.md](plans/taskflow-implementation.md)
