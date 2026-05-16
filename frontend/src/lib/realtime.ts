// Realtime project stream client. Connects to the collaboration gateway
// over WebSocket, subscribes to one project, and surfaces deduped,
// in-order domain events. On reconnect it catches up via the durable
// events API and decides between replay (contiguous) and a snapshot
// fallback (sequence gap). It is framework-free so it can be unit-tested
// with injected socket/fetch seams.

export type ProjectEventEnvelope = {
  event_id: string
  aggregate_type: string
  aggregate_id: string
  event_type: string
  sequence?: number | null
  payload: unknown
}

export interface WebSocketLike {
  send(data: string): void
  close(): void
  onopen: (() => void) | null
  onmessage: ((ev: { data: string }) => void) | null
  onclose: (() => void) | null
  onerror: (() => void) | null
}

type ScheduleHandle = ReturnType<typeof setTimeout>

export type RealtimeOptions = {
  projectId: string
  token: string
  onEvent: (envelope: ProjectEventEnvelope) => void
  /** Called when missed events cannot be replayed and the board must be refetched. */
  onResync: () => void
  onStatus?: (status: 'connecting' | 'open' | 'closed') => void
  socketFactory?: (url: string) => WebSocketLike
  fetcher?: typeof fetch
  /** Base ws(s) URL without query; defaults to same-origin /ws. */
  url?: string
  backoff?: (attempt: number) => number
  schedule?: (fn: () => void, ms: number) => ScheduleHandle
  unschedule?: (handle: ScheduleHandle) => void
}

type EventsResponse = {
  events: Array<{ id: string; sequence: number; event_type: string; payload: unknown }>
  meta: { after: number; limit: number; count: number; latest_sequence: number }
}

const SEEN_CAP = 2000

function defaultWsBase(): string {
  if (typeof window === 'undefined') return 'ws://localhost/ws'
  const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws'
  return `${scheme}://${window.location.host}/ws`
}

export class ProjectRealtime {
  private opts: RealtimeOptions
  private socket: WebSocketLike | null = null
  private stopped = false
  private synced = false
  private attempt = 0
  private reconnectHandle: ScheduleHandle | null = null
  private catchUpInFlight: Promise<void> | null = null
  private seen = new Set<string>()
  private seenOrder: string[] = []
  private lastSeq = 0

  constructor(opts: RealtimeOptions) {
    this.opts = opts
  }

  get lastSequence(): number {
    return this.lastSeq
  }

  start(): void {
    this.stopped = false
    this.connect()
  }

  stop(): void {
    this.stopped = true
    if (this.reconnectHandle !== null) {
      this.unschedule(this.reconnectHandle)
      this.reconnectHandle = null
    }
    this.socket?.close()
    this.socket = null
  }

  private connect(): void {
    const base = this.opts.url ?? defaultWsBase()
    const url = `${base}?token=${encodeURIComponent(this.opts.token)}`
    const factory = this.opts.socketFactory ?? ((u: string) => new WebSocket(u) as unknown as WebSocketLike)

    this.opts.onStatus?.('connecting')
    const socket = factory(url)
    this.socket = socket

    socket.onopen = () => {
      this.attempt = 0
      this.opts.onStatus?.('open')
      socket.send(JSON.stringify({ v: 1, type: 'subscribe', project_id: this.opts.projectId }))
      this.requestCatchUp()
    }

    socket.onmessage = (ev) => {
      this.handleFrame(ev.data)
    }

    socket.onclose = () => {
      this.opts.onStatus?.('closed')
      this.socket = null
      if (!this.stopped) {
        this.scheduleReconnect()
      }
    }

    socket.onerror = () => {
      // Surfaced via the subsequent close handler.
    }
  }

  private scheduleReconnect(): void {
    const delay = (this.opts.backoff ?? defaultBackoff)(this.attempt)
    this.attempt += 1
    const schedule = this.opts.schedule ?? ((fn, ms) => setTimeout(fn, ms))
    this.reconnectHandle = schedule(() => {
      this.reconnectHandle = null
      if (!this.stopped) this.connect()
    }, delay)
  }

  private unschedule(handle: ScheduleHandle): void {
    const cancel = this.opts.unschedule ?? ((h: ScheduleHandle) => clearTimeout(h))
    cancel(handle)
  }

  private handleFrame(raw: string): void {
    let frame: { type?: string; event?: ProjectEventEnvelope; code?: string }
    try {
      frame = JSON.parse(raw)
    } catch {
      return
    }

    if (frame.type === 'event' && frame.event) {
      this.applyEnvelope(frame.event)
      return
    }
    if (frame.type === 'error' && frame.code === 'resync_required') {
      this.opts.onResync()
    }
  }

  private applyEnvelope(envelope: ProjectEventEnvelope): void {
    if (!envelope.event_id || envelope.aggregate_id !== this.opts.projectId) return
    if (this.seen.has(envelope.event_id)) return

    const seq = envelope.sequence ?? null
    if (seq !== null && seq <= this.lastSeq) return
    if (seq !== null && this.synced && seq > this.lastSeq + 1) {
      this.requestCatchUp()
      return
    }

    this.remember(envelope.event_id)
    if (seq !== null && seq > this.lastSeq) {
      this.lastSeq = seq
    }
    this.opts.onEvent(envelope)
  }

  private remember(eventId: string): void {
    this.seen.add(eventId)
    this.seenOrder.push(eventId)
    if (this.seenOrder.length > SEEN_CAP) {
      const evicted = this.seenOrder.shift()
      if (evicted) this.seen.delete(evicted)
    }
  }

  private requestCatchUp(): void {
    if (this.catchUpInFlight) return
    this.catchUpInFlight = this.catchUp().finally(() => {
      this.catchUpInFlight = null
    })
  }

  private async catchUp(): Promise<void> {
    const fetcher = this.opts.fetcher ?? fetch
    let body: EventsResponse
    try {
      const res = await fetcher(`/api/projects/${this.opts.projectId}/events?after=${this.lastSeq}`, {
        headers: { Authorization: `Bearer ${this.opts.token}` },
      })
      if (!res.ok) return
      body = (await res.json()) as EventsResponse
    } catch {
      return
    }

    const events = body.events ?? []
    const latest = body.meta?.latest_sequence ?? 0

    // First connection can race with the initial REST snapshot. If the
    // event stream returns rows, at least one committed change may not be
    // represented in the rendered snapshot, so force one authoritative
    // refetch instead of silently advancing the sequence cursor.
    if (!this.synced) {
      this.synced = true
      if (events.length > 0) {
        if (latest > this.lastSeq) this.lastSeq = latest
        this.opts.onResync()
        return
      }
      if (latest > this.lastSeq) this.lastSeq = latest
      return
    }

    if (latest <= this.lastSeq) return

    const contiguous = events.length > 0 && events[0].sequence === this.lastSeq + 1
    if (!contiguous) {
      this.lastSeq = latest
      this.opts.onResync()
      return
    }

    for (const item of events) {
      this.applyEnvelope({
        event_id: item.id,
        aggregate_type: 'project',
        aggregate_id: this.opts.projectId,
        event_type: item.event_type,
        sequence: item.sequence,
        payload: item.payload,
      })
    }

    // The replay page did not reach the tip (older than retained window or
    // beyond the page limit): fall back to a snapshot for the remainder.
    if (this.lastSeq < latest) {
      this.lastSeq = latest
      this.opts.onResync()
    }
  }
}

function defaultBackoff(attempt: number): number {
  return Math.min(1000 * 2 ** attempt, 15000)
}
