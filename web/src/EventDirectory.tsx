import { useState } from 'react'
import { api, errorMessage, type EventSummary } from './api'
import { Thumbnail } from './EventContent'
import { useLive } from './live'
import { LiveStatus } from './LiveStatus'
import './directory.css'

const day = new Intl.DateTimeFormat('en-US', {
  weekday: 'long', month: 'short', day: 'numeric', year: 'numeric',
})
const time = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })

function EventListing({ event }: { event: EventSummary }) {
  const start = new Date(event.startsAt)
  const left = event.capacity - event.confirmed
  return (
    <li>
      <a href={`/e/${encodeURIComponent(event.id)}`}>
        <Thumbnail event={event} lazy />
        <div className="listing-details">
          <time dateTime={event.startsAt}>{day.format(start)}</time>
          <h2 dir="auto">{event.title}</h2>
          <time dateTime={event.startsAt}>{time.format(start)}</time>
          <span className="availability">
            {left === 0 ? 'Waitlist open' : `${left} ${left === 1 ? 'seat' : 'seats'} left`}
          </span>
        </div>
        <span className="listing-action">
          {left === 0 ? 'Join waitlist' : 'Register'}
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h18m-7-7 7 7-7 7" /></svg>
        </span>
      </a>
    </li>
  )
}

export function EventDirectory() {
  const [events, setEvents] = useState<EventSummary[]>()
  const [error, setError] = useState('')
  const live = useLive('/api/directory/stream', async () => {
    try {
      const data = await api<{ events: EventSummary[] }>('/api/events')
      setEvents(data.events)
      setError('')
    } catch (err) {
      setError(errorMessage(err))
      throw err
    }
  }, events?.[0]?.startsAt)

  return (
    <main className="directory">
      <title>Upcoming events · Seats</title>
      <div className="directory-heading">
        <h1>Upcoming events</h1>
        <LiveStatus state={live.state} />
      </div>
      {error && (
        <div role="alert">
          {error} <button className="text-action" onClick={live.refresh}>Try again</button>
        </div>
      )}
      {!events ? !error && <p className="note" role="status">Loading events…</p> : events.length === 0 ? (
        <section className="directory-empty">
          <h2>No upcoming events</h2>
          <p className="note">Check back later or open the link your organizer shared with you.</p>
        </section>
      ) : (
        <ol aria-label="Upcoming events">
          {events.map(event => <EventListing key={event.id} event={event} />)}
        </ol>
      )}
    </main>
  )
}
