import { useRef, useState } from 'react'
import { api, RequestError } from './api'
import { privateError } from './Access'
import { useLive } from './live'

// All private lists (and the managed event) must react to losing organizer access.
export function useOrganizerStream<T>(path: string, receive: (data: T) => void, deadline?: string) {
  const [error, setError] = useState('')
  const [unavailable, setUnavailable] = useState('')
  const lastRequest = useRef(0)

  async function refresh(automatic = true) {
    // A write can force reconciliation while a previous stream read is still in flight.
    const request = ++lastRequest.current
    try {
      const data = await api<T>(path)
      if (request !== lastRequest.current) return
      receive(data)
      setError('')
    } catch (err) {
      if (err instanceof RequestError && [401, 403, 404].includes(err.status)) {
        setUnavailable(privateError(err))
        return
      }
      if (request !== lastRequest.current) return
      setError(privateError(err))
      if (automatic) throw err
    }
  }

  const state = useLive(unavailable ? undefined : '/api/organizer/stream', refresh, deadline)
  return { state, refresh, error, unavailable }
}
