create table if not exists workspaces (
    id uuid primary key default gen_random_uuid(),
    name text not null,
    owner_id uuid not null references users(id) on delete cascade,
    is_personal boolean not null default false,
    created_at timestamptz not null default now()
);

create table if not exists workspace_members (
    workspace_id uuid not null references workspaces(id) on delete cascade,
    user_id uuid not null references users(id) on delete cascade,
    role text not null check (role in ('owner', 'admin', 'member', 'viewer')),
    created_at timestamptz not null default now(),
    primary key (workspace_id, user_id)
);

create table if not exists workspace_invites (
    id uuid primary key default gen_random_uuid(),
    workspace_id uuid not null references workspaces(id) on delete cascade,
    email text not null,
    role text not null check (role in ('admin', 'member', 'viewer')),
    invited_by uuid not null references users(id) on delete cascade,
    status text not null default 'pending' check (status in ('pending', 'accepted', 'revoked')),
    created_at timestamptz not null default now(),
    unique (workspace_id, email)
);

create index if not exists idx_workspaces_owner_id on workspaces(owner_id);
create unique index if not exists uq_workspaces_personal_owner on workspaces(owner_id) where is_personal;
create index if not exists idx_workspace_members_user_id on workspace_members(user_id);
create index if not exists idx_workspace_invites_email on workspace_invites(email);

-- Backfill: one personal workspace per existing user.
insert into workspaces (name, owner_id, is_personal, created_at)
select u.name || '''s Workspace', u.id, true, u.created_at
from users u
where not exists (
    select 1 from workspaces w where w.owner_id = u.id and w.is_personal
);

-- Backfill: each user is the owner member of their personal workspace.
insert into workspace_members (workspace_id, user_id, role, created_at)
select w.id, w.owner_id, 'owner', w.created_at
from workspaces w
where w.is_personal
on conflict (workspace_id, user_id) do nothing;

alter table projects
    add column if not exists workspace_id uuid references workspaces(id) on delete cascade;

create index if not exists idx_projects_workspace_id on projects(workspace_id);

-- Backfill: attach existing projects to their owner's personal workspace.
update projects p
set workspace_id = w.id
from workspaces w
where w.owner_id = p.owner_id
  and w.is_personal
  and p.workspace_id is null;

-- NOTE: existing task assignees are intentionally NOT backfilled into
-- workspace_members. Membership grants workspace-wide visibility/create
-- access, whereas a historical assignee should only retain access to the
-- specific project they were assigned work in. That per-project access is
-- already preserved by the legacy task-assignee authorization path, so
-- promoting assignees to members here would over-grant access.

alter table projects
    alter column workspace_id set not null;
