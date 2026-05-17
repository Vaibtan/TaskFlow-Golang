import {
  DndContext,
  KeyboardSensor,
  PointerSensor,
  closestCorners,
  useDroppable,
  useSensor,
  useSensors,
  type DragEndEvent,
} from '@dnd-kit/core'
import {
  SortableContext,
  sortableKeyboardCoordinates,
  useSortable,
  verticalListSortingStrategy,
} from '@dnd-kit/sortable'
import { CSS } from '@dnd-kit/utilities'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState, type ReactNode } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'

import { api, ApiError } from '../../lib/api'
import type { ProjectInsights, Task } from '../../lib/types'
import { useSession } from '../auth/session'
import { TaskModal } from '../tasks/TaskModal'
import { computeMovePayload, type BoardColumn, type MovePayload } from './boardMove'
import { useProjectRealtime } from './useProjectRealtime'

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
  const [inlineError, setInlineError] = useState<string | null>(null)
  const [activeView, setActiveView] = useState<'board' | 'insights'>('board')
  const [insightsWindow, setInsightsWindow] = useState<'7d' | '30d' | '90d'>('30d')
  const useProjectDetailTasks = activeView === 'board' && !filters.status && !filters.assignee && filters.page === 1
  const canReorderBoard = useProjectDetailTasks

  const projectQuery = useQuery({
    queryKey: ['project', projectId],
    queryFn: () => api.getProject(token!, projectId),
  })
  const realtimeStatus = useProjectRealtime(projectQuery.data ? projectId : '', token)

  const tasksQuery = useQuery({
    queryKey: ['tasks', projectId, filters],
    queryFn: () => api.listTasks(token!, projectId, filters),
    enabled: Boolean(projectId) && activeView === 'board' && !useProjectDetailTasks,
  })

  const statsQuery = useQuery({
    queryKey: ['project-stats', projectId],
    queryFn: () => api.getProjectStats(token!, projectId),
    enabled: Boolean(projectId),
  })

  const insightsQuery = useQuery({
    queryKey: ['project-insights', projectId, insightsWindow],
    queryFn: () => api.getProjectInsights(token!, projectId, insightsWindow),
    enabled: Boolean(projectId),
  })

  const taskMutation = useMutation({
    mutationFn: ({ taskId, payload }: { taskId: string; payload: Record<string, unknown> }) =>
      api.updateTask(token!, taskId, payload),
    onMutate: async ({ taskId, payload }) => {
      setInlineError(null)
      await queryClient.cancelQueries({ queryKey: ['tasks', projectId] })
      await queryClient.cancelQueries({ queryKey: ['project', projectId] })
      const previous = queryClient.getQueriesData<TaskListData>({ queryKey: ['tasks', projectId] })
      const previousProject = queryClient.getQueryData<{ tasks?: Task[] }>(['project', projectId])

      queryClient.setQueriesData<TaskListData>({ queryKey: ['tasks', projectId] }, (current) => {
        if (!current?.tasks) return current
        return {
          ...current,
          tasks: current.tasks.map((task) =>
            task.id === taskId ? { ...task, ...payload, updated_at: new Date().toISOString() } : task,
          ),
        }
      })

      queryClient.setQueryData<{ tasks?: Task[] }>(['project', projectId], (current) => {
        if (!current?.tasks) return current
        return {
          ...current,
          tasks: current.tasks.map((task) =>
            task.id === taskId ? { ...task, ...payload, updated_at: new Date().toISOString() } : task,
          ),
        }
      })

      return { previous, previousProject }
    },
    onError: (error, _vars, context) => {
      context?.previous.forEach(([key, value]) => queryClient.setQueryData(key, value))
      if (context?.previousProject) {
        queryClient.setQueryData(['project', projectId], context.previousProject)
      }
      setInlineError(
        error instanceof ApiError ? error.message : 'Task update failed. The board was rolled back.',
      )
    },
    onSettled: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-insights', projectId] }),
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
        queryClient.invalidateQueries({ queryKey: ['project-insights', projectId] }),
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
        queryClient.invalidateQueries({ queryKey: ['project-insights', projectId] }),
      ])
    },
  })

  // Description is owned by the collaborative document path (decision
  // #57); edits go through PUT /tasks/{id}/description, not PATCH.
  const descriptionMutation = useMutation({
    mutationFn: ({ taskId, text }: { taskId: string; text: string }) =>
      api.saveDescription(token!, taskId, text),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project', projectId] }),
      ])
    },
  })

  const deleteProject = useMutation({
    mutationFn: () => api.deleteProject(token!, projectId),
    onSuccess: () => navigate('/projects'),
  })

  // The server owns the canonical rank; the client only sends the move
  // intent and converges via the authoritative refetch-on-event path
  // (no optimistic rank patch).
  const moveMutation = useMutation({
    mutationFn: ({ taskId, payload }: { taskId: string; payload: MovePayload }) =>
      api.moveTask(token!, taskId, payload),
    onError: (error) => {
      setInlineError(
        error instanceof ApiError ? error.message : 'Could not move the task. The board will refresh.',
      )
    },
    onSettled: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ['tasks', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] }),
        queryClient.invalidateQueries({ queryKey: ['project-insights', projectId] }),
      ])
    },
  })

  const taskData = useProjectDetailTasks
    ? {
        tasks: projectQuery.data?.tasks ?? [],
        meta: {
          page: 1,
          limit: projectQuery.data?.tasks.length ?? 0,
          total: projectQuery.data?.tasks.length ?? 0,
        },
      }
    : tasksQuery.data

  const groupedTasks = useMemo(() => {
    const list = taskData?.tasks ?? []
    return columns.map((column) => ({
      ...column,
      tasks: list.filter((task) => task.status === column.id),
    }))
  }, [taskData?.tasks])

  const assigneeOptions = statsQuery.data?.by_assignee ?? []
  const isOwner = projectQuery.data?.owner_id === user?.id
  const throughputMax = Math.max(...(insightsQuery.data?.throughput.map((point) => point.completed) ?? [1]))

  const boardColumns = useMemo<BoardColumn[]>(
    () => groupedTasks.map((column) => ({ status: column.id, tasks: column.tasks })),
    [groupedTasks],
  )

  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 5 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  )

  const handleDragEnd = (event: DragEndEvent) => {
    if (!canReorderBoard) return

    const { active, over } = event
    if (!over) return
    const activeId = String(active.id)
    const overId = String(over.id)

    let targetStatus: Task['status']
    let targetIndex: number
    if (overId.startsWith('col:')) {
      targetStatus = overId.slice(4) as Task['status']
      const column = boardColumns.find((item) => item.status === targetStatus)
      targetIndex = column ? column.tasks.filter((task) => task.id !== activeId).length : 0
    } else {
      const column = boardColumns.find((item) => item.tasks.some((task) => task.id === overId))
      if (!column) return
      targetStatus = column.status
      targetIndex = column.tasks.findIndex((task) => task.id === overId)
    }

    const payload = computeMovePayload(boardColumns, activeId, targetStatus, targetIndex)
    if (!payload) return
    setInlineError(null)
    moveMutation.mutate({ taskId: activeId, payload })
  }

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
            <div className="mb-6 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <div>
                <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">Workspace views</h2>
                <p className="text-sm text-[var(--text-muted)]">
                  Switch between the execution board and project insights derived from task lifecycle data.
                </p>
              </div>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  className={activeView === 'board' ? 'button-primary' : 'button-secondary'}
                  onClick={() => setActiveView('board')}
                >
                  Board
                </button>
                <button
                  type="button"
                  className={activeView === 'insights' ? 'button-primary' : 'button-secondary'}
                  onClick={() => setActiveView('insights')}
                >
                  Insights
                </button>
              </div>
            </div>

            {activeView === 'board' ? (
              <>
                <div className="flex flex-col gap-4 lg:flex-row lg:items-end lg:justify-between">
                  <div>
                    <div className="flex items-center gap-3">
                      <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">Task board</h2>
                      <LiveBadge status={realtimeStatus} />
                    </div>
                    <p className="text-sm text-[var(--text-muted)]">
                      Status changes update optimistically and roll back on failure. Other users' committed
                      changes appear here live.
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
                {!useProjectDetailTasks && tasksQuery.isLoading ? <SurfaceMessage message="Loading tasks..." /> : null}
                {!useProjectDetailTasks && tasksQuery.isError ? (
                  <SurfaceMessage message="Unable to load tasks." tone="error" />
                ) : null}

                {taskData && taskData.tasks.length === 0 ? (
                  <SurfaceMessage message="No tasks match the current filters." />
                ) : null}
                {taskData?.tasks.length && !canReorderBoard ? (
                  <SurfaceMessage message="Drag ordering is available only on the unfiltered board." />
                ) : null}

                {taskData?.tasks.length ? (
                  <>
                    <DndContext
                      sensors={sensors}
                      collisionDetection={closestCorners}
                      onDragEnd={handleDragEnd}
                    >
                    <div className="mt-6 grid gap-4 xl:grid-cols-3">
                      {groupedTasks.map((column) => (
                        <div
                          key={column.id}
                          className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-4"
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

                          <ColumnDroppable status={column.id} disabled={!canReorderBoard}>
                            <SortableContext
                              items={column.tasks.map((task) => task.id)}
                              strategy={verticalListSortingStrategy}
                            >
                          <div className="space-y-3">
                            {column.tasks.length ? (
                              column.tasks.map((task) => (
                                <SortableCard key={task.id} id={task.id} disabled={!canReorderBoard}>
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
                                </SortableCard>
                              ))
                            ) : (
                              <div className="rounded-[20px] border border-dashed border-[var(--border)] px-4 py-8 text-center text-sm text-[var(--text-muted)]">
                                No tasks in this column.
                              </div>
                            )}
                          </div>
                            </SortableContext>
                          </ColumnDroppable>
                        </div>
                      ))}
                    </div>
                    </DndContext>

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
                        disabled={
                          useProjectDetailTasks ||
                          !taskData ||
                          (taskData.meta.page * taskData.meta.limit) >= taskData.meta.total
                        }
                        onClick={() => setFilters((current) => ({ ...current, page: current.page + 1 }))}
                      >
                        Next
                      </button>
                    </div>
                  </>
                ) : null}
              </>
            ) : (
              <InsightsPanel
                insights={insightsQuery.data}
                isLoading={insightsQuery.isLoading}
                isError={insightsQuery.isError}
                window={insightsWindow}
                throughputMax={throughputMax}
                onWindowChange={setInsightsWindow}
              />
            )}
          </section>
        </>
      ) : null}

      {modalState && token && projectQuery.data && user ? (
        <TaskModal
          key={modalState.task?.id ?? 'create'}
          token={token}
          projectOwnerId={projectQuery.data.owner_id}
          currentUserId={user.id}
          currentUserName={user.name}
          openMode={modalState.mode}
          task={modalState.task}
          onClose={() => setModalState(null)}
          onSubmit={async (payload) => {
            const { descriptionChanged, ...taskPayload } = payload
            if (modalState.mode === 'create') {
              await createTask.mutateAsync(taskPayload)
              return
            }

            const editTask = modalState.task
            if (!editTask) return
            const { description, ...rest } = taskPayload
            await taskMutation.mutateAsync({ taskId: editTask.id, payload: rest })
            if (descriptionChanged) {
              await descriptionMutation.mutateAsync({ taskId: editTask.id, text: description })
            }
          }}
        />
      ) : null}
    </div>
  )
}

