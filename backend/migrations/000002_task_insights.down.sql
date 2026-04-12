drop index if exists idx_task_events_task_id;
drop index if exists idx_task_events_project_id_occurred_at;
drop table if exists task_events;
drop index if exists idx_tasks_completed_at;
alter table tasks
    drop column if exists completed_at;
