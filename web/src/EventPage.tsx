import { useState, type FormEvent } from 'react'
import { errorMessage, getEvent, register, RequestError, withdraw, type SeatEvent } from './api'
import { useLive } from './live'
import { LiveStatus } from './LiveStatus'
import { Roster } from './Roster'
import { EventDescription, Poster } from './EventContent'

const day = new Intl.DateTimeFormat('en-US', { dateStyle: 'full' })
const time = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })

type Owned = { id: string; name: string; position?: number; initialPosition?: number }
type Snapshot = { event: SeatEvent; owned: Owned[] }

function reconcile(current: Snapshot | undefined, event: SeatEvent): Snapshot {
  // A live read can finish either side of a write. Crossing the start time can
  // close the same revision, but only a new revision can move the start time.
  if (current && (event.revision < current.event.revision ||
    (event.revision === current.event.revision && current.event.closed && !event.closed))) return current

  // Track movement by booking, not display name. Keep a promotion visible even
  // when the next signal repeats the snapshot or another guest signs up.
  const positions = new Map<string, number>()
  current?.owned.forEach(({ id, initialPosition }) => {
    if (initialPosition) positions.set(id, initialPosition)
  })
  const owned: Owned[] = []
  for (const { name, registrationId: id } of event.attendees) {
    if (id) owned.push({ id, name, initialPosition: positions.get(id) })
  }
  event.waitlist.forEach(({ name, registrationId: id }, index) => {
    if (id) owned.push({ id, name, position: index + 1, initialPosition: positions.get(id) ?? index + 1 })
  })
  return { event, owned }
}

function eventId() {
  try {
    return decodeURIComponent(location.pathname.slice('/e/'.length))
  } catch {
    return ''
  }
}

