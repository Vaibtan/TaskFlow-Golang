# TaskFlow

TaskFlow is a full-stack task management system built for the take-home assignment in [TASK.md](TASK.md). It includes JWT authentication, project and task management, relational authorization rules, PostgreSQL migrations, Docker-first local setup, and a responsive React workspace.

## 1. Overview

- **Backend**: Go modular monolith, `chi`, `pgx`, `golang-migrate`, `slog`
- **Frontend**: React + TypeScript, React Router, TanStack Query, React Hook Form, Zod, custom Tailwind-based UI primitives
- **Database**: PostgreSQL, run through Docker only
- **Runtime**: Docker Compose brings up PostgreSQL, API, and frontend

## 2. Architecture Decisions

- I kept the backend as a modular monolith instead of over-engineering it into multiple services. That keeps the system easier to reason about while still allowing clear domain boundaries across auth, projects, tasks, users, and platform concerns.
- PostgreSQL is managed only through Docker so the project stays reproducible and reviewers do not need a host database install.
- Migrations run automatically on API startup, and seeding is idempotent. That keeps `docker compose up` as the primary happy path.
- Authorization is explicit and deliberate:
- project owner controls project metadata and all task fields
- visible collaborators can create tasks in accessible projects
- assignees can update only the status of tasks assigned to them
- owner or task creator can delete tasks
- The frontend is board-first because task status is the most important state transition in this product. Filters, optimistic status updates, and visible loading/error/empty states are treated as core UX, not polish.
- Real-time updates are intentionally left out of the first implementation even though the design can accommodate them later. The priority here was correctness, reviewability, and a strong Docker path.

## 3. Running Locally

Prerequisites: Docker and Docker Compose.

```bash
git clone https://github.com/Vaibtan/TaskFlow-Golang.git
cd TaskFlow-Golang
cp .env.example .env
docker compose up --build
```

Apps:

- Frontend: `http://localhost:3000`
- API: `http://localhost:8080`
- Health check: `http://localhost:8080/healthz`

PostgreSQL runs inside Docker only and is exposed on `${POSTGRES_PORT}` from `.env`.

## 4. Running Migrations

Migrations run automatically when the API container starts.

If you want to recreate the database state from scratch:

```bash
docker compose down -v
docker compose up --build
```

## 5. Test Credentials

```text
Email:    test@example.com
Password: password123
```

These credentials are seeded automatically on startup.

## 6. API Reference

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

### Projects

- `GET /projects?page=&limit=`
- `POST /projects`
- `GET /projects/:id`
- `PATCH /projects/:id`
- `DELETE /projects/:id`
- `GET /projects/:id/stats`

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

### Tasks

- `GET /projects/:id/tasks?status=&assignee=&page=&limit=`
- `POST /projects/:id/tasks`
- `PATCH /tasks/:id`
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

## 7. Running Tests

Frontend:

```bash
cd frontend
npm test
```

Backend:

The backend integration tests expect PostgreSQL to be running. A simple path is:

```bash
docker compose up -d db
cd backend
set TASKFLOW_TEST_DATABASE_URL=postgres://taskflow:taskflow@127.0.0.1:5432/taskflow?sslmode=disable
go test -tags integration ./...
```

## 8. Saved Planning Docs

- PRD: [docs/taskflow-prd.md](docs/taskflow-prd.md)
- Implementation plan: [plans/taskflow-implementation.md](plans/taskflow-implementation.md)

## 9. What I'd Do With More Time

- Add a collaborator membership model instead of deriving collaboration from assigned work.
- Add backend audit events for task mutations and ownership-sensitive actions.
- Add real-time project updates over SSE for multi-user task boards.
- Add more frontend tests around task board mutations, modal flows, and drag-and-drop behavior.
- Add stronger backend integration test isolation with ephemeral per-test databases.
- Add rate limiting and refresh-token support for a more production-complete auth story.
