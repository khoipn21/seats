import { useState } from 'react'
import { api, RequestError } from './api'
import { privateError } from './Access'
import { useLive } from './live'

// All private lists (and the managed event) must react to losing organizer access.
export function useOrganizerStream<T>(path: string, receive: (data: T) => void, deadline?: string) {
  const [error, setError] = useState('')
  const [unavailable, setUnavailable] = useState('')

  async function read() {
    try {
      receive(await api<T>(path))
      setError('')
    } catch (err) {
      if (err instanceof RequestError && [401, 403, 404].includes(err.status)) {
        setUnavailable(privateError(err))
        return
      }
      setError(privateError(err))
      throw err
    }
  }

  const feed = useLive(unavailable ? undefined : '/api/organizer/stream', read, deadline)
  return { ...feed, error, unavailable }
}
