import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router-dom'

import { Modal } from '../../components/Modal'
import { api } from '../../lib/api'
import { useSession } from '../auth/session'

export function ProjectsPage() {
  const { token } = useSession()
  const queryClient = useQueryClient()
  const [page, setPage] = useState(1)
  const [showCreate, setShowCreate] = useState(false)
  const [form, setForm] = useState({ name: '', description: '' })

  const projectsQuery = useQuery({
    queryKey: ['projects', page],
    queryFn: () => api.listProjects(token!, page),
  })

  const createProject = useMutation({
    mutationFn: () => api.createProject(token!, form),
    onSuccess: async () => {
      setForm({ name: '', description: '' })
      setShowCreate(false)
      await queryClient.invalidateQueries({ queryKey: ['projects'] })
    },
  })

  return (
    <div className="space-y-6">
      <section className="grid gap-4 lg:grid-cols-[1.2fr_0.8fr]">
        <div className="rounded-[28px] border border-[var(--border)] bg-[var(--surface)] p-6 shadow-lg shadow-slate-950/5">
          <p className="mb-3 text-sm uppercase tracking-[0.2em] text-[var(--text-muted)]">Project workspace</p>
          <h1 className="font-display text-4xl font-semibold text-[var(--text-strong)]">
            Active projects with clear ownership.
          </h1>
          <p className="mt-4 max-w-2xl text-base leading-7 text-[var(--text-muted)]">
            This view favors clarity over noise. Every project is accessible because you own it or
            have work assigned inside it. Open a project to manage tasks, filters, assignees, and
            execution health.
          </p>
        </div>
        <div className="rounded-[28px] border border-[var(--border)] bg-[var(--panel)] p-6">
          <div className="text-sm uppercase tracking-[0.2em] text-[var(--text-muted)]">Actions</div>
          <h2 className="mt-2 font-display text-2xl font-semibold text-[var(--text-strong)]">
            Start a new project
          </h2>
          <p className="mt-3 text-sm leading-6 text-[var(--text-muted)]">
            Keep the first version lean: a strong project shell, clear ownership, and a task board
            that supports real execution.
          </p>
          <button type="button" className="button-primary mt-6" onClick={() => setShowCreate(true)}>
            Create project
          </button>
        </div>
      </section>

      <section className="rounded-[28px] border border-[var(--border)] bg-[var(--surface)] p-6 shadow-lg shadow-slate-950/5">
        <div className="mb-5 flex items-center justify-between gap-3">
          <div>
            <h2 className="font-display text-2xl font-semibold text-[var(--text-strong)]">Accessible projects</h2>
            <p className="text-sm text-[var(--text-muted)]">
              Loading, empty, and failure states are explicit so the system never goes silent.
            </p>
          </div>
          {projectsQuery.data ? (
            <div className="rounded-full bg-[var(--accent-soft)] px-3 py-1.5 text-sm text-[var(--text-strong)]">
              {projectsQuery.data.meta.total} total
            </div>
          ) : null}
        </div>

        {projectsQuery.isLoading ? <PanelMessage message="Loading projects..." /> : null}
        {projectsQuery.isError ? (
          <PanelMessage message="Unable to load projects right now." tone="error" />
        ) : null}
        {projectsQuery.data && projectsQuery.data.projects.length === 0 ? (
          <PanelMessage message="No projects yet. Create one to start assigning work." />
        ) : null}

        {projectsQuery.data?.projects.length ? (
          <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
            {projectsQuery.data.projects.map((project) => (
              <Link
                key={project.id}
                to={`/projects/${project.id}`}
                className="group rounded-[24px] border border-[var(--border)] bg-[var(--panel)] p-5 transition hover:-translate-y-0.5 hover:border-[var(--accent)]"
              >
                <div className="text-xs uppercase tracking-[0.2em] text-[var(--text-muted)]">Project</div>
                <h3 className="mt-2 font-display text-xl font-semibold text-[var(--text-strong)]">
                  {project.name}
                </h3>
                <p className="mt-3 min-h-16 text-sm leading-6 text-[var(--text-muted)]">
                  {project.description || 'No description yet. Open the project to start structuring work.'}
                </p>
                <div className="mt-4 text-sm text-[var(--text-strong)] transition group-hover:text-[var(--accent)]">
                  Open workspace
                </div>
              </Link>
            ))}
          </div>
        ) : null}

        {projectsQuery.data ? (
          <div className="mt-5 flex items-center justify-end gap-3">
            <button
              type="button"
              className="button-secondary"
              disabled={page === 1}
              onClick={() => setPage((current) => Math.max(1, current - 1))}
            >
              Previous
            </button>
            <span className="text-sm text-[var(--text-muted)]">Page {page}</span>
            <button
              type="button"
              className="button-secondary"
              disabled={page * projectsQuery.data.meta.limit >= projectsQuery.data.meta.total}
              onClick={() => setPage((current) => current + 1)}
            >
              Next
            </button>
          </div>
        ) : null}
      </section>

      {showCreate ? (
        <Modal title="Create project" onClose={() => setShowCreate(false)}>
          <form
            className="space-y-4"
            onSubmit={(event) => {
              event.preventDefault()
              createProject.mutate()
            }}
          >
            <label className="block">
              <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Name</span>
              <input
                className="input"
                value={form.name}
                onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
              />
            </label>
            <label className="block">
              <span className="mb-2 block text-sm font-medium text-[var(--text-strong)]">Description</span>
              <textarea
                className="input min-h-28 resize-none"
                value={form.description}
                onChange={(event) =>
                  setForm((current) => ({ ...current, description: event.target.value }))
                }
              />
            </label>
            {createProject.isError ? (
              <PanelMessage message="Unable to create project." tone="error" />
            ) : null}
            <div className="flex justify-end gap-3">
              <button type="button" className="button-secondary" onClick={() => setShowCreate(false)}>
                Cancel
              </button>
              <button type="submit" className="button-primary" disabled={createProject.isPending}>
                {createProject.isPending ? 'Creating...' : 'Create project'}
              </button>
            </div>
          </form>
        </Modal>
      ) : null}
    </div>
  )
}

function PanelMessage({
  message,
  tone = 'neutral',
}: {
  message: string
  tone?: 'neutral' | 'error'
}) {
  return (
    <div
      className={`rounded-[24px] border px-4 py-4 text-sm ${
        tone === 'error'
          ? 'border-rose-300/30 bg-rose-500/10 text-rose-200'
          : 'border-[var(--border)] bg-[var(--panel)] text-[var(--text-muted)]'
      }`}
    >
      {message}
    </div>
  )
}