function LiveBadge({ status }: { status: 'connecting' | 'open' | 'closed' }) {
  const config = {
    open: { label: 'Live', dot: 'bg-emerald-400', text: 'text-emerald-300' },
    connecting: { label: 'Connecting', dot: 'bg-amber-400', text: 'text-amber-300' },
    closed: { label: 'Reconnecting', dot: 'bg-rose-400', text: 'text-rose-300' },
  }[status]

  return (
    <span
      className={`inline-flex items-center gap-2 rounded-full border border-[var(--border)] bg-[var(--panel)] px-3 py-1 text-xs font-medium ${config.text}`}
      role="status"
      aria-live="polite"
    >
      <span className={`h-2 w-2 rounded-full ${config.dot}`} aria-hidden="true" />
      {config.label}
    </span>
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

function InsightsPanel({
  insights,
  isLoading,
  isError,
  window,
  throughputMax,
  onWindowChange,
}: {
  insights: ProjectInsights | undefined
  isLoading: boolean
  isError: boolean
  window: '7d' | '30d' | '90d'
  throughputMax: number
  onWindowChange: (next: '7d' | '30d' | '90d') => void
}) {
  if (isLoading) {
    return <SurfaceMessage message="Loading project insights..." />
  }

  if (isError) {
    return <SurfaceMessage message="Unable to load project insights." tone="error" />
  }

  if (!insights) {
    return <SurfaceMessage message="No insight data available yet." />
  }

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-4 lg:flex-row lg:items-end lg:justify-between">
        <div>
          <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">Project insights</h2>
          <p className="text-sm text-[var(--text-muted)]">
            Throughput, workload, and recent activity powered by task lifecycle events.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          {(['7d', '30d', '90d'] as const).map((option) => (
            <button
              key={option}
              type="button"
              className={window === option ? 'button-primary' : 'button-secondary'}
              onClick={() => onWindowChange(option)}
            >
              {option}
            </button>
          ))}
        </div>
      </div>

      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <InsightCard label="Total tasks" value={String(insights.summary.total_tasks)} />
        <InsightCard label="Overdue tasks" value={String(insights.summary.overdue_tasks)} />
        <InsightCard label="Completed" value={String(insights.summary.completed_in_window)} note={`in ${window}`} />
        <InsightCard
          label="Avg cycle time"
          value={`${insights.summary.average_cycle_time_days.toFixed(1)}d`}
        />
      </div>

      <div className="grid gap-4 xl:grid-cols-[0.85fr_1.15fr]">
        <div className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-5">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="font-display text-xl font-semibold text-[var(--text-strong)]">Distribution</h3>
            <span className="text-sm text-[var(--text-muted)]">Current snapshot</span>
          </div>
          <div className="space-y-3">
            {Object.entries(insights.by_status).map(([status, count]) => (
              <MetricRow key={status} label={humanizeToken(status)} value={count} />
            ))}
          </div>
          <div className="mt-5 border-t border-[var(--border)] pt-4">
            <div className="mb-3 text-sm font-medium text-[var(--text-strong)]">Priority mix</div>
            <div className="space-y-3">
              {Object.entries(insights.by_priority).map(([priority, count]) => (
                <MetricRow key={priority} label={humanizeToken(priority)} value={count} />
              ))}
            </div>
          </div>
        </div>

        <div className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-5">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="font-display text-xl font-semibold text-[var(--text-strong)]">Completion trend</h3>
            <span className="text-sm text-[var(--text-muted)]">Tasks completed per day</span>
          </div>
          {insights.throughput.length ? (
            <div className="space-y-3">
              {insights.throughput.map((point) => (
                <div key={point.date} className="grid grid-cols-[96px_1fr_40px] items-center gap-3">
                  <span className="text-sm text-[var(--text-muted)]">{point.date}</span>
                  <div className="h-3 overflow-hidden rounded-full bg-white/5">
                    <div
                      className="h-full rounded-full bg-[var(--accent)]"
                      style={{ width: `${Math.max((point.completed / throughputMax) * 100, 8)}%` }}
                    />
                  </div>
                  <span className="text-sm text-[var(--text-strong)]">{point.completed}</span>
                </div>
              ))}
            </div>
          ) : (
            <SurfaceMessage message="No completed tasks in the selected window yet." />
          )}
        </div>
      </div>

      <div className="grid gap-4 xl:grid-cols-[0.9fr_1.1fr]">
        <div className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-5">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="font-display text-xl font-semibold text-[var(--text-strong)]">Assignee workload</h3>
            <span className="text-sm text-[var(--text-muted)]">Open distribution and overdue load</span>
          </div>
          <div className="space-y-3">
            {insights.workload_by_assignee.length ? (
              insights.workload_by_assignee.map((item) => (
                <div
                  key={`${item.assignee_id ?? 'unassigned'}-${item.name}`}
                  className="rounded-[20px] bg-[var(--surface)] px-4 py-4"
                >
                  <div className="flex items-center justify-between">
                    <span className="font-medium text-[var(--text-strong)]">{item.name}</span>
                    <span className="text-sm text-[var(--text-muted)]">{item.total} tasks</span>
                  </div>
                  <div className="mt-2 text-sm text-[var(--text-muted)]">Overdue: {item.overdue}</div>
                </div>
              ))
            ) : (
              <SurfaceMessage message="No assignee workload data yet." />
            )}
          </div>
        </div>

        <div className="rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-5">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="font-display text-xl font-semibold text-[var(--text-strong)]">Recent activity</h3>
            <span className="text-sm text-[var(--text-muted)]">Latest task events</span>
          </div>
          <div className="space-y-3">
            {insights.recent_activity.length ? (
              insights.recent_activity.map((item) => (
                <div key={item.id} className="rounded-[20px] bg-[var(--surface)] px-4 py-4">
                  <div className="flex items-center justify-between gap-3">
                    <div>
                      <div className="font-medium text-[var(--text-strong)]">{item.task_title}</div>
                      <div className="mt-1 text-sm text-[var(--text-muted)]">
                        {describeActivity(item.event_type, item.from_status, item.to_status)}
                      </div>
                    </div>
                    <div className="text-right text-xs text-[var(--text-muted)]">
                      <div>{item.actor_name}</div>
                      <div>{new Date(item.occurred_at).toLocaleString()}</div>
                    </div>
                  </div>
                </div>
              ))
            ) : (
              <SurfaceMessage message="No recent activity in this window." />
            )}
          </div>
        </div>
      </div>
    </div>
  )
}

function ColumnDroppable({
  status,
  disabled,
  children,
}: {
  status: string
  disabled: boolean
  children: ReactNode
}) {
  const { setNodeRef } = useDroppable({ id: `col:${status}`, disabled })
  return (
    <div ref={setNodeRef} className="min-h-[12px]">
      {children}
    </div>
  )
}

function SortableCard({ id, disabled, children }: { id: string; disabled: boolean; children: ReactNode }) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id, disabled })
  return (
    <article
      ref={setNodeRef}
      style={{
        transform: CSS.Transform.toString(transform),
        transition,
        opacity: isDragging ? 0.5 : undefined,
      }}
      {...attributes}
      {...listeners}
      className="rounded-[22px] border border-[var(--border)] bg-[var(--surface)] p-4 shadow-lg shadow-slate-950/5"
    >
      {children}
    </article>
  )
}