export function EventPage() {
  const [id] = useState(eventId)
  const [snapshot, setSnapshot] = useState<Snapshot>()
  const [unavailable, setUnavailable] = useState('')
  const [error, setError] = useState<{ message: string; clearOnInput: boolean }>()
  const [pending, setPending] = useState<'signup' | 'withdraw'>()
  const [editing, setEditing] = useState(false)
  const [canceling, setCanceling] = useState<string>()
  const [notice, setNotice] = useState('')

  function apply(event: SeatEvent) {
    setSnapshot(current => reconcile(current, event))
  }

  const stream = id && !unavailable ? `/api/events/${encodeURIComponent(id)}/stream` : undefined
  const { state: live, refresh } = useLive(stream, async () => {
    try {
      apply(await getEvent(id))
    } catch (err) {
      if (err instanceof RequestError && (err.status === 400 || err.status === 404)) {
        setUnavailable(errorMessage(err))
      } else throw err
    }
  }, snapshot?.event.closed ? undefined : snapshot?.event.startsAt)

  if (!id || unavailable) return (
    <Poster share>
      <title>Event unavailable · Seats</title>
      <h1>Event unavailable</h1>
      <div className="content">
        <p role="alert">{unavailable || 'Check the event link.'}</p>
        <a href={location.pathname}>Try again</a>
      </div>
    </Poster>
  )
  if (!snapshot) return (
    <Poster share>
      <title>Seats</title>
      <h1>Loading event…</h1>
      <div className="content">
        <LiveStatus state={live} />
        {live === 'reconnecting' && <p className="note">We couldn’t reach Seats. We’ll keep trying.</p>}
      </div>
    </Poster>
  )

  const { event, owned } = snapshot
  const start = new Date(event.startsAt)
  const full = event.seatsLeft === 0
  const canceled = event.status === 'canceled'
  const paused = !event.closed && event.status === 'paused'
  const busy = pending !== undefined
  const cancelId = !event.closed && owned.some(guest => guest.id === canceling) ? canceling : undefined
  // Keep the same inputs mounted through a pause or a signup in another tab.
  const adding = owned.length > 0 && editing
  const showForm = !event.closed && (editing || (!owned.length && !paused))

  async function save(change: { name: string; email: string } | { id: string }) {
    if (pending) return
    setPending('id' in change ? 'withdraw' : 'signup')
    setError(undefined)
    setNotice('')
    try {
      const next = 'id' in change
        ? await withdraw(event.id, change.id)
        : await register(event.id, change.name, change.email)
      apply(next)
      setEditing(false)
      if ('id' in change) setNotice('Registration canceled.')
    } catch (err) {
      let message = errorMessage(err)
      // A conflict or a lost response can leave the result uncertain. Reconcile
      // from the server without replaying the write or clearing the draft.
      if (err instanceof RequestError && (err.status === 0 || err.status === 404 || err.status === 409 || err.status >= 500)) {
        refresh()
        if (err.status === 0 || err.status >= 500) message += ' Check the guest list before trying again.'
      }
      const clearOnInput = 'email' in change && err instanceof RequestError && (err.status === 400 || err.status === 409)
      setError({ message, clearOnInput })
    } finally {
      setCanceling(undefined)
      setPending(undefined)
    }
  }

  function join(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (event.closed || paused || pending) return
    const form = new FormData(e.currentTarget)
    void save({ name: String(form.get('name')).trim(), email: String(form.get('email')).trim() })
  }

  return (
    <Poster share event={event}>
      <title>{`${event.title} · Seats`}</title>
      <h1 dir="auto">{event.title}</h1>
      <div className="content">
        <time dateTime={event.startsAt}>
          <span><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="2" y="4" width="20" height="18" rx="1.5" /><path d="M7 2v4m10-4v4M2 9h20" /></svg>{day.format(start)}</span>
          <span><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10" /><path d="M12 6v6l4 2" /></svg>{time.format(start)}</span>
        </time>
        <div className="guest-availability">
          <p className={canceled ? 'availability canceled' : 'availability'} aria-live="polite" aria-atomic="true">
            {canceled ? 'Event canceled' : (
              <span>
                {event.seatsLeft} {event.seatsLeft === 1 ? 'seat' : 'seats'} left out of {event.capacity}
                {event.closed ? ' · Registration closed' : paused ? ' · Signups paused' : full && ' · Waitlist open'}
              </span>
            )}
          </p>
          <LiveStatus state={live} />
        </div>
        {canceled ? <p className="note">This event won’t take place. The lists below show who had signed up.</p>
          : event.closed ? <p className="note">The event has started. Signups and cancellations are closed.</p>
          : paused && <p className="note">Existing guests can still cancel. This page will update if signups reopen.</p>}
        <EventDescription value={event.description} />
        <div aria-live="polite">
          {!canceled && notice && <p className="notice">{notice}</p>}
          {!canceled && owned.length > 0 && (
            <section className="owned" aria-busy={busy}>
              <h2>Your {owned.length === 1 ? 'registration' : 'registrations'}</h2>
              {owned.map(({ id, name, position, initialPosition }) => (
                <div className="registration" key={id}>
                  <p id={`guest-${id}`} aria-atomic="true">
                    <bdi>{name}</bdi> · <strong>{position ? `Waitlist #${position}` : 'Seat confirmed'}</strong>
                    {owned.length > 1 && <small> · Booking #{id}</small>}
                    {initialPosition && initialPosition !== position && (
                      <small className="movement">{position ? `Up from #${initialPosition}.` : 'Promoted from the waitlist.'}</small>
                    )}
                  </p>
                  {!event.closed && !adding && (
                    <button className="text-action" disabled={busy} aria-expanded={cancelId === id}
                      aria-describedby={`guest-${id}`}
                      onClick={() => { setCanceling(cancelId === id ? undefined : id); setError(undefined); setNotice('') }}>
                      {cancelId === id ? 'Keep place' : position ? 'Leave waitlist' : 'Cancel reservation'}
                    </button>
                  )}
                  {cancelId === id && (
                    <div className="confirm">
                      <p className="note">
                        {owned.length > 1 && `Cancel booking #${id} for ${name}? `}
                        {position ? 'Leaving also releases any seat you’ve just been given. ' : 'You’ll lose this seat. '}
                        If you sign up again, you’ll go to the end of the line.
                      </p>
                      <button disabled={busy} aria-describedby={`guest-${id}`} onClick={() => void save({ id })}>
                        {pending === 'withdraw' ? 'Canceling…' : 'Confirm cancellation'}
                      </button>
                    </div>
                  )}
                </div>
              ))}
              {!event.closed && <p className="note">This page updates automatically. Return in this browser to cancel before the event starts. We don’t send emails.</p>}
            </section>
          )}
        </div>
        {!event.closed && owned.length > 0 && !cancelId && (!paused || adding) && (
          <button className="additional" disabled={busy} aria-expanded={adding}
            onClick={() => { setEditing(!adding); setError(undefined); setNotice('') }}>
            {adding ? 'Close signup form' : 'Sign up another guest'}
          </button>
        )}
        {showForm && (
          <form className="guest-signup" onSubmit={join} aria-busy={busy} onInput={() => {
            setEditing(true)
            if (error?.clearOnInput) setError(undefined)
          }}>
            <fieldset disabled={busy}>
              <label>Name<input name="name" required autoComplete={adding ? 'off' : 'name'} autoFocus={adding} pattern=".*\S.*" title="Enter a name." /></label>
              <label>Email<input type="email" name="email" required autoComplete={adding ? 'off' : 'email'} /></label>
              <button className="primary" type="submit" disabled={paused} aria-busy={busy}>
                {pending === 'signup' ? 'Signing up…' : paused ? 'Signups paused' : full ? 'Join waitlist' : 'Reserve a seat'}
              </button>
            </fieldset>
            <p className="note">
              {adding ? 'Ask before adding a guest. ' : ''}
              Anyone with the link can see names, not emails. Use this browser to cancel.
            </p>
            {full && !paused && <p className="note">If a seat opens up, it goes to the first person on the waitlist.</p>}
          </form>
        )}
        {!event.closed && error && <p role="alert">{error.message}</p>}
        <div className="rosters">
          <Roster guests={event.attendees} />
          <Roster guests={event.waitlist} waiting />
        </div>
      </div>
    </Poster>
  )
}
