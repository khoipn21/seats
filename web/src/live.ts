import { useEffect, useEffectEvent, useRef, useState } from 'react'

export type LiveState = 'connecting' | 'live' | 'reconnecting'

// The stream carries invalidations, never a roster. Reject a transient read failure
// to retry; callers handle terminal errors by disabling the stream.
export function useLive(streamPath: string | undefined, refresh: () => Promise<void>, startsAt?: string): LiveState {
  const [state, setState] = useState<LiveState>('connecting')
  const reload = useEffectEvent(refresh)
  const check = useRef<(() => void) | null>(null)

  useEffect(() => {
    if (!streamPath) return
    const path = streamPath
    let active = true
    let reading = false
    let dirty = false
    let source: EventSource | undefined
    let retry: number | undefined
    let delay = 1000

    // A burst during a read needs exactly one more snapshot, not one per signal.
    async function reconcile() {
      dirty = true
      if (reading) return
      reading = true
      while (active && dirty) {
        dirty = false
        const stream = source
        try {
          await reload()
          if (active && !dirty && stream === source && stream?.readyState === EventSource.OPEN) {
            delay = 1000
            setState('live')
          }
        } catch {
          // The last signal may already have been delivered. A failed GET must
          // recover even when there are no more changes to wake this tab.
          if (active && !dirty) reconnect()
        }
      }
      reading = false
    }

    function disconnect() {
      clearTimeout(retry)
      retry = undefined
      source?.close()
      source = undefined
    }

    function reconnect() {
      if (retry !== undefined) return
      disconnect()
      setState('reconnecting')
      retry = window.setTimeout(connect, delay)
      delay = Math.min(delay * 2, 30_000)
    }

    function connect() {
      disconnect()
      const stream = new EventSource(path)
      source = stream
      stream.onmessage = () => { if (source === stream) void reconcile() }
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

  // Starting an event is a time boundary, not a database mutation. Check once
  // per scheduled instant, even if a response crossed it or the clock is ahead.
  useEffect(() => {
    if (!streamPath || !startsAt) return
    const cutoff = Date.parse(startsAt) + 100
    let timer: number | undefined
    function schedule() {
      const remaining = cutoff - Date.now()
      if (remaining > 0) timer = window.setTimeout(schedule, Math.min(remaining, 2_147_483_647))
      else check.current?.()
    }
    schedule()
    return () => clearTimeout(timer)
  }, [streamPath, startsAt])

  return state
}
