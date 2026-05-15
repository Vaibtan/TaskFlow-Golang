do $$
declare
    seed_project_id uuid;
begin
    select id
    into seed_project_id
    from projects
    where owner_id = '{{USER_ID}}'
      and name = 'Launch Readiness'
    limit 1;

    if seed_project_id is null then
        insert into projects (name, description, owner_id, workspace_id)
        values ('Launch Readiness', 'Seeded project for immediate reviewer testing', '{{USER_ID}}', '{{WORKSPACE_ID}}')
        returning id into seed_project_id;
    end if;

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date, completed_at)
    select 'Create deployment checklist', 'Capture rollout and rollback tasks', 'todo', 'high', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 3, null
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Create deployment checklist'
    );

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date, completed_at)
    select 'Validate API contract', 'Review project and task endpoints from the UI', 'in_progress', 'medium', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 5, null
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Validate API contract'
    );

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date, completed_at)
    select 'Prepare reviewer walkthrough', 'Document the happy path for evaluation', 'done', 'low', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 7, now()
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Prepare reviewer walkthrough'
    );

    update tasks
    set completed_at = coalesce(completed_at, now())
    where project_id = seed_project_id
      and title = 'Prepare reviewer walkthrough'
      and status = 'done';

    insert into task_events (task_id, project_id, actor_id, event_type, to_status, to_assignee_id, metadata)
    select t.id, seed_project_id, '{{USER_ID}}', 'task_created', t.status, t.assignee_id, jsonb_build_object('task_title', t.title)
    from tasks t
    where t.project_id = seed_project_id
      and t.title in ('Create deployment checklist', 'Validate API contract', 'Prepare reviewer walkthrough')
      and not exists (
        select 1
        from task_events e
        where e.project_id = seed_project_id
          and e.task_id = t.id
          and e.event_type = 'task_created'
      );

    insert into task_events (task_id, project_id, actor_id, event_type, from_status, to_status, to_assignee_id, metadata)
    select t.id, seed_project_id, '{{USER_ID}}', 'task_status_changed', 'todo', t.status, t.assignee_id, jsonb_build_object('task_title', t.title)
    from tasks t
    where t.project_id = seed_project_id
      and t.title in ('Validate API contract', 'Prepare reviewer walkthrough')
      and not exists (
        select 1
        from task_events e
        where e.project_id = seed_project_id
          and e.task_id = t.id
          and e.event_type = 'task_status_changed'
      );
end $$;
