-- Durable, per-project ordered event stream for board replay. This is
-- intentionally separate from task_events (product analytics/activity):
-- event_type is free text so the realtime contract can evolve without a
-- schema migration per new event kind.
create table if not exists project_events (
    id uuid primary key default gen_random_uuid(),
    project_id uuid not null references projects(id) on delete cascade,
    sequence bigint not null,
    event_type text not null,
    actor_id uuid references users(id) on delete set null,
    payload jsonb not null default '{}'::jsonb,
    occurred_at timestamptz not null default now(),
    unique (project_id, sequence)
);

create index if not exists idx_project_events_project_sequence
    on project_events(project_id, sequence);

-- Transactional outbox for relayable events (lifecycle + cross-cutting
-- changes that are not part of a single project's replay stream).
create table if not exists outbox_events (
    id uuid primary key default gen_random_uuid(),
    event_id uuid not null unique,
    aggregate_type text not null,
    aggregate_id uuid not null,
    event_type text not null,
    payload jsonb not null default '{}'::jsonb,
    created_at timestamptz not null default now(),
    published_at timestamptz,
    attempts int not null default 0
);

create index if not exists idx_outbox_events_unpublished
    on outbox_events(created_at)
    where published_at is null;

-- Per-project monotonic sequence allocator. Bumped with
-- UPDATE ... RETURNING inside the domain transaction so concurrent
-- writers serialize on the project row and never collide on a sequence.
alter table projects
    add column if not exists event_seq bigint not null default 0;
