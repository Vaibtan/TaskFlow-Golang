// Collaborative task-description document client. Multiplexes a Yjs
// document over the shared collab WebSocket envelope (decisions #59/#60):
// it subscribes per task, hydrates a Y.Doc from the server's snapshot/
// replay, streams local CRDT updates with per-message ACKs (#31), applies
// remote updates, relays ephemeral presence (#14), and reconnects with
// replay/snapshot fallback (#10). Framework-free for unit testing behind
// an injected socket seam, mirroring ProjectRealtime.

import * as Y from 'yjs'

export interface WebSocketLike {
  send(data: string): void
  close(): void
  onopen: (() => void) | null
  onmessage: ((ev: { data: string }) => void) | null
  onclose: (() => void) | null
  onerror: (() => void) | null
}

type ScheduleHandle = ReturnType<typeof setTimeout>

export type CollabDocStatus = 'connecting' | 'open' | 'closed'

export type CollabDocOptions = {
  taskId: string
  token: string
  doc: Y.Doc
  /** Y.Text field name inside the doc. Defaults to 'content'. */
  field?: string
  onStatus?: (status: CollabDocStatus) => void
  onSynced?: () => void
  onPresence?: (origin: string, presence: unknown | null) => void
  socketFactory?: (url: string) => WebSocketLike
  url?: string
  backoff?: (attempt: number) => number
  schedule?: (fn: () => void, ms: number) => ScheduleHandle
  unschedule?: (handle: ScheduleHandle) => void
}

function defaultWsBase(): string {
  if (typeof window === 'undefined') return 'ws://localhost/ws'
  const scheme = window.location.protocol === 'https:' ? 'wss' : 'ws'
  return `${scheme}://${window.location.host}/ws`
}

function defaultBackoff(attempt: number): number {
  return Math.min(1000 * 2 ** attempt, 15000)
}

function bytesToB64(u8: Uint8Array): string {
  let s = ''
  for (let i = 0; i < u8.length; i += 1) s += String.fromCharCode(u8[i])
  return btoa(s)
}

function b64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64)
  const u8 = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i += 1) u8[i] = bin.charCodeAt(i)
  return u8
}

function utf8(u8: Uint8Array): string {
  return new TextDecoder().decode(u8)
}

type DocStateFrame = {
  version?: number
  text?: string
  snapshot?: string
  snapshot_kind?: string
  snapshot_version?: number
  updates?: Array<{ seq: number; kind: string; payload: string }>
  snapshot_fallback?: boolean
}

type PendingUpdate = {
  id: string
  update: string
  snapshot: string
  text: string
}

export class CollabDocClient {
  private opts: CollabDocOptions
  private socket: WebSocketLike | null = null
  private stopped = false
  private attempt = 0
  private reconnectHandle: ScheduleHandle | null = null
  private lastSeq = 0
  private synced = false
  private hasYjsBaseline = false
  private msgCounter = 0
  private pending: PendingUpdate[] = []
  private readonly onDocUpdate: (update: Uint8Array, origin: unknown) => void

  constructor(opts: CollabDocOptions) {
    this.opts = opts
    this.onDocUpdate = (update, origin) => {
      // Skip changes we applied ourselves (remote apply / hydrate use
      // origin === this); only user/editor edits are streamed.
      if (origin === this) return
      this.sendLocalUpdate(update)
    }
  }

  get lastSequence(): number {
    return this.lastSeq
  }

  start(): void {
    this.stopped = false
    this.opts.doc.on('update', this.onDocUpdate)
    this.connect()
  }

  stop(): void {
    this.stopped = true
    this.opts.doc.off('update', this.onDocUpdate)
    if (this.reconnectHandle !== null) {
      const cancel = this.opts.unschedule ?? ((h: ScheduleHandle) => clearTimeout(h))
      cancel(this.reconnectHandle)
      this.reconnectHandle = null
    }
    if (this.socket) {
      this.socket.send(JSON.stringify({ v: 1, type: 'doc.unsubscribe', task_id: this.opts.taskId }))
      this.socket.close()
    }
    this.socket = null
  }

