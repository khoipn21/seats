import { useState } from 'react'
import { api, eventWrite, readEvent, RequestError, type EventDetails, type EventSummary, type SeatEvent } from './api'
import { privateError } from './Access'
import { CopyLink } from './CopyLink'
import { EventForm, type EventDraft } from './CreateEvent'
import { EventDescription, Thumbnail } from './EventContent'
import { useOrganizerStream } from './useOrganizerStream'
import { LiveStatus } from './LiveStatus'
import { Roster } from './Roster'

const eventsPath = '/api/organizer/events'
const schedule = new Intl.DateTimeFormat('en-US', {
  weekday: 'short', month: 'short', day: 'numeric', year: 'numeric',
  hour: 'numeric', minute: '2-digit', timeZoneName: 'short',
})

function EventStatus({ event }: { event: Pick<SeatEvent, 'status' | 'closed'> }) {
  if (event.status === 'canceled') return <strong className="danger">Canceled</strong>
  if (event.closed) return <strong className="past">Started</strong>
  return <strong>{event.status === 'paused' ? 'Signups paused' : 'Signups open'}</strong>
}

export function MyEvents() {
  const [events, setEvents] = useState<EventSummary[]>()
  // The dashboard query orders upcoming events by start time.
  const next = events?.find(event => !event.closed)?.startsAt
  const feed = useOrganizerStream<{ events: EventSummary[] }>(eventsPath, data => setEvents(data.events), next)

  return (
    <>
      <title>My events · Seats</title>
      <div className="workspace-heading">
        <img src="/chairs.webp" alt="" />
        <div>
          <h1>My events</h1>
          {!feed.unavailable && <LiveStatus state={feed.state} />}
        </div>
        <a href="/organizer/new" className="primary new-event">
          <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h18M12 3v18" /></svg>New event
        </a>
      </div>
      {feed.error && <p role="alert">{feed.error}</p>}
      {feed.unavailable ? <p role="alert">{feed.unavailable}</p> : !events ? (
        !feed.error && <p role="status">Loading events…</p>
      ) : events.length === 0 ? (
        <section className="empty-list">
          <h2>No events yet</h2>
          <p className="note">Create your first event to get a signup link to share with guests.</p>
        </section>
      ) : (
        <ol className="event-list">
          {events.map(event => (
            <li key={event.id} aria-live="polite" aria-atomic="true">
              <a href={`/organizer/events/${encodeURIComponent(event.id)}`}>
                <div className="event-title">
                  <Thumbnail event={event} lazy />
                  <div>
                    <h2 dir="auto">{event.title}</h2>
                    <time dateTime={event.startsAt}>{schedule.format(new Date(event.startsAt))}</time>
                    {!event.closed && !event.listed && <span className="note">Link only</span>}
                  </div>
                </div>
                <div className="headcount">
                  <span>{event.confirmed} / {event.capacity} booked</span>
                  <span>{event.waiting} waiting</span>
                </div>
                <div className="event-status"><EventStatus event={event} /></div>
                <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 12h16m-7-7 7 7-7 7" /></svg>
              </a>
            </li>
          ))}
        </ol>
      )}
    </>
  )
}

type Change = (EventDetails & { removeThumbnail?: boolean } | { status: SeatEvent['status'] }) & { version: number }