function InsightCard({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <div className="rounded-[22px] border border-[var(--border)] bg-[var(--panel)] px-4 py-4">
      <div className="text-sm text-[var(--text-muted)]">{label}</div>
      <div className="mt-2 font-display text-3xl text-[var(--text-strong)]">{value}</div>
      {note ? <div className="mt-1 text-xs text-[var(--text-muted)]">{note}</div> : null}
    </div>
  )
}

function MetricRow({ label, value }: { label: string; value: number }) {
  return (
    <div className="flex items-center justify-between rounded-[18px] bg-[var(--surface)] px-4 py-3 text-sm">
      <span className="text-[var(--text-strong)]">{label}</span>
      <span className="text-[var(--text-muted)]">{value}</span>
    </div>
  )
}

function describeActivity(eventType: string, fromStatus: string | null, toStatus: string | null) {
  switch (eventType) {
    case 'task_created':
      return `Created with status ${humanizeToken(toStatus ?? 'todo')}`
    case 'task_status_changed':
      return `Moved from ${humanizeToken(fromStatus ?? 'todo')} to ${humanizeToken(toStatus ?? 'todo')}`
    case 'task_assignee_changed':
      return 'Assignee changed'
    case 'task_deleted':
      return 'Task deleted'
    default:
      return 'Task updated'
  }
}

function humanizeToken(value: string) {
  return value
    .split('_')
    .map((part) => part.charAt(0).toUpperCase() + part.slice(1))
    .join(' ')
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
