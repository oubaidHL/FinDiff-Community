// SPDX-License-Identifier: AGPL-3.0-only

import { useEffect, useRef } from 'react'
import type { DiffEvent } from '@/api/diffEvents'

interface DiffEventMessage {
  type: 'diff_event'
  event: DiffEvent
}

// Subscribes to FinDiff's live diff_events feed. Reconnects automatically
// with a short backoff if the connection drops (dev server restarts, laptop
// sleep, etc.) — the alternative (giving up after one failure) would make
// "live" updates silently stop working until a manual page refresh.
export function useDiffEventSocket(onConnectionChange: (connected: boolean) => void, onEvent: (event: DiffEvent) => void) {
  const onEventRef = useRef(onEvent)
  onEventRef.current = onEvent
  const onConnectionChangeRef = useRef(onConnectionChange)
  onConnectionChangeRef.current = onConnectionChange

  useEffect(() => {
    let socket: WebSocket | null = null
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null
    let stopped = false

    function connect() {
      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
      socket = new WebSocket(`${protocol}//${window.location.host}/api/ws/diff-events`)

      socket.onopen = () => onConnectionChangeRef.current(true)

      socket.onmessage = (e) => {
        try {
          const msg: DiffEventMessage = JSON.parse(e.data)
          if (msg.type === 'diff_event') onEventRef.current(msg.event)
        } catch {
          // ignore malformed frames rather than crashing the socket handler
        }
      }

      socket.onclose = () => {
        onConnectionChangeRef.current(false)
        if (stopped) return
        reconnectTimer = setTimeout(connect, 3000)
      }
    }

    connect()

    return () => {
      stopped = true
      if (reconnectTimer) clearTimeout(reconnectTimer)
      socket?.close()
    }
  }, [])
}
