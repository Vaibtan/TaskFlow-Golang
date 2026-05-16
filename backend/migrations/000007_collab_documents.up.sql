-- Collaborative task-description documents (design decisions #4, #5, #7,
-- #23, #28, #58). The server is a persistence coordinator, not a CRDT
-- merge authority: collab_documents holds the latest compacted snapshot
-- plus a denormalized Markdown text projection, and
-- collab_document_updates is the append-only update log. tasks.description
-- remains the scalar projection for list/detail reads.
create table if not exists collab_documents (
    id uuid primary key default gen_random_uuid(),
    task_id uuid not null unique references tasks(id) on delete cascade,
    text_projection text not null default '',
    snapshot bytea not null default ''::bytea,
    snapshot_version bigint not null default 0,
    update_seq bigint not null default 0,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);

create table if not exists collab_document_updates (
    id uuid primary key default gen_random_uuid(),
    document_id uuid not null references collab_documents(id) on delete cascade,
    seq bigint not null,
    kind text not null,
    payload bytea not null,
    actor_id uuid references users(id) on delete set null,
    created_at timestamptz not null default now(),
    unique (document_id, seq)
);
