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
        insert into projects (name, description, owner_id)
        values ('Launch Readiness', 'Seeded project for immediate reviewer testing', '{{USER_ID}}')
        returning id into seed_project_id;
    end if;

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date)
    select 'Create deployment checklist', 'Capture rollout and rollback tasks', 'todo', 'high', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 3
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Create deployment checklist'
    );

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date)
    select 'Validate API contract', 'Review project and task endpoints from the UI', 'in_progress', 'medium', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 5
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Validate API contract'
    );

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date)
    select 'Prepare reviewer walkthrough', 'Document the happy path for evaluation', 'done', 'low', seed_project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 7
    where not exists (
        select 1 from tasks where project_id = seed_project_id and title = 'Prepare reviewer walkthrough'
    );
end $$;
