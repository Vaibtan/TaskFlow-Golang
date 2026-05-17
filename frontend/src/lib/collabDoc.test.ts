import { describe, expect, it } from 'vitest'
import * as Y from 'yjs'

import { CollabDocClient, type WebSocketLike } from './collabDoc'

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

function newClient(doc: Y.Doc, extra: Record<string, unknown> = {}) {
  FakeSocket.instances = []
  const client = new CollabDocClient({
    taskId: 'task-1',
    token: 'tok',
    doc,
    url: 'ws://test/ws',
    socketFactory: (u: string) => new FakeSocket(u),
    ...extra,
  })
  client.start()
  const socket = FakeSocket.instances[0]
  return { client, socket }
}

describe('CollabDocClient', () => {
  it('subscribes to the task document with after_seq 0 on first open', () => {
    const { socket } = newClient(new Y.Doc())
    socket.open()
    expect(socket.sent).toHaveLength(1)
    const frame = JSON.parse(socket.sent[0])
    expect(frame).toMatchObject({ v: 1, type: 'doc.subscribe', task_id: 'task-1', after_seq: 0 })
  })

  it('hydrates the Y.Doc from the doc.subscribed text projection and reports synced', () => {
    const doc = new Y.Doc()
    let synced = 0
    const { socket } = newClient(doc, { onSynced: () => (synced += 1) })
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: {
        version: 3,
        text: 'hello world',
        snapshot_version: 0,
        updates: [],
        snapshot_fallback: false,
      },
    })
    expect(doc.getText('content').toString()).toBe('hello world')
    expect(synced).toBe(1)
  })

  it('hydrates from a Yjs snapshot so future incremental updates are causally valid', () => {
    const source = new Y.Doc()
    const sourceText = source.getText('content')
    sourceText.insert(0, 'hello')
    const snapshot = Y.encodeStateAsUpdate(source)
    sourceText.insert(5, ' world')
    const nextUpdate = Y.encodeStateAsUpdate(source, Y.encodeStateVectorFromUpdate(snapshot))

    const doc = new Y.Doc()
    const { socket } = newClient(doc)
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: {
        version: 1,
        text: 'hello',
        snapshot: bytesToB64ForTest(snapshot),
        snapshot_kind: 'yjs',
        snapshot_version: 1,
        updates: [],
        snapshot_fallback: false,
      },
    })
    socket.emit({
      v: 1,
      type: 'doc.update',
      task_id: 'task-1',
      kind: 'yjs',
      seq: 2,
      update: bytesToB64ForTest(nextUpdate),
    })

    expect(doc.getText('content').toString()).toBe('hello world')
  })

  it('replaces a legacy text baseline when the canonical Yjs snapshot arrives at (re)subscribe', () => {
    const doc = new Y.Doc()
    const { socket } = newClient(doc)
    socket.open()
    // Initial hydrate: only a legacy text projection exists.
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: {
        version: 0,
        text: 'seed',
        snapshot_version: 0,
        updates: [],
        snapshot_fallback: false,
      },
    })
    expect(doc.getText('content').toString()).toBe('seed')

    // A canonical Yjs snapshot now exists; it is delivered authoritatively
    // via doc.subscribed (hydrate/resync), never via a live doc.update.
    const source = new Y.Doc()
    source.getText('content').insert(0, 'seed edited')
    const snapshot = Y.encodeStateAsUpdate(source)
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: {
        version: 1,
        text: 'seed edited',
        snapshot: bytesToB64ForTest(snapshot),
        snapshot_kind: 'yjs',
        snapshot_version: 1,
        updates: [],
        snapshot_fallback: false,
      },
    })

    expect(doc.getText('content').toString()).toBe('seed edited')
  })

  it('does not clobber concurrent local edits when a doc.update also carries a snapshot', () => {
    const doc = new Y.Doc()
    const { socket } = newClient(doc)
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 0, text: '', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    // The user types locally (un-acked, no Yjs baseline yet).
    doc.getText('content').insert(0, 'AAA')
    expect(doc.getText('content').toString()).toBe('AAA')

    // A peer edit arrives as an incremental update. A buggy/legacy server
    // may also attach a full snapshot; the client must apply ONLY the
    // incremental and never reset, so the concurrent local edit survives
    // and the peer edit merges (the Phase 18 concurrency criterion).
    const peer = new Y.Doc()
    peer.getText('content').insert(0, 'B')
    const peerUpdate = Y.encodeStateAsUpdate(peer)

    socket.emit({
      v: 1,
      type: 'doc.update',
      task_id: 'task-1',
      kind: 'yjs',
      seq: 1,
      update: bytesToB64ForTest(peerUpdate),
      snapshot: bytesToB64ForTest(peerUpdate),
      snapshot_kind: 'yjs',
    })

    const text = doc.getText('content').toString()
    expect(text).toContain('AAA')
    expect(text).toContain('B')
  })


  it('streams local edits as doc.update and advances the durable seq on ack', () => {
    const doc = new Y.Doc()
    const { client, socket } = newClient(doc)
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 1, text: 'hi', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    doc.getText('content').insert(2, '!')

    const updateFrame = socket.sent.map((s) => JSON.parse(s)).find((f) => f.type === 'doc.update')
    expect(updateFrame).toBeDefined()
    expect(updateFrame.task_id).toBe('task-1')
    expect(typeof updateFrame.client_msg_id).toBe('string')
    expect(updateFrame.client_msg_id.length).toBeGreaterThan(0)
    expect(typeof updateFrame.update).toBe('string')
    expect(updateFrame.update.length).toBeGreaterThan(0)
    expect(updateFrame.text).toBe('hi!')

    socket.emit({
      v: 1,
      type: 'doc.ack',
      task_id: 'task-1',
      client_msg_id: updateFrame.client_msg_id,
      seq: 2,
    })
    expect(client.lastSequence).toBe(2)
  })

  it('applies a remote yjs doc.update without echoing it back', () => {
    const doc = new Y.Doc()
    const { socket } = newClient(doc)
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 1, text: 'hi', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })
    const sentBefore = socket.sent.length

    const peer = new Y.Doc()
    peer.getText('content').insert(0, 'X')
    const update = Y.encodeStateAsUpdate(peer)
    let b = ''
    for (let i = 0; i < update.length; i += 1) b += String.fromCharCode(update[i])

    socket.emit({
      v: 1,
      type: 'doc.update',
      task_id: 'task-1',
      kind: 'yjs',
      seq: 5,
      update: btoa(b),
    })

    expect(doc.getText('content').toString()).toContain('X')
    const newFrames = socket.sent.slice(sentBefore).map((s) => JSON.parse(s))
    expect(newFrames.some((f) => f.type === 'doc.update')).toBe(false)
  })

  it('reconnects and resubscribes from the last durable seq', () => {
    const doc = new Y.Doc()
    const { socket } = newClient(doc, {
      schedule: (fn: () => void) => {
        fn()
        return 0 as unknown as ReturnType<typeof setTimeout>
      },
    })
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 7, text: 'x', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    socket.close()
    const reconnected = FakeSocket.instances[1]
    expect(reconnected).toBeDefined()
    reconnected.open()
    const frame = JSON.parse(reconnected.sent[0])
    expect(frame).toMatchObject({ type: 'doc.subscribe', task_id: 'task-1', after_seq: 7 })
  })

  it('resends unacknowledged local updates after reconnect', () => {
    const doc = new Y.Doc()
    const { socket } = newClient(doc, {
      schedule: (fn: () => void) => {
        fn()
        return 0 as unknown as ReturnType<typeof setTimeout>
      },
    })
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 0, text: '', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    doc.getText('content').insert(0, 'lost?')
    const originalUpdate = socket.sent.map((s) => JSON.parse(s)).find((f) => f.type === 'doc.update')
    expect(originalUpdate).toBeDefined()
    socket.close()

    const reconnected = FakeSocket.instances[1]
    reconnected.open()
    reconnected.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 0, text: '', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    const resent = reconnected.sent.map((s) => JSON.parse(s)).find((f) => f.type === 'doc.update')
    expect(resent).toMatchObject({
      type: 'doc.update',
      task_id: 'task-1',
      client_msg_id: originalUpdate.client_msg_id,
      update: originalUpdate.update,
      text: 'lost?',
    })
  })

  it('sends presence and surfaces remote presence (including a null tombstone)', () => {
    const doc = new Y.Doc()
    const seen: Array<[string, unknown]> = []
    const { client, socket } = newClient(doc, {
      onPresence: (origin: string, presence: unknown) => seen.push([origin, presence]),
    })
    socket.open()
    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: { version: 1, text: '', snapshot_version: 0, updates: [], snapshot_fallback: false },
    })

    client.sendPresence({ cursor: 4, typing: true })
    const presenceFrame = socket.sent
      .map((s) => JSON.parse(s))
      .find((f) => f.type === 'doc.presence')
    expect(presenceFrame).toMatchObject({ task_id: 'task-1', presence: { cursor: 4, typing: true } })

    socket.emit({ v: 1, type: 'doc.presence', task_id: 'task-1', origin: 'c2', presence: { cursor: 9 } })
    socket.emit({ v: 1, type: 'doc.presence', task_id: 'task-1', origin: 'c2', presence: null })
    expect(seen).toEqual([
      ['c2', { cursor: 9 }],
      ['c2', null],
    ])
  })
})

function bytesToB64ForTest(u8: Uint8Array): string {
  let s = ''
  for (let i = 0; i < u8.length; i += 1) s += String.fromCharCode(u8[i])
  return btoa(s)
}
