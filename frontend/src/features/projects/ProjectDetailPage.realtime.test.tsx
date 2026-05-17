import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { SessionProvider } from '../auth/session'
import { ProjectDetailPage } from './ProjectDetailPage'
import type { Task } from '../../lib/types'

let sockets: FakeWS[] = []

class FakeWS {
  url: string
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  sent: string[] = []

  constructor(url: string) {
    this.url = url
    sockets.push(this)
  }

  send(data: string) {
    this.sent.push(data)
  }

  close() {
    this.onclose?.()
  }
}

function makeTask(id: string, title: string, status: Task['status'] = 'todo'): Task {
  return {
    id,
    title,
    description: `${title} description`,
    status,
    priority: 'medium',
    project_id: 'proj-1',
    assignee_id: null,
    created_by: 'user-1',
    rank: id,
    due_date: null,
    created_at: '2026-05-16T00:00:00Z',
    updated_at: '2026-05-16T00:00:00Z',
  }
}

let tasks: Task[] = []
let descriptionText = 'Fresh document body'

function jsonResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json' },
  })
}

function installFetch() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = String(input)
      if (url.includes('/projects/proj-1/events')) {
        return jsonResponse({ events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 0 } })
      }
      if (url.includes('/tasks/t-1/description')) {
        return jsonResponse({ text: descriptionText, version: 1, updated_at: '2026-05-16T00:00:00Z' })
      }
      if (url.includes('/projects/proj-1/tasks')) {
        return jsonResponse({ tasks, meta: { page: 1, limit: 30, total: tasks.length } })
      }
      if (url.includes('/projects/proj-1/stats')) {
        return jsonResponse({ by_status: { todo: tasks.length, in_progress: 0, done: 0 }, by_assignee: [] })
      }
      if (url.includes('/projects/proj-1/insights')) {
        return jsonResponse({
          summary: { total_tasks: tasks.length, overdue_tasks: 0, completed_in_window: 0, average_cycle_time_days: 0 },
          by_status: {},
          by_priority: {},
          workload_by_assignee: [],
          throughput: [],
          recent_activity: [],
        })
      }
      if (url.match(/\/projects\/proj-1$/)) {
        return jsonResponse({
          id: 'proj-1',
          name: 'Realtime Project',
          description: 'live',
          owner_id: 'user-1',
          created_at: '2026-05-16T00:00:00Z',
          tasks,
        })
      }
      return new Response('not found', { status: 404 })
    }),
  )
}

function renderBoard() {
  localStorage.setItem(
    'taskflow.session',
    JSON.stringify({ token: 'tok', user: { id: 'user-1', name: 'Owner', email: 'o@example.com' } }),
  )
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={client}>
      <SessionProvider>
        <MemoryRouter initialEntries={['/projects/proj-1']}>
          <Routes>
            <Route path="/projects/:projectId" element={<ProjectDetailPage />} />
          </Routes>
        </MemoryRouter>
      </SessionProvider>
    </QueryClientProvider>,
  )
}

function emitEvent(socket: FakeWS, env: Record<string, unknown>) {
  socket.onmessage?.({ data: JSON.stringify({ v: 1, type: 'event', project_id: 'proj-1', event: env }) })
}

describe('ProjectDetailPage realtime board', () => {
  beforeEach(() => {
    sockets = []
    tasks = [makeTask('t-1', 'Original task')]
    descriptionText = 'Fresh document body'
    localStorage.clear()
    installFetch()
    vi.stubGlobal('WebSocket', FakeWS as unknown as typeof WebSocket)
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('shows another user\'s committed task creation without a manual refresh', async () => {
    renderBoard()
    expect(await screen.findByText('Original task')).toBeInTheDocument()

    await waitFor(() => expect(sockets.length).toBe(1))
    const socket = sockets[0]
    socket.onopen?.()
    expect(JSON.parse(socket.sent[0])).toEqual({ v: 1, type: 'subscribe', project_id: 'proj-1' })

    // Another client committed a new task; the server state now includes it.
    tasks = [...tasks, makeTask('t-2', 'Teammate task')]
    emitEvent(socket, {
      event_id: 'e-1',
      aggregate_type: 'project',
      aggregate_id: 'proj-1',
      event_type: 'task.created',
      sequence: 1,
      payload: { task_id: 't-2' },
    })

    expect(await screen.findByText('Teammate task')).toBeInTheDocument()
  })

  it('removes a card when a task.deleted event arrives and ignores duplicates', async () => {
    renderBoard()
    expect(await screen.findByText('Original task')).toBeInTheDocument()
    await waitFor(() => expect(sockets.length).toBe(1))
    const socket = sockets[0]
    socket.onopen?.()

    tasks = []
    const deleted = {
      event_id: 'e-9',
      aggregate_type: 'project',
      aggregate_id: 'proj-1',
      event_type: 'task.deleted',
      sequence: 1,
      payload: { task_id: 't-1' },
    }
    emitEvent(socket, deleted)
    emitEvent(socket, deleted) // duplicate event_id must be ignored

    await waitFor(() => expect(screen.queryByText('Original task')).not.toBeInTheDocument())
  })

  it('marks drag ordering unavailable when the board is filtered', async () => {
    renderBoard()
    expect(await screen.findByText('Original task')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Filter by status'), { target: { value: 'done' } })

    expect(
      await screen.findByText('Drag ordering is available only on the unfiltered board.'),
    ).toBeInTheDocument()
  })

  it('opens the collaborative editor and subscribes to the task document on edit', async () => {
    renderBoard()
    expect(await screen.findByText('Original task')).toBeInTheDocument()
    await waitFor(() => expect(sockets.length).toBe(1))

    fireEvent.click(screen.getByRole('button', { name: 'Edit' }))

    // The Phase 18 editor mounts and opens its own document subscription
    // over the shared collab socket (description is no longer fetched
    // into a textarea via REST).
    expect(await screen.findByTestId('collab-editor')).toBeInTheDocument()
    await waitFor(() => expect(sockets.length).toBe(2))
    const docSocket = sockets[1]
    docSocket.onopen?.()
    await waitFor(() => {
      const subscribed = docSocket.sent
        .map((s) => JSON.parse(s))
        .some((f) => f.type === 'doc.subscribe' && f.task_id === 't-1')
      expect(subscribed).toBe(true)
    })
  })
})
