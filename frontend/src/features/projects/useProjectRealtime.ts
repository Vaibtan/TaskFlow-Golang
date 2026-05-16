import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'

import { ProjectRealtime } from '../../lib/realtime'

export type RealtimeStatus = 'connecting' | 'open' | 'closed'

const REFRESH_DEBOUNCE_MS = 150

/**
 * Subscribes the board to the project's realtime event stream. Deduped
 * events (and reconnect catch-up / snapshot fallback) trigger a debounced
 * refetch of the authoritative project, task, stats, and insights queries
 * so every connected client converges on committed state without a manual
 * refresh.
 */
export function useProjectRealtime(projectId: string, token: string | null): RealtimeStatus {
  const queryClient = useQueryClient()
  const [status, setStatus] = useState<RealtimeStatus>('connecting')

  useEffect(() => {
    if (!projectId || !token) return

    let active = true
    let refreshTimer: ReturnType<typeof setTimeout> | null = null
    const refresh = () => {
      if (refreshTimer !== null) return
      refreshTimer = setTimeout(() => {
        refreshTimer = null
        void queryClient.invalidateQueries({ queryKey: ['project', projectId] })
        void queryClient.invalidateQueries({ queryKey: ['tasks', projectId] })
        void queryClient.invalidateQueries({ queryKey: ['project-stats', projectId] })
        void queryClient.invalidateQueries({ queryKey: ['project-insights', projectId] })
      }, REFRESH_DEBOUNCE_MS)
    }

    const client = new ProjectRealtime({
      projectId,
      token,
      onEvent: refresh,
      onResync: refresh,
      onStatus: (next) => {
        if (active) setStatus(next)
      },
    })
    client.start()

    return () => {
      active = false
      if (refreshTimer !== null) clearTimeout(refreshTimer)
      client.stop()
    }
  }, [projectId, token, queryClient])

  return status
}
