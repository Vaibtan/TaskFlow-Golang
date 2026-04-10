do $$
declare
    project_id uuid;
begin
    insert into projects (name, description, owner_id)
    values ('Launch Readiness', 'Seeded project for immediate reviewer testing', '{{USER_ID}}')
    returning id into project_id;

    insert into tasks (title, description, status, priority, project_id, assignee_id, created_by, due_date)
    values
        ('Create deployment checklist', 'Capture rollout and rollback tasks', 'todo', 'high', project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 3),
        ('Validate API contract', 'Review project and task endpoints from the UI', 'in_progress', 'medium', project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 5),
        ('Prepare reviewer walkthrough', 'Document the happy path for evaluation', 'done', 'low', project_id, '{{USER_ID}}', '{{USER_ID}}', current_date + 7);
end $$;
