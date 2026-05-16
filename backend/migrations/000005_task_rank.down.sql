drop index if exists idx_tasks_project_status_rank;
alter table tasks drop column if exists rank;
