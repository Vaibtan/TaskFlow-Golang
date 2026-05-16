-- Server-owned LexoRank-style ordering per project/status column
-- (design decisions #26 and #27). rank is a base-36 string; tasks in a
-- column are ordered by it ascending. Existing rows are backfilled
-- deterministically by (created_at, id) so the current board order is
-- preserved. Ranks start at "000001" (not all-zeros) so a task can
-- still be inserted before the first one.
alter table tasks add column if not exists rank text;

update tasks t
set rank = sub.rank
from (
    select id,
           lpad(
               (row_number() over (
                   partition by project_id, status
                   order by created_at, id
               ))::text,
               6, '0'
           ) as rank
    from tasks
) sub
where t.id = sub.id;

-- Default is the first-rank in a column so rows inserted without an
-- explicit rank (seed data, raw test inserts) remain orderable; the
-- Create/move write paths always compute and pass an explicit rank.
alter table tasks alter column rank set default '000001';
alter table tasks alter column rank set not null;

create index if not exists idx_tasks_project_status_rank
    on tasks (project_id, status, rank);
