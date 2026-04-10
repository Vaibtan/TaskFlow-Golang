# PRD: TaskFlow Senior-Quality Full-Stack System

## Summary

Build TaskFlow as a high-quality modular monolith: one Go API, one React frontend, PostgreSQL running only through Docker, and a design that is small in product scope but strong in correctness, modularity, operability, and testability.

This is not a feature-maximization exercise. The system should feel intentionally designed by a senior engineer: clear domain boundaries, explicit authorization, predictable APIs, migration-first persistence, polished UX states, and a TDD-first implementation path.

## Key Decisions

- Backend is a Go modular monolith with deep domain modules for auth, projects, tasks, users, and platform concerns.
- Frontend is React + TypeScript with React Router, server-state management for cached queries and optimistic mutations, and `shadcn/ui` + Tailwind for explicit UI composition.
- PostgreSQL is containerized only. No host-installed database is part of the supported local or review workflow.
- Docker Compose is the primary runtime path and must bring up database, API, frontend, and migration/seed flow with zero manual database setup.
- Real-time updates are an architectural seam only, not a committed v1 implementation.
- TDD is mandatory for implementation. Delivery will follow vertical red-green-refactor slices, not horizontal layer-by-layer buildout.

## Product and Domain Model

- `User`: `id`, `name`, `email`, `password_hash`, `created_at`
- `Project`: `id`, `name`, `description`, `owner_id`, `created_at`
- `Task`: `id`, `title`, `description`, `status`, `priority`, `project_id`, `assignee_id`, `created_by`, `due_date`, `created_at`, `updated_at`

### Authorization model

- Project owner has full control over project metadata and all tasks in the project.
- Any user who owns the project or is assigned at least one task in it can view the project.
- Any user who can already view the project can create a task in that project.
- Project owner can edit any task field.
- Assignees can update the `status` of tasks assigned to them.
- Task deletion is allowed for project owner or task creator.
- `401` is reserved for unauthenticated requests. `403` is reserved for authenticated but forbidden actions.

### Assignment model

- Task assignment uses a lightweight authenticated user search API.
- No separate membership or invite system exists in v1.
- Project participation is derived from ownership and assigned work.

## Public APIs and Interfaces

- `POST /auth/register`
- `POST /auth/login`
- `GET /projects?page=&limit=`
- `POST /projects`
- `GET /projects/:id`
- `PATCH /projects/:id`
- `DELETE /projects/:id`
- `GET /projects/:id/tasks?status=&assignee=&page=&limit=`
- `POST /projects/:id/tasks`
- `PATCH /tasks/:id`
- `DELETE /tasks/:id`
- `GET /projects/:id/stats`
- `GET /users?query=`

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
- **Tasks module**: create/update/delete, task policy enforcement, status transitions, task filters
- **Users module**: assignee search
- **Platform module**: config, DB lifecycle, migrations, seeding, logging, HTTP server, graceful shutdown

- **Session frontend module**: auth screens, token persistence, current-user state, protected routes
- **Projects workspace module**: projects list, project detail, board layout, filters, stats display
- **Task interaction module**: task modal, optimistic status update, rollback handling, assignee search
- **API client module**: typed requests, auth header injection, error normalization, retry policy
- **UI shell module**: navbar, loading states, error states, empty states, responsive layout, dark mode persistence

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

- Drag-and-drop status movement using the existing task patch contract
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
- Owner can create/update/delete project and edit any task field.
- Visible collaborator can create a task in a project they can access.
- Assignee can update only the status of their assigned task.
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