function EventControls({ event, change }: { event: SeatEvent; change: (fields: Change, file?: File) => Promise<void> }) {
  // Keep the version from the moment the draft or confirmation opened, not the latest render.
  const [draft, setDraft] = useState<EventDraft>()
  const [cancelVersion, setCancelVersion] = useState<number>()
  const [pending, setPending] = useState<SeatEvent['status']>()
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const { id, title, startsAt, capacity, version, description, thumbnail, listed } = event

  async function setStatus(status: SeatEvent['status']) {
    if (pending) return
    setPending(status)
    setSaved(false)
    setError('')
    try {
      await change({ status, version })
    } catch (err) {
      setError(privateError(err))
    } finally {
      setPending(undefined)
      setCancelVersion(undefined)
    }
  }

  if (draft) return (
    <EventForm edit={{ initial: draft, current: event, discard: () => setDraft(undefined) }}
      save={async (details, file) => {
        await change({ ...details, version: draft.version, removeThumbnail: file === null || undefined }, file ?? undefined)
        setDraft(undefined)
        setSaved(true)
      }} />
  )
  if (event.closed) return <EventDescription value={description} />
  const paused = event.status === 'paused'
  return (
    <div className="event-controls" aria-busy={!!pending}>
      {cancelVersion === version ? (
        <>
          <p className="note" id="cancellation">Cancel <bdi>{title}</bdi>? No seats will be valid. The guest lists will stay visible and guests won’t receive an email. This can’t be undone.</p>
          <div className="actions">
            <button className="secondary" disabled={!!pending} onClick={() => setCancelVersion(undefined)}>Keep event</button>
            <button className="danger" disabled={!!pending} aria-describedby="cancellation" onClick={() => void setStatus('canceled')}>
              {pending ? 'Canceling…' : 'Confirm cancellation'}
            </button>
          </div>
        </>
      ) : (
        <div className="actions">
          <button className="secondary" disabled={!!pending} onClick={() => {
            setError(''); setSaved(false); setDraft({ id, title, startsAt, capacity, version, description, thumbnail, listed })
          }}>Edit details</button>
          <button className="secondary" disabled={!!pending} onClick={() => void setStatus(paused ? 'open' : 'paused')}>
            {pending === 'open' ? 'Reopening…' : pending === 'paused' ? 'Pausing…' : paused ? 'Reopen signups' : 'Pause signups'}
          </button>
          <button className="danger" disabled={!!pending} onClick={() => {
            setError(''); setSaved(false); setCancelVersion(version)
          }}>Cancel event</button>
        </div>
      )}
      {error && <p role="alert">{error}</p>}
      {saved && <p className="notice" role="status">Changes saved.</p>}
      <EventDescription value={description} />
    </div>
  )
}

export function ManageEvent({ id }: { id: string }) {
  const [event, setEvent] = useState<SeatEvent>()
  const path = `${eventsPath}/${encodeURIComponent(id)}`
  const guestPath = `/e/${encodeURIComponent(id)}`

  // A stream read and a PATCH can finish out of order. Reaching the cutoff alone
  // doesn't advance the revision, so don't reopen a closed snapshot on a tie.
  function receive(data: unknown) {
    const next = readEvent(data)
    setEvent(current => current && (current.revision > next.revision ||
      (current.revision === next.revision && current.closed)) ? current : next)
  }
  const feed = useOrganizerStream(path, receive, event?.closed ? undefined : event?.startsAt)

  async function change(fields: Change, file?: File) {
    try {
      receive(await api(path, eventWrite('PATCH', fields, file)))
    } catch (err) {
      if (err instanceof RequestError && (err.status === 409 || err.status === 0 || err.status >= 500)) feed.refresh()
      throw err
    }
  }

  if (feed.unavailable) return (
    <>
      <title>Event unavailable · Seats</title>
      <h1>Event unavailable</h1>
      <p role="alert">{feed.unavailable}</p>
    </>
  )
  if (!event) return (
    <>
      <title>Manage event · Seats</title>
      <h1>Manage event</h1>
      <LiveStatus state={feed.state} />
      {feed.error ? <p role="alert">{feed.error}</p> : <p role="status">Loading event…</p>}
    </>
  )

  return (
    <>
      <title>{`${event.title} · Manage event · Seats`}</title>
      <div className="workspace-heading">
        <Thumbnail event={event} />
        <div>
          <h1 dir="auto">{event.title}</h1>
          <time dateTime={event.startsAt}>{schedule.format(new Date(event.startsAt))}</time>
        </div>
        <div className="actions share-actions">
          <a href={guestPath}>View event<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 19 19 5M6 5h13v13" /></svg></a>
          <CopyLink path={guestPath} />
        </div>
      </div>
      {feed.error && <p role="alert">{feed.error}</p>}
      <div className="event-info">
        <div className="event-summary" aria-live="polite" aria-atomic="true">
          <EventStatus event={event} />
          {!event.closed && <span>{event.listed ? (event.status === 'paused' ? 'Hidden while paused' : 'Published') : 'Link only'}</span>}
          <span>{event.attendees.length} / {event.capacity} booked</span>
          <span>{event.waitlist.length} waiting</span>
          <LiveStatus state={feed.state} />
        </div>
        {event.status === 'canceled' ? <p className="note">This event was canceled. The lists below are a record only. No seats are valid.</p>
          : event.closed ? <p className="note">The event has started. Details and guest lists are now final.</p>
          : event.status === 'paused' && <p className="note">Guests can still cancel. Open seats go to the next people on the waitlist.</p>}
        <EventControls event={event} change={change} />
      </div>
      <div className="rosters">
        <Roster guests={event.attendees} />
        <Roster guests={event.waitlist} waiting />
      </div>
    </>
  )
}
