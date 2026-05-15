alter table projects
    drop column if exists event_seq;
drop index if exists idx_outbox_events_unpublished;
drop table if exists outbox_events;
drop index if exists idx_project_events_project_sequence;
drop table if exists project_events;
