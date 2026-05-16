-- Re-normalize existing ranks before enforcing uniqueness. This handles
-- any rows inserted through legacy/default paths before rank allocation
-- was fully serialized.
with ordered as (
    select
        id,
        row_number() over (
            partition by project_id, status
            order by rank, created_at desc, id desc
        ) as position
    from tasks
)
update tasks t
set rank = lpad((ordered.position * 1000)::text, 12, '0')
from ordered
where ordered.id = t.id;

create unique index if not exists uq_tasks_project_status_rank
    on tasks (project_id, status, rank);
