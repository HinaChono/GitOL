import * as React from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useAuth } from '@/auth/AuthProvider'

interface ServerEvent {
  type?: string
  data?: Record<string, unknown>
}

/**
 * Subscribes to the server-sent events stream while authenticated and
 * invalidates affected react-query caches so multiple tabs/instances stay fresh.
 */
export function EventBridge() {
  const qc = useQueryClient()
  const { status } = useAuth()

  React.useEffect(() => {
    if (status !== 'authed' || typeof EventSource === 'undefined') return
    const es = new EventSource('/api/v1/events')
    es.onmessage = (ev) => {
      let msg: ServerEvent
      try {
        msg = JSON.parse(ev.data) as ServerEvent
      } catch {
        return
      }
      if (msg.type === 'storage.changed') {
        void qc.invalidateQueries({ queryKey: ['storages'] })
        void qc.invalidateQueries({ queryKey: ['repos'] })
        void qc.invalidateQueries({ queryKey: ['system'] })
      } else if (msg.type === 'repo.changed') {
        const d = msg.data ?? {}
        void qc.invalidateQueries({ queryKey: ['repos'] })
        void qc.invalidateQueries({
          predicate: (q) =>
            Array.isArray(q.queryKey) &&
            (q.queryKey[0] === 'repo' || ['tree', 'blob', 'commits', 'branches', 'tags', 'snapshots'].includes(String(q.queryKey[0]))),
        })
        if (d.owner && d.name) {
          void qc.invalidateQueries({ queryKey: ['repo', String(d.owner), String(d.name)] })
        }
      } else if (msg.type === 'job.updated') {
        void qc.invalidateQueries({ queryKey: ['system'] })
      }
    }
    return () => es.close()
  }, [status, qc])

  return null
}
