import { useEffect, useRef, useState } from 'react'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap } from '@codemirror/view'
import { defaultKeymap } from '@codemirror/commands'
import { yCollab } from 'y-codemirror.next'
import * as Y from 'yjs'
import {
  Awareness,
  applyAwarenessUpdate,
  encodeAwarenessUpdate,
  removeAwarenessStates,
} from 'y-protocols/awareness'

import { CollabDocClient, type CollabDocStatus, type WebSocketLike } from '../../lib/collabDoc'

type Props = {
  token: string
  taskId: string
  userName: string
  /** Stable per-user color for the remote caret. */
  userColor?: string
  /** Test seams: inject a socket/url. Production uses same-origin /ws. */
  socketFactory?: (url: string) => WebSocketLike
  wsUrl?: string
  onReady?: (doc: Y.Doc) => void
}

function b64encode(u8: Uint8Array): string {
  let s = ''
  for (let i = 0; i < u8.length; i += 1) s += String.fromCharCode(u8[i])
  return btoa(s)
}

function b64decode(b64: string): Uint8Array {
  const bin = atob(b64)
  const u8 = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i += 1) u8[i] = bin.charCodeAt(i)
  return u8
}

const STATUS_LABEL: Record<CollabDocStatus, string> = {
  connecting: 'Connecting…',
  open: 'Live',
  closed: 'Reconnecting…',
}

// CollaborativeDescriptionEditor binds a Yjs text document to CodeMirror 6
// (decision #59) over the shared collab socket (#60). Remote carets render
// through y-codemirror.next + a y-protocols Awareness that is bridged onto
// our own presence channel (#14): local awareness is broadcast as
// ephemeral presence, remote presence is applied back, and a disconnect
// tombstone removes that peer's caret immediately (the Redis TTL is the
// crash fallback).
export function CollaborativeDescriptionEditor({
  token,
  taskId,
  userName,
  userColor = '#7c3aed',
  socketFactory,
  wsUrl,
  onReady,
}: Props) {
  const hostRef = useRef<HTMLDivElement | null>(null)
  const [status, setStatus] = useState<CollabDocStatus>('connecting')
  const [synced, setSynced] = useState(false)
  const [peers, setPeers] = useState(0)

  useEffect(() => {
    const doc = new Y.Doc()
    const ytext = doc.getText('content')
    const awareness = new Awareness(doc)
    awareness.setLocalStateField('user', { name: userName, color: userColor })

    // Which awareness client ids we last saw from each presence origin, so
    // a null tombstone can drop exactly that peer's caret.
    const originClients = new Map<string, Set<number>>()

    const client = new CollabDocClient({
      taskId,
      token,
      doc,
      socketFactory,
      url: wsUrl,
      onStatus: setStatus,
      onSynced: () => {
        setSynced(true)
        onReady?.(doc)
      },
      onPresence: (origin, presence) => {
        if (presence && typeof presence === 'object' && 'aw' in presence) {
          const update = b64decode((presence as { aw: string }).aw)
          const before = new Set(awareness.getStates().keys())
          applyAwarenessUpdate(awareness, update, origin)
          const added = [...awareness.getStates().keys()].filter((id) => !before.has(id))
          const known = originClients.get(origin) ?? new Set<number>()
          added.forEach((id) => known.add(id))
          originClients.set(origin, known)
        } else {
          // Disconnect tombstone (#14): drop the peer's caret now.
          const ids = [...(originClients.get(origin) ?? [])]
          if (ids.length) removeAwarenessStates(awareness, ids, origin)
          originClients.delete(origin)
        }
        setPeers(Math.max(0, awareness.getStates().size - 1))
      },
    })

    const awarenessHandler = () => {
      const update = encodeAwarenessUpdate(awareness, [awareness.clientID])
      client.sendPresence({ aw: b64encode(update) })
      setPeers(Math.max(0, awareness.getStates().size - 1))
    }
    awareness.on('update', awarenessHandler)

    const view = new EditorView({
      parent: hostRef.current ?? undefined,
      state: EditorState.create({
        doc: ytext.toString(),
        extensions: [keymap.of(defaultKeymap), EditorView.lineWrapping, yCollab(ytext, awareness)],
      }),
    })

    client.start()

    return () => {
      awareness.off('update', awarenessHandler)
      client.stop()
      view.destroy()
      removeAwarenessStates(awareness, [awareness.clientID], 'unmount')
      awareness.destroy()
      doc.destroy()
    }
  }, [token, taskId, userName, userColor, socketFactory, wsUrl, onReady])

  return (
    <div className="space-y-2">
      <div
        ref={hostRef}
        data-testid="collab-editor"
        className="input min-h-28 overflow-auto p-0 [&_.cm-editor]:min-h-28 [&_.cm-editor]:px-3 [&_.cm-editor]:py-2 [&_.cm-focused]:outline-none"
      />
      <div className="flex items-center justify-between text-xs text-[var(--text-muted)]">
        <span role="status">{synced ? STATUS_LABEL[status] : 'Loading latest description…'}</span>
        <span>{peers > 0 ? `${peers} other${peers > 1 ? 's' : ''} editing` : 'Only you'}</span>
      </div>
    </div>
  )
}
