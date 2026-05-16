import { beforeEach, describe, expect, it, vi } from 'vitest'

import { ProjectRealtime, type WebSocketLike } from './realtime'

class FakeSocket implements WebSocketLike {
  static instances: FakeSocket[] = []
  url: string
  sent: string[] = []
  closed = false
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null

  constructor(url: string) {
    this.url = url
    FakeSocket.instances.push(this)
  }

  send(data: string) {
    this.sent.push(data)
  }

  close() {
    this.closed = true
    this.onclose?.()
  }

  open() {
    this.onopen?.()
  }

  emit(message: unknown) {
    this.onmessage?.({ data: JSON.stringify(message) })
  }
}

function eventFrame(env: Record<string, unknown>) {
  return { v: 1, type: 'event', project_id: env.aggregate_id, event: env }
}

const baseEnvelope = {
  event_id: 'evt-1',
  aggregate_type: 'project',
  aggregate_id: 'proj-1',
  event_type: 'task.created',
  sequence: 1,
  payload: { task_id: 't-1' },
}

function emptyCatchup() {
  return vi.fn(async () =>
    new Response(JSON.stringify({ events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 0 } }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
}

describe('ProjectRealtime', () => {
  beforeEach(() => {
    FakeSocket.instances = []
  })

  it('connects with the token, subscribes on open, and delivers deduped events', async () => {
    const onEvent = vi.fn()
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 'tok-123',
      socketFactory: (url) => new FakeSocket(url),
      fetcher: emptyCatchup(),
      onEvent,
      onResync: vi.fn(),
    })

    rt.start()
    const socket = FakeSocket.instances[0]
    expect(socket.url).toContain('/ws?token=tok-123')

    socket.open()
    expect(socket.sent).toHaveLength(1)
    expect(JSON.parse(socket.sent[0])).toEqual({ v: 1, type: 'subscribe', project_id: 'proj-1' })

    socket.emit(eventFrame(baseEnvelope))
    socket.emit(eventFrame(baseEnvelope)) // duplicate event_id

    expect(onEvent).toHaveBeenCalledTimes(1)
    expect(onEvent.mock.calls[0][0]).toMatchObject({ event_id: 'evt-1', event_type: 'task.created' })
    expect(rt.lastSequence).toBe(1)

    rt.stop()
    expect(socket.closed).toBe(true)
  })

  it('adopts the current tip as baseline on first connect without resyncing', async () => {
    const onResync = vi.fn()
    const fetcher = vi.fn(async () =>
      new Response(JSON.stringify({ events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 5 } }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 't',
      socketFactory: (url) => new FakeSocket(url),
      fetcher,
      onEvent: vi.fn(),
      onResync,
    })

    rt.start()
    const socket = FakeSocket.instances[0]
    socket.open()
    await vi.waitFor(() => expect(rt.lastSequence).toBe(5))
    expect(fetcher).toHaveBeenCalledTimes(1)
    expect(onResync).not.toHaveBeenCalled()

    socket.emit(eventFrame({ ...baseEnvelope, event_id: 'old', sequence: 4 })) // already covered
    socket.emit(eventFrame({ ...baseEnvelope, event_id: 'new', sequence: 6 }))
    // only the post-baseline event is delivered
    expect(rt.lastSequence).toBe(6)
  })

  it('forces a snapshot resync when first-connect catch-up returns events', async () => {
    const onEvent = vi.fn()
    const onResync = vi.fn()
    const fetcher = vi.fn(async () =>
      new Response(
        JSON.stringify({
          events: [{ id: 'r1', sequence: 1, event_type: 'task.created', payload: { task_id: 't-1' } }],
          meta: { after: 0, limit: 100, count: 1, latest_sequence: 1 },
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    )
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 't',
      socketFactory: (url) => new FakeSocket(url),
      fetcher,
      onEvent,
      onResync,
    })

    rt.start()
    FakeSocket.instances[0].open()

    await vi.waitFor(() => expect(onResync).toHaveBeenCalledTimes(1))
    expect(onEvent).not.toHaveBeenCalled()
    expect(rt.lastSequence).toBe(1)
  })

  it('detects a live sequence gap and catches up before applying later events', async () => {
    const onEvent = vi.fn()
    const responses = [
      { events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 2 } },
      {
        events: [
          { id: 'r3', sequence: 3, event_type: 'task.updated', payload: { task_id: 't' } },
          { id: 'r4', sequence: 4, event_type: 'task.deleted', payload: { task_id: 't' } },
        ],
        meta: { after: 2, limit: 100, count: 2, latest_sequence: 4 },
      },
    ]
    const fetcher = vi.fn(async () => {
      const body = responses.shift()!
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 't',
      socketFactory: (url) => new FakeSocket(url),
      fetcher,
      onEvent,
      onResync: vi.fn(),
    })

    rt.start()
    const socket = FakeSocket.instances[0]
    socket.open()
    await vi.waitFor(() => expect(rt.lastSequence).toBe(2))

    socket.emit(eventFrame({ ...baseEnvelope, event_id: 'gap', event_type: 'task.deleted', sequence: 4 }))

    await vi.waitFor(() => expect(rt.lastSequence).toBe(4))
    expect(onEvent.mock.calls.map((c) => c[0].event_id)).toEqual(['r3', 'r4'])
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('replays contiguous missed events after reconnect', async () => {
    const onEvent = vi.fn()
    const onResync = vi.fn()
    const responses = [
      { events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 2 } },
      {
        events: [
          { id: 'r3', sequence: 3, event_type: 'task.updated', payload: { task_id: 't' } },
          { id: 'r4', sequence: 4, event_type: 'task.deleted', payload: { task_id: 't' } },
        ],
        meta: { after: 2, limit: 100, count: 2, latest_sequence: 4 },
      },
    ]
    const fetcher = vi.fn(async () => {
      const body = responses.shift()!
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 't',
      socketFactory: (url) => new FakeSocket(url),
      fetcher,
      onEvent,
      onResync,
      schedule: (fn) => {
        fn()
        return 0 as unknown as ReturnType<typeof setTimeout>
      },
    })

    rt.start()
    FakeSocket.instances[0].open()
    await vi.waitFor(() => expect(rt.lastSequence).toBe(2))

    FakeSocket.instances[0].close() // triggers immediate reconnect via injected schedule
    const reconnected = FakeSocket.instances[1]
    expect(reconnected).toBeTruthy()
    reconnected.open()

    await vi.waitFor(() => expect(rt.lastSequence).toBe(4))
    expect(onEvent).toHaveBeenCalledTimes(2)
    expect(onEvent.mock.calls.map((c) => c[0].event_type)).toEqual(['task.updated', 'task.deleted'])
    expect(onResync).not.toHaveBeenCalled()
  })

  it('falls back to snapshot resync when missed events are not contiguous', async () => {
    const onResync = vi.fn()
    const responses = [
      { events: [], meta: { after: 0, limit: 100, count: 0, latest_sequence: 2 } },
      {
        events: [{ id: 'r9', sequence: 9, event_type: 'task.created', payload: {} }],
        meta: { after: 2, limit: 100, count: 1, latest_sequence: 12 },
      },
    ]
    const fetcher = vi.fn(async () => {
      const body = responses.shift()!
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    })
    const rt = new ProjectRealtime({
      projectId: 'proj-1',
      token: 't',
      socketFactory: (url) => new FakeSocket(url),
      fetcher,
      onEvent: vi.fn(),
      onResync,
      schedule: (fn) => {
        fn()
        return 0 as unknown as ReturnType<typeof setTimeout>
      },
    })

    rt.start()
    FakeSocket.instances[0].open()
    await vi.waitFor(() => expect(rt.lastSequence).toBe(2))

    FakeSocket.instances[0].close()
    FakeSocket.instances[1].open()

    await vi.waitFor(() => expect(onResync).toHaveBeenCalledTimes(1))
    expect(rt.lastSequence).toBe(12)
  })
})
