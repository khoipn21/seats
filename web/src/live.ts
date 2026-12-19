import { useEffect, useEffectEvent, useRef, useState } from 'react'
import { serverNow } from './clock'

export type LiveState = 'connecting' | 'live' | 'reconnecting'

// The stream carries invalidations, never a roster. Reject a transient read failure
// to retry; callers handle terminal errors by disabling the stream.
export function useLive(streamPath: string | undefined, read: () => Promise<void>, deadline?: string) {
  const [state, setState] = useState<LiveState>('connecting')
  const reload = useEffectEvent(read)
  const check = useRef<(() => void) | null>(null)

  useEffect(() => {
    if (!streamPath) return
    const path = streamPath
    let active = true
    let reading = false
    let dirty = false
    let source: EventSource | undefined
    let received = false
    let connectionTimer: number | undefined
    let delay = 1000

    // Signals during a read share a follow-up snapshot. A foreground action
    // must never wait for a busy event to become quiet before showing feedback.
    async function reconcile() {
      dirty = true
      if (reading) return
      reading = true
      while (active && dirty) {
        dirty = false
        const stream = source
        try {
          await reload()
          if (active && received && stream === source && stream?.readyState === EventSource.OPEN) {
            delay = 1000
            setState('live')
          }
        } catch {
          // The last signal may already have been delivered. A failed GET must
          // recover even when there are no more changes to wake this tab.
          if (active && dirty) setState('reconnecting')
          else if (active) reconnect()
        }
      }
      reading = false
    }

    function disconnect() {
      clearTimeout(connectionTimer)
      received = false
      source?.close()
      source = undefined
    }

    function reconnect() {
      if (!source) return
      disconnect()
      setState('reconnecting')
      connectionTimer = window.setTimeout(connect, delay)
      delay = Math.min(delay * 2, 30_000)
    }

    function connect() {
      disconnect()
      setState(current => current === 'live' ? 'reconnecting' : current)
      const stream = new EventSource(path)
      source = stream
      // Three missed 15s heartbeats also catch a silently stalled connection.
      // Heartbeats prove liveness, but never invalidate the snapshot.
      function activity(event?: Event) {
        if (source !== stream) return
        clearTimeout(connectionTimer)
        connectionTimer = window.setTimeout(reconnect, 45_000)
        if (event?.type === 'message') {
          received = true
          void reconcile()
        }
      }
      activity()
      stream.addEventListener('heartbeat', activity)
      stream.onmessage = activity
      stream.onerror = () => { if (source === stream) reconnect() }
      // Do not gate the first page or an authorization check on SSE availability.
      // The server's first message reconciles any changes during connection setup.
      void reconcile()
    }

    function resume() {
      if (!source) connect()
      else void reconcile()
    }

    function onVisibility() {
      if (!document.hidden) resume()
    }

    function onShow(event: PageTransitionEvent) {
      if (event.persisted) resume()
    }

    check.current = reconcile
    setState('connecting')
    connect()
    document.addEventListener('visibilitychange', onVisibility)
    window.addEventListener('offline', reconnect)
    window.addEventListener('online', connect)
    window.addEventListener('pagehide', disconnect)
    window.addEventListener('pageshow', onShow)
    return () => {
      active = false
      check.current = null
      disconnect()
      document.removeEventListener('visibilitychange', onVisibility)
      window.removeEventListener('offline', reconnect)
      window.removeEventListener('online', connect)
      window.removeEventListener('pagehide', disconnect)
      window.removeEventListener('pageshow', onShow)
    }
  }, [streamPath])

  // Starts and expirations don't emit a change. If the server still reports
  // the same pending deadline, back off until a snapshot advances it.
  useEffect(() => {
    if (!streamPath || !deadline) return
    const cutoff = Date.parse(deadline) + 100
    let delay = 1000
    let timer: number | undefined
    function schedule() {
      const remaining = cutoff - serverNow()
      if (remaining > 0) {
        timer = window.setTimeout(schedule, Math.min(Math.ceil(remaining), 2_147_483_647))
        return
      }
      check.current?.()
      timer = window.setTimeout(schedule, delay)
      delay = Math.min(delay * 2, 30_000)
    }
    schedule()
    return () => clearTimeout(timer)
  }, [streamPath, deadline])

  return { state, refresh: () => check.current?.() }
}
