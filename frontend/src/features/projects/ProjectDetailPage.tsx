import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'

import { api, ApiError } from '../../lib/api'
import type { Task } from '../../lib/types'
import { useSession } from '../auth/session'
import { TaskModal } from '../tasks/TaskModal'

type TaskListData = {
  tasks: Task[]
  meta: {
    page: number
    limit: number
    total: number
  }
}

const columns = [
  { id: 'todo', label: 'To do' },
  { id: 'in_progress', label: 'In progress' },
  { id: 'done', label: 'Done' },
] as const

export function ProjectDetailPage() {
  const { projectId = '' } = useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { token, user } = useSession()
  const [filters, setFilters] = useState({ status: '', assignee: '', page: 1 })
  const [modalState, setModalState] = useState<{ mode: 'create' | 'edit'; task?: Task } | null>(null)
  const [draggingTaskId, setDraggingTaskId] = useState<string | null>(null)
  const [inlineError, setInlineError] = useState<string | null>(null)

  const projectQuery = useQuery({
    queryKey: ['project', projectId],
    queryFn: () => api.getProject(token!, projectId),
  })

  const tasksQuery = useQuery({
    queryKey: ['tasks', projectId, filters],
    queryFn: () => api.listTasks(token!, projectId, filters),
    enabled: Boolean(projectId),
  })

  const statsQuery = useQuery({
    queryKey: ['project-stats', projectId],
    queryFn: () => api.getProjectStats(token!, projectId),
    enabled: Boolean(projectId),
  })

  const taskMutation = useMutation({
    mutationFn: ({ taskId, payload }: { taskId: string; payload: Record<string, unknown> }) =>
      api.updateTask(token!, taskId, payload),
    onMutate: async ({ taskId, payload }) => {
      setInlineError(null)
      await queryClient.cancelQueries({ queryKey: ['tasks', projectId] })
      const previous = queryClient.getQueriesData<TaskListData>({ queryKey: ['tasks', projectId] })

      queryClient.setQueriesData<TaskListData>({ queryKey: ['tasks', projectId] }, (current) => {
        if (!current?.tasks) return current
        return {
          ...current,
          tasks: current.tasks.map((task) =>
            task.id === taskId ? { ...task, ...payload, updated_at: new Date().toISOString() } : task,
          ),
        }
      })

      return { previous }
    },
    onError: (error, _vars, context) => {
      context?.previous.forEach(([key, value]) => queryClient.setQueryData(key, value))
      setInlineError(
        error instanceof ApiError ? error.message : 'Task update failed. The board was rolled back.',
      )
    },
    onSettled: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] }),
      ])
    },
  })

  const createTask = useMutation({
    mutationFn: (payload: Parameters<typeof api.createTask>[2]) => api.createTask(token!, projectId, payload),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] }),
      ])
    },
  })

  const deleteTask = useMutation({
    mutationFn: (taskId: string) => api.deleteTask(token!, taskId),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] }),
      ])
    },
  })

  const deleteProject = useMutation({
    mutationFn: () => api.deleteProject(token!, projectId),
    onSuccess: () => navigate('/projects'),
  })

  const groupedTasks = useMemo(() => {
    const list = tasksQuery.data?.tasks ?? []
    return columns.map((column) => ({
      ...column,
      tasks: list.filter((task) => task.status === column.id),
    }))
  }, [tasksQuery.data?.tasks])

  const assigneeOptions = statsQuery.data?.by_assignee ?? []
  const isOwner = projectQuery.data?.owner_id === user?.id

  return (
    <div className="space-y-6">
      <div className="flex items-center gap-3 text-sm text-[var(--text-muted)]">
        <Link to="/projects" className="hover:text-[var(--text-strong)]">
          Projects
        </Link>
        <span>/</span>
        <span>{projectQuery.data?.name ?? 'Workspace'}</span>
      </div>

      {projectQuery.isLoading ? <SurfaceMessage message="Loading project workspace..." /> : null}
      {projectQuery.isError ? <SurfaceMessage message="Unable to load this project." tone="error" /> : null}

      {projectQuery.data ? (
        <>
          <section className="grid gap-4 xl:grid-cols-[1.25fr_0.75fr]">
            <div className="rounded-[28px] border border-[var(--border)] bg-[var(--surface)] p-6 shadow-lg shadow-slate-950/5">
              <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
                <div>
                  <p className="text-sm uppercase tracking-[0.2em] text-[var(--text-muted)]">Project workspace</p>
                  <h1 className="mt-3 font-display text-4xl font-semibold text-[var(--text-strong)]">
                    {projectQuery.data.name}
                  </h1>
                  <p className="mt-3 max-w-3xl text-base leading-7 text-[var(--text-muted)]">
                    {projectQuery.data.description ||
                      'No description yet. The board below is the source of truth for execution state.'}
                  </p>
                </div>
                <div className="flex flex-wrap gap-3">
                  <button type="button" className="button-primary" onClick={() => setModalState({ mode: 'create' })}>
                    Create task
                  </button>
                  {isOwner ? (
                    <button
                      type="button"
                      className="button-secondary"
                      onClick={() => deleteProject.mutate()}
                      disabled={deleteProject.isPending}
                    >
                      Delete project
                    </button>
                  ) : null}
                </div>
              </div>
            </div>

            <aside className="rounded-[28px] border border-[var(--border)] bg-[var(--panel)] p-6">
              <div className="text-sm uppercase tracking-[0.2em] text-[var(--text-muted)]">Project stats</div>
              {statsQuery.isLoading ? (
                <div className="mt-4 text-sm text-[var(--text-muted)]">Loading stats...</div>
              ) : (
                <>
                  <div className="mt-4 grid gap-3 sm:grid-cols-3 xl:grid-cols-1">
                    {columns.map((column) => (
                      <div key={column.id} className="rounded-[22px] bg-[var(--surface)] px-4 py-4">
                        <div className="text-sm text-[var(--text-muted)]">{column.label}</div>
                        <div className="mt-2 font-display text-3xl text-[var(--text-strong)]">
                          {statsQuery.data?.by_status[column.id] ?? 0}
                        </div>
                      </div>
                    ))}
                  </div>
                  <div className="mt-5">
                    <div className="mb-2 text-sm font-medium text-[var(--text-strong)]">By assignee</div>
                    <div className="space-y-2">
                      {assigneeOptions.length ? (
                        assigneeOptions.map((item) => (
                          <div
                            key={`${item.assignee_id}-${item.name}`}
                            className="flex items-center justify-between rounded-[18px] bg-[var(--surface)] px-4 py-3 text-sm"
                          >
                            <span className="text-[var(--text-strong)]">{item.name}</span>
                            <span className="text-[var(--text-muted)]">{item.count}</span>
                          </div>
                        ))
                      ) : (
                        <div className="rounded-[18px] bg-[var(--surface)] px-4 py-3 text-sm text-[var(--text-muted)]">
                          No assignee stats yet.
                        </div>
                      )}
                    </div>
                  </div>
                </>
              )}
            </aside>
          </section>

          <section className="rounded-[28px] border border-[var(--border)] bg-[var(--surface)] p-6 shadow-lg shadow-slate-950/5">
            <div className="flex flex-col gap-4 lg:flex-row lg:items-end lg:justify-between">
              <div>
                <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">Task board</h2>
                <p className="text-sm text-[var(--text-muted)]">
                  Status changes update optimistically and roll back on failure.
                </p>
              </div>
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                <label className="block">
                  <span className="mb-2 block text-sm text-[var(--text-muted)]">Filter by status</span>
                  <select
                    className="input"
                    value={filters.status}
                    onChange={(event) =>
                      setFilters((current) => ({ ...current, status: event.target.value, page: 1 }))
                    }
                  >
                    <option value="">All statuses</option>
                    {columns.map((column) => (
                      <option key={column.id} value={column.id}>
                        {column.label}
                      </option>
                    ))}
                  </select>
                </label>
                <label className="block">
                  <span className="mb-2 block text-sm text-[var(--text-muted)]">Filter by assignee</span>
                  <select
                    className="input"
                    value={filters.assignee}
                    onChange={(event) =>
                      setFilters((current) => ({ ...current, assignee: event.target.value, page: 1 }))
                    }
                  >
                    <option value="">All assignees</option>
                    {assigneeOptions
                      .filter((item) => item.assignee_id)
                      .map((item) => (
                        <option key={item.assignee_id} value={item.assignee_id ?? ''}>
                          {item.name}
                        </option>
                      ))}
                  </select>
                </label>
                <div className="flex items-end gap-3">
                  <button
                    type="button"
                    className="button-secondary"
                    onClick={() => setFilters({ status: '', assignee: '', page: 1 })}
                  >
                    Clear filters
                  </button>
                </div>
              </div>
            </div>

            {inlineError ? <SurfaceMessage message={inlineError} tone="error" /> : null}
            {tasksQuery.isLoading ? <SurfaceMessage message="Loading tasks..." /> : null}
            {tasksQuery.isError ? <SurfaceMessage message="Unable to load tasks." tone="error" /> : null}

            {tasksQuery.data && tasksQuery.data.tasks.length === 0 ? (
              <SurfaceMessage message="No tasks match the current filters." />
            ) : null}

            {tasksQuery.data?.tasks.length ? (
              <>
                <div className="mt-6 grid gap-4 xl:grid-cols-3">
                  {groupedTasks.map((column) => (
                    <div
                      key={column.id}
                      className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-4"
                      onDragOver={(event) => event.preventDefault()}
                      onDrop={() => {
                        if (!draggingTaskId) return
                        taskMutation.mutate({ taskId: draggingTaskId, payload: { status: column.id } })
                        setDraggingTaskId(null)
                      }}
                    >
                      <div className="mb-4 flex items-center justify-between">
                        <div>
                          <div className="font-display text-xl font-semibold text-[var(--text-strong)]">
                            {column.label}
                          </div>
                          <div className="text-sm text-[var(--text-muted)]">{column.tasks.length} tasks</div>
                        </div>
                        <span className="rounded-full bg-[var(--accent-soft)] px-3 py-1 text-sm text-[var(--text-strong)]">
                          {statsQuery.data?.by_status[column.id] ?? column.tasks.length}
                        </span>
                      </div>

                      <div className="space-y-3">
                        {column.tasks.length ? (
                          column.tasks.map((task) => (
                            <article
                              key={task.id}
                              draggable
                              onDragStart={() => setDraggingTaskId(task.id)}
                              className="rounded-[22px] border border-[var(--border)] bg-[var(--surface)] p-4 shadow-lg shadow-slate-950/5"
                            >
                              <div className="flex items-start justify-between gap-3">
                                <div>
                                  <h3 className="font-medium text-[var(--text-strong)]">{task.title}</h3>
                                  <p className="mt-2 text-sm leading-6 text-[var(--text-muted)]">
                                    {task.description || 'No description'}
                                  </p>
                                </div>
                                <span className="priority-badge">{task.priority}</span>
                              </div>

                              <div className="mt-4 grid gap-3 text-sm text-[var(--text-muted)]">
                                <div>Due: {task.due_date ?? 'No due date'}</div>
                                <div>Assignee: {lookupAssigneeName(assigneeOptions, task.assignee_id)}</div>
                              </div>

                              <div className="mt-4 flex flex-wrap gap-2">
                                <select
                                  className="input !min-h-10 !w-auto !rounded-full !px-3 !py-2 !text-sm"
                                  value={task.status}
                                  onChange={(event) =>
                                    taskMutation.mutate({
                                      taskId: task.id,
                                      payload: { status: event.target.value },
                                    })
                                  }
                                >
                                  {columns.map((option) => (
                                    <option key={option.id} value={option.id}>
                                      {option.label}
                                    </option>
                                  ))}
                                </select>
                                {isOwner ? (
                                  <button
                                    type="button"
                                    className="button-secondary"
                                    onClick={() => setModalState({ mode: 'edit', task })}
                                  >
                                    Edit
                                  </button>
                                ) : null}
                                {(isOwner || task.created_by === user?.id) ? (
                                  <button
                                    type="button"
                                    className="button-secondary"
                                    onClick={() => deleteTask.mutate(task.id)}
                                  >
                                    Delete
                                  </button>
                                ) : null}
                              </div>
                            </article>
                          ))
                        ) : (
                          <div className="rounded-[20px] border border-dashed border-[var(--border)] px-4 py-8 text-center text-sm text-[var(--text-muted)]">
                            No tasks in this column.
                          </div>
                        )}
                      </div>
                    </div>
                  ))}
                </div>

                <div className="mt-5 flex items-center justify-end gap-3">
                  <button
                    type="button"
                    className="button-secondary"
                    disabled={filters.page === 1}
                    onClick={() =>
                      setFilters((current) => ({ ...current, page: Math.max(1, current.page - 1) }))
                    }
                  >
                    Previous
                  </button>
                  <span className="text-sm text-[var(--text-muted)]">Page {filters.page}</span>
                  <button
                    type="button"
                    className="button-secondary"
                    disabled={(tasksQuery.data.meta.page * tasksQuery.data.meta.limit) >= tasksQuery.data.meta.total}
                    onClick={() => setFilters((current) => ({ ...current, page: current.page + 1 }))}
                  >
                    Next
                  </button>
                </div>
              </>
            ) : null}
          </section>
        </>
      ) : null}

      {modalState && token && projectQuery.data && user ? (
        <TaskModal
          key={modalState.task?.id ?? 'create'}
          token={token}
          projectOwnerId={projectQuery.data.owner_id}
          currentUserId={user.id}
          openMode={modalState.mode}
          task={modalState.task}
          onClose={() => setModalState(null)}
          onSubmit={async (payload) => {
            if (modalState.mode === 'create') {
              await createTask.mutateAsync(payload)
              return
            }

            if (!modalState.task) return
            await taskMutation.mutateAsync({ taskId: modalState.task.id, payload })
          }}
        />
      ) : null}
    </div>
  )
}

function SurfaceMessage({
  message,
  tone = 'neutral',
}: {
  message: string
  tone?: 'neutral' | 'error'
}) {
  return (
    <div
      className={`mt-4 rounded-[24px] border px-4 py-4 text-sm ${
        tone === 'error'
          ? 'border-rose-300/30 bg-rose-500/10 text-rose-200'
          : 'border-[var(--border)] bg-[var(--panel)] text-[var(--text-muted)]'
      }`}
    >
      {message}
    </div>
  )
}

function lookupAssigneeName(
  assigneeOptions: Array<{ assignee_id: string | null; name: string }>,
  assigneeId: string | null,
) {
  if (!assigneeId) {
    return 'Unassigned'
  }
  return assigneeOptions.find((item) => item.assignee_id === assigneeId)?.name ?? 'Assigned'
}