  private connect(): void {
    const base = this.opts.url ?? defaultWsBase()
    const url = `${base}?token=${encodeURIComponent(this.opts.token)}`
    const factory =
      this.opts.socketFactory ?? ((u: string) => new WebSocket(u) as unknown as WebSocketLike)

    this.opts.onStatus?.('connecting')
    const socket = factory(url)
    this.socket = socket

    socket.onopen = () => {
      this.attempt = 0
      this.opts.onStatus?.('open')
      socket.send(
        JSON.stringify({
          v: 1,
          type: 'doc.subscribe',
          task_id: this.opts.taskId,
          after_seq: this.lastSeq,
        }),
      )
    }

    socket.onmessage = (ev) => {
      this.handleFrame(ev.data)
    }

    socket.onclose = () => {
      this.opts.onStatus?.('closed')
      this.socket = null
      if (!this.stopped) this.scheduleReconnect()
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

  private get ytext(): Y.Text {
    return this.opts.doc.getText(this.opts.field ?? 'content')
  }

  private handleFrame(raw: string): void {
    let frame: { type?: string; doc?: DocStateFrame }
    try {
      frame = JSON.parse(raw)
    } catch {
      return
    }
    const f = frame as {
      type?: string
      doc?: DocStateFrame
      seq?: number
      kind?: string
      update?: string
      snapshot?: string
      snapshot_kind?: string
      client_msg_id?: string
      origin?: string
      presence?: unknown
    }
    switch (f.type) {
      case 'doc.subscribed':
        if (f.doc) this.hydrate(f.doc)
        break
      case 'doc.ack':
        if ('client_msg_id' in f && typeof f.client_msg_id === 'string') {
          this.pending = this.pending.filter((item) => item.id !== f.client_msg_id)
        }
        if (typeof f.seq === 'number' && f.seq > this.lastSeq) this.lastSeq = f.seq
        break
      case 'doc.update':
        // Live updates are strictly incremental (#4). A peer's full
        // snapshot is never applied here: doing so via a destructive
        // reset would erase concurrent local edits. The canonical Yjs
        // baseline is delivered only by doc.subscribed (hydrate); Yjs
        // buffers an incremental whose causal deps are not yet present.
        if (f.update) this.applyDocUpdate(f.kind, f.update)
        if (typeof f.seq === 'number' && f.seq > this.lastSeq) this.lastSeq = f.seq
        break
      case 'doc.presence':
        if (f.origin) this.opts.onPresence?.(f.origin, f.presence ?? null)
        break
      default:
        break
    }
  }

  // sendPresence broadcasts ephemeral cursor/typing/selection state. It
  // is fire-and-forget (#31): never persisted, never acknowledged.
  sendPresence(presence: unknown): void {
    if (!this.socket) return
    this.socket.send(
      JSON.stringify({ v: 1, type: 'doc.presence', task_id: this.opts.taskId, presence }),
    )
  }

  private sendLocalUpdate(update: Uint8Array): void {
    if (!this.socket || !this.synced) return
    const id = String((this.msgCounter += 1))
    const pending: PendingUpdate = {
      id,
      update: bytesToB64(update),
      snapshot: bytesToB64(Y.encodeStateAsUpdate(this.opts.doc)),
      text: this.ytext.toString(),
    }
    this.pending.push(pending)
    this.sendPending(pending)
  }

  // hydrate (re)builds editor state after a (re)connect (#10). The very
  // first sync and any snapshot fallback authoritatively reset to the
  // server's text projection (the server is not a CRDT merge authority,
  // #58; its snapshot is text, not Yjs state). A contiguous incremental
  // reconnect instead applies the replayed CRDT/text deltas in order.
  private hydrate(state: DocStateFrame): void {
    const baselineSeq = state.snapshot_kind === 'yjs' && state.snapshot ? (state.snapshot_version ?? 0) : 0
    const incremental = this.synced && !state.snapshot_fallback && baselineSeq === 0
    if (incremental) {
      this.applyUpdates(state.updates ?? [], 0)
    } else if (state.snapshot_kind === 'yjs' && state.snapshot) {
      this.applyYjsSnapshot(state.snapshot)
      this.applyUpdates(state.updates ?? [], baselineSeq)
    } else {
      this.hasYjsBaseline = false
      this.replaceText(state.text ?? '')
      this.applyUpdates(state.updates ?? [], baselineSeq)
    }
    this.lastSeq = state.version ?? 0
    this.synced = true
    this.opts.onSynced?.()
    this.resendPending()
  }

  private applyUpdates(updates: Array<{ seq: number; kind: string; payload: string }>, afterSeq: number): void {
    for (const u of updates) {
      if (u.seq <= afterSeq) continue
      this.applyDocUpdate(u.kind, u.payload)
    }
  }

  private applyDocUpdate(kind: string | undefined, payload: string): void {
    if (kind === 'yjs') {
      Y.applyUpdate(this.opts.doc, b64ToBytes(payload), this)
      return
    }
    this.hasYjsBaseline = false
    this.replaceText(utf8(b64ToBytes(payload)))
  }

  private applyYjsSnapshot(snapshot: string): void {
    if (!this.hasYjsBaseline) {
      this.replaceText('')
    }
    Y.applyUpdate(this.opts.doc, b64ToBytes(snapshot), this)
    this.hasYjsBaseline = true
  }

  // resendPending replays still-unacknowledged local writes after a
  // reconnect. Each carries the full Yjs snapshot captured when it was
  // first sent; that snapshot is self-consistent with its own
  // incremental update, and the last pending entry reflects the latest
  // local state, so the server's stored snapshot converges correctly.
  private resendPending(): void {
    if (!this.socket || !this.synced) return
    for (const pending of this.pending) {
      this.sendPending(pending)
    }
  }

  private sendPending(pending: PendingUpdate): void {
    if (!this.socket) return
    this.socket.send(
      JSON.stringify({
        v: 1,
        type: 'doc.update',
        task_id: this.opts.taskId,
        client_msg_id: pending.id,
        update: pending.update,
        snapshot: pending.snapshot,
        snapshot_kind: 'yjs',
        text: pending.text,
      }),
    )
  }

  // replaceText sets the Y.Text to next as a local, non-broadcast change
  // (origin = this), so the local update listener does not echo it back.
  private replaceText(next: string): void {
    const t = this.ytext
    this.opts.doc.transact(() => {
      if (t.length) t.delete(0, t.length)
      if (next) t.insert(0, next)
    }, this)
  }
}
