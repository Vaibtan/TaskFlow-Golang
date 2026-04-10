create extension if not exists pgcrypto;

create table if not exists users (
    id uuid primary key default gen_random_uuid(),
    name text not null,
    email text not null unique,
    password_hash text not null,
    created_at timestamptz not null default now()
);

create table if not exists projects (
    id uuid primary key default gen_random_uuid(),
    name text not null,
    description text,
    owner_id uuid not null references users(id) on delete cascade,
    created_at timestamptz not null default now()
);

create table if not exists tasks (
    id uuid primary key default gen_random_uuid(),
    title text not null,
    description text,
    status text not null default 'todo' check (status in ('todo', 'in_progress', 'done')),
    priority text not null check (priority in ('low', 'medium', 'high')),
    project_id uuid not null references projects(id) on delete cascade,
    assignee_id uuid references users(id) on delete set null,
    created_by uuid not null references users(id) on delete cascade,
    due_date date,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create index if not exists idx_projects_owner_id on projects(owner_id);
create index if not exists idx_tasks_project_id on tasks(project_id);
create index if not exists idx_tasks_assignee_id on tasks(assignee_id);
create index if not exists idx_tasks_created_by on tasks(created_by);
create index if not exists idx_tasks_status on tasks(status);
