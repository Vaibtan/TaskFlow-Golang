alter table tasks
    add column if not exists completed_at timestamptz;

create index if not exists idx_tasks_completed_at on tasks(completed_at);

create table if not exists task_events (
    id uuid primary key default gen_random_uuid(),
    task_id uuid references tasks(id) on delete set null,
    project_id uuid not null references projects(id) on delete cascade,
    actor_id uuid references users(id) on delete set null,
    event_type text not null check (event_type in (
        'task_created',
        'task_updated',
        'task_status_changed',
        'task_assignee_changed',
        'task_deleted'
    )),
    from_status text,
    to_status text,
    from_assignee_id uuid references users(id) on delete set null,
    to_assignee_id uuid references users(id) on delete set null,
    metadata jsonb not null default '{}'::jsonb,
    occurred_at timestamptz not null default now()
);

create index if not exists idx_task_events_project_id_occurred_at on task_events(project_id, occurred_at desc);
create index if not exists idx_task_events_task_id on task_events(task_id);
