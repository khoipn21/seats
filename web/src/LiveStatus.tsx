import type { LiveState } from './live'
import './live.css'

const labels = { connecting: 'Connecting', live: 'Live', reconnecting: 'Reconnecting' }

export function LiveStatus({ state }: { state: LiveState }) {
  return (
    <span role="status" className="live-status" data-state={state}>
      <svg viewBox="0 0 24 24" aria-hidden="true">
        <circle cx="12" cy="12" r="2" fill="currentColor" />
        <path d="M7.8 7.8a6 6 0 0 0 0 8.4m8.4 0a6 6 0 0 0 0-8.4M5 5a10 10 0 0 0 0 14m14 0a10 10 0 0 0 0-14" />
      </svg>
      {labels[state]}
    </span>
  )
}
