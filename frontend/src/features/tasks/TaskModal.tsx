import { useQuery } from '@tanstack/react-query'
import { type FormEvent, useState } from 'react'

import { Modal } from '../../components/Modal'
import { api } from '../../lib/api'
import type { Task } from '../../lib/types'

type TaskModalProps = {
  token: string
  projectOwnerId: string
  currentUserId: string
  openMode: 'create' | 'edit'
  task?: Task
  onClose: () => void
  onSubmit: (payload: {
    title: string
    description: string
    descriptionChanged: boolean
    priority: string
    assignee_id?: string
    due_date?: string
    status?: string
  }) => Promise<void>
}

export function TaskModal({
  token,
  projectOwnerId,
  currentUserId,
  openMode,
  task,
  onClose,
  onSubmit,
}: TaskModalProps) {
  const [title, setTitle] = useState(task?.title ?? '')
  const [descriptionDraft, setDescriptionDraft] = useState<string | null>(null)
  const [priority, setPriority] = useState<'low' | 'medium' | 'high'>(task?.priority ?? 'medium')
  const [status, setStatus] = useState<'todo' | 'in_progress' | 'done'>(task?.status ?? 'todo')
  const [dueDate, setDueDate] = useState(task?.due_date ?? '')
  const [assigneeQuery, setAssigneeQuery] = useState('')
  const [assigneeId, setAssigneeId] = useState(task?.assignee_id ?? '')
  const [serverError, setServerError] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)

  const isOwner = projectOwnerId === currentUserId

  const descriptionQuery = useQuery({
    queryKey: ['task-description', task?.id],
    queryFn: () => api.getDescription(token, task!.id),
    enabled: openMode === 'edit' && Boolean(task?.id),
  })

  const userSearch = useQuery({
    queryKey: ['user-search', assigneeQuery],
    queryFn: () => api.searchUsers(token, assigneeQuery),
    enabled: assigneeQuery.trim().length >= 2,
  })

  const descriptionBase = descriptionQuery.data?.text ?? task?.description ?? ''
  const description = descriptionDraft ?? descriptionBase
  const isLoadingDescription = openMode === 'edit' && descriptionQuery.isLoading
  const submitLabel = isSubmitting
    ? 'Saving...'
    : isLoadingDescription
      ? 'Loading...'
      : openMode === 'create'
        ? 'Create task'
        : 'Save changes'

  async function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (isLoadingDescription) return

    setServerError(null)
    setIsSubmitting(true)
    try {
      await onSubmit({
        title,
        description,
        descriptionChanged: description !== descriptionBase,
        priority,
        status,
        due_date: dueDate || undefined,
        assignee_id: assigneeId || undefined,
      })
    } catch (error) {
      setServerError(error instanceof Error ? error.message : 'Unable to save task.')
      setIsSubmitting(false)
      return
    }

    setIsSubmitting(false)
    onClose()
  }

  return (
    <Modal title={openMode === 'create' ? 'Create task' : 'Edit task'} onClose={onClose}>
      <form className="space-y-4" onSubmit={handleSubmit}>
        <label className="block">
          <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Title</span>
          <input className="input" value={title} onChange={(event) => setTitle(event.target.value)} />
        </label>
        <label className="block">
          <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Description</span>
          <textarea
            className="input min-h-28 resize-none"
            value={description}
            onChange={(event) => {
              setDescriptionDraft(event.target.value)
            }}
          />
        </label>
        {isLoadingDescription ? (
          <div className="text-sm text-[var(--text-muted)]">Loading latest description...</div>
        ) : null}
        {openMode === 'edit' && descriptionQuery.isError ? (
          <div className="rounded-2xl border border-amber-300/30 bg-amber-500/10 px-4 py-3 text-sm text-amber-100">
            Could not load the latest description. Saving will use the current card text.
          </div>
        ) : null}

        <div className="grid gap-4 sm:grid-cols-2">
          <label className="block">
            <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Priority</span>
            <select
              className="input"
              value={priority}
              onChange={(event) => setPriority(event.target.value as 'low' | 'medium' | 'high')}
            >
              <option value="low">Low</option>
              <option value="medium">Medium</option>
              <option value="high">High</option>
            </select>
          </label>
          <label className="block">
            <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Status</span>
            <select
              className="input"
              value={status}
              onChange={(event) => setStatus(event.target.value as 'todo' | 'in_progress' | 'done')}
              disabled={!isOwner && openMode === 'edit'}
            >
              <option value="todo">To do</option>
              <option value="in_progress">In progress</option>
              <option value="done">Done</option>
            </select>
          </label>
        </div>

        <div className="grid gap-4 sm:grid-cols-2">
          <label className="block">
            <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Due date</span>
            <input
              className="input"
              type="date"
              value={dueDate}
              onChange={(event) => setDueDate(event.target.value)}
              disabled={!isOwner && openMode === 'edit'}
            />
          </label>
          <label className="block">
            <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Assignee search</span>
            <input
              className="input"
              placeholder="Search by name or email"
              value={assigneeQuery}
              onChange={(event) => setAssigneeQuery(event.target.value)}
              disabled={!isOwner && openMode === 'edit'}
            />
          </label>
        </div>

        {isOwner ? (
          <div className="rounded-[20px] border border-[var(--border)] bg-[var(--panel)] p-3">
            <div className="mb-2 text-sm font-medium text-[var(--text-strong)]">Assignee</div>
            <div className="flex flex-wrap gap-2">
              <button
                type="button"
                className={`rounded-full px-3 py-1.5 text-sm ${
                  assigneeId === '' ? 'bg-[var(--accent)] text-white' : 'bg-white/5 text-[var(--text-muted)]'
                }`}
                onClick={() => setAssigneeId('')}
              >
                Unassigned
              </button>
              {userSearch.data?.users.map((user) => (
                <button
                  key={user.id}
                  type="button"
                  className={`rounded-full px-3 py-1.5 text-sm ${
                    assigneeId === user.id
                      ? 'bg-[var(--accent)] text-white'
                      : 'bg-white/5 text-[var(--text-muted)]'
                  }`}
                  onClick={() => setAssigneeId(user.id)}
                >
                  {user.name}
                </button>
              ))}
            </div>
            {userSearch.isFetching ? (
              <div className="mt-2 text-sm text-[var(--text-muted)]">Searching users...</div>
            ) : null}
          </div>
        ) : null}

        {serverError ? (
          <div className="rounded-2xl border border-rose-300/30 bg-rose-500/10 px-4 py-3 text-sm text-rose-200">
            {serverError}
          </div>
        ) : null}

        <div className="flex justify-end gap-3">
          <button type="button" className="button-secondary" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="button-primary" disabled={isSubmitting || isLoadingDescription}>
            {submitLabel}
          </button>
        </div>
      </form>
    </Modal>
  )
}
