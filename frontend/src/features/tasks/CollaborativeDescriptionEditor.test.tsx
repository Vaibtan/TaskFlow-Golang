import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, render, waitFor } from '@testing-library/react'
import type * as Y from 'yjs'

import { CollaborativeDescriptionEditor } from './CollaborativeDescriptionEditor'
import type { WebSocketLike } from '../../lib/collabDoc'

class FakeSocket implements WebSocketLike {
  static instances: FakeSocket[] = []
  sent: string[] = []
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: string }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  url: string
  constructor(url: string) {
    this.url = url
    FakeSocket.instances.push(this)
  }
  send(data: string) {
    this.sent.push(data)
  }
  close() {
    this.onclose?.()
  }
  open() {
    this.onopen?.()
  }
  emit(message: unknown) {
    this.onmessage?.({ data: JSON.stringify(message) })
  }
}

afterEach(() => cleanup())

describe('CollaborativeDescriptionEditor', () => {
  it('subscribes over the collab socket and hydrates the editor document', async () => {
    FakeSocket.instances = []
    let readyDoc: Y.Doc | null = null

    render(
      <CollaborativeDescriptionEditor
        token="tok"
        taskId="task-1"
        userName="Ada"
        wsUrl="ws://test/ws"
        socketFactory={(u) => new FakeSocket(u)}
        onReady={(doc) => {
          readyDoc = doc
        }}
      />,
    )

    const socket = FakeSocket.instances[0]
    expect(socket).toBeDefined()
    socket.open()

    const subscribe = JSON.parse(socket.sent[0])
    expect(subscribe).toMatchObject({ type: 'doc.subscribe', task_id: 'task-1' })

    socket.emit({
      v: 1,
      type: 'doc.subscribed',
      task_id: 'task-1',
      doc: {
        version: 2,
        text: 'collaborative body',
        snapshot_version: 0,
        updates: [],
        snapshot_fallback: false,
      },
    })

    await waitFor(() => {
      expect(readyDoc).not.toBeNull()
    })
    expect(readyDoc!.getText('content').toString()).toBe('collaborative body')
  })
})
