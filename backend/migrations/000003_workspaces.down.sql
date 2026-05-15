drop index if exists idx_projects_workspace_id;
alter table projects
    drop column if exists workspace_id;
drop table if exists workspace_invites;
drop table if exists workspace_members;
drop table if exists workspaces;
