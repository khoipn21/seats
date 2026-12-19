import { useEffect, useState, type FormEvent } from 'react'
import { errorMessage, getEvent, register, RequestError, withdraw, type Guest, type SeatEvent } from './api'

const day = new Intl.DateTimeFormat('en-US', { dateStyle: 'full' })
const time = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })

function Roster({ guests, waiting = false }: { guests: Guest[]; waiting?: boolean }) {
  return (
    <section>
      <h2>{waiting ? 'Waitlist' : 'Going'} ({guests.length})</h2>
      {guests.length === 0 ? <p className="empty">No one yet</p> : (
        <ol>
          {guests.map((guest, index) => (
            <li key={index}>
              {waiting && <span className="rank">{index + 1}.</span>}
              <span><bdi>{guest.name}</bdi>{guest.registrationId && <small> (yours)</small>}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}

type Owned = { id: string; name: string; position?: number }

function registrations(event: SeatEvent) {
  const owned: Owned[] = []
  for (const { name, registrationId } of event.attendees) {
    if (registrationId) owned.push({ id: registrationId, name })
  }
  event.waitlist.forEach(({ name, registrationId }, index) => {
    if (registrationId) owned.push({ id: registrationId, name, position: index + 1 })
  })
  return owned
}

export function EventPage() {
  const [snapshot, setEvent] = useState<SeatEvent>()
  const [error, setError] = useState('')
  const [pending, setPending] = useState(false)
  const [adding, setAdding] = useState(false)
  const [cancelId, setCancelId] = useState<string>()
  const [notice, setNotice] = useState('')

  useEffect(() => {
    const controller = new AbortController()
    const { signal } = controller
    async function load() {
      try {
        const id = decodeURIComponent(location.pathname.slice('/e/'.length))
        const event = await getEvent(id, signal)
        if (!signal.aborted) setEvent(event)
      } catch (err) {
        if (!signal.aborted) setError(err instanceof URIError ? 'Check the event link.' : errorMessage(err))
      }
    }
    void load()
    return () => controller.abort()
  }, [])

  // Recheck an open page at the start time, without letting a late read undo a write.
  useEffect(() => {
    if (!snapshot || snapshot.closed || pending) return
    const delay = Date.parse(snapshot.startsAt) - Date.now()
    // A response can cross the cutoff in transit. Recheck once if already past it,
    // but don't start a request loop when the device clock is ahead of the server.
    const controller = new AbortController()
    const timer = window.setTimeout(async () => {
      try {
        const next = await getEvent(snapshot.id, controller.signal)
        if (!controller.signal.aborted && (next.closed || delay > 0)) {
          setEvent(current => current === snapshot ? next : current)
          if (next.closed) setCancelId(undefined)
        }
      } catch (err) {
        if (!controller.signal.aborted) setError(errorMessage(err))
      }
    }, Math.max(0, Math.min(delay + 100, 2_147_483_647)))
    return () => { clearTimeout(timer); controller.abort() }
  }, [snapshot, pending])

  if (!snapshot) return error ? (
    <>
      <title>Event unavailable · Seats</title>
      <h1>Event unavailable</h1>
      <div className="content">
        <p role="alert">{error}</p>
        <a href={location.pathname}>Try again</a>
      </div>
    </>
  ) : (
    <>
      <title>Seats</title>
      <h1 role="status">Loading event…</h1>
    </>
  )

  const event = snapshot
  const start = new Date(event.startsAt)
  const owned = registrations(event)
  const full = event.seatsLeft === 0
  const showForm = !event.closed && (!owned.length || adding)

  // Only one write at a time. The returned roster, not the clicked button, decides each guest's status.
  async function save(change: { name: string; email: string } | { id: string }) {
    if (pending) return
    setPending(true)
    setError('')
    setNotice('')
    try {
      const next = 'id' in change
        ? await withdraw(event.id, change.id)
        : await register(event.id, change.name, change.email)
      setEvent(next)
      setAdding(false)
      if ('id' in change) setNotice('Registration canceled.')
    } catch (err) {
      let message = errorMessage(err)
      // A stale cancellation or a conflict can mean the roster or cutoff has changed.
      if (err instanceof RequestError && (err.status === 404 || err.status === 409)) {
        try {
          setEvent(await getEvent(event.id))
        } catch {
          message += ' Reload to check the latest guest list.'
        }
      }
      setError(message)
    } finally {
      setCancelId(undefined)
      setPending(false)
    }
  }

  function join(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const form = new FormData(e.currentTarget)
    void save({ name: String(form.get('name')).trim(), email: String(form.get('email')).trim() })
  }

  return (
    <>
      <title>{`${event.title} · Seats`}</title>
      <h1 dir="auto">{event.title}</h1>
      <div className="content">
        <time dateTime={event.startsAt}>
          <span><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="2" y="4" width="20" height="18" rx="1.5" /><path d="M7 2v4m10-4v4M2 9h20" /></svg>{day.format(start)}</span>
          <span><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10" /><path d="M12 6v6l4 2" /></svg>{time.format(start)}</span>
        </time>
        <p className="availability">
          {event.seatsLeft} {event.seatsLeft === 1 ? 'seat' : 'seats'} left out of {event.capacity}
          {event.closed ? ' · Registration closed' : full && ' · Waitlist open'}
        </p>
        {event.closed && <p className="note">The event has started. Signups and cancellations are closed.</p>}
        <div aria-live="polite">
          {notice && <p className="notice">{notice}</p>}
          {owned.length > 0 && (
            <section className="owned" aria-busy={pending}>
              <h2>Your {owned.length === 1 ? 'registration' : 'registrations'}</h2>
              {owned.map(({ id, name, position }) => (
                <div className="registration" key={id}>
                  <p id={`guest-${id}`}>
                    <bdi>{name}</bdi> · <strong>{position ? `Waitlist #${position}` : 'Seat confirmed'}</strong>
                    {owned.length > 1 && <small> · Booking #{id}</small>}
                  </p>
                  {!event.closed && !adding && (
                    <button className="text-action" disabled={pending} aria-expanded={cancelId === id}
                      aria-describedby={`guest-${id}`}
                      onClick={() => { setCancelId(cancelId === id ? undefined : id); setError(''); setNotice('') }}>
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
                      <button disabled={pending} aria-describedby={`guest-${id}`} onClick={() => void save({ id })}>
                        {pending ? 'Canceling…' : 'Confirm cancellation'}
                      </button>
                    </div>
                  )}
                </div>
              ))}
              {!event.closed && <p className="note">Come back in this browser to check your status or cancel before the event starts. We don’t send emails.</p>}
            </section>
          )}
        </div>
        {!event.closed && owned.length > 0 && !cancelId && (
          <button className="additional" disabled={pending} aria-expanded={adding}
            onClick={() => { setAdding(!adding); setError(''); setNotice('') }}>
            {adding ? 'Close signup form' : 'Sign up another guest'}
          </button>
        )}
        {showForm && (
          <form onSubmit={join} aria-busy={pending}>
            <fieldset disabled={pending}>
              <label>Name<input name="name" required autoComplete={adding ? 'off' : 'name'} autoFocus={adding} pattern=".*\S.*" title="Enter a name." /></label>
              <label>Email<input type="email" name="email" required autoComplete={adding ? 'off' : 'email'} /></label>
              <button className="primary" type="submit">{pending ? 'Signing up…' : full ? 'Join waitlist' : 'Reserve a seat'}</button>
            </fieldset>
            <p className="note">
              {adding ? 'Ask before adding a guest. ' : ''}
              Anyone with the link can see names, not emails. Use this browser to cancel.
            </p>
            {full && <p className="note">If a seat opens up, it goes to the first person on the waitlist.</p>}
          </form>
        )}
        {error && <p role="alert">{error}</p>}
        <div className="rosters">
          <Roster guests={event.attendees} />
          <Roster guests={event.waitlist} waiting />
        </div>
      </div>
    </>
  )
}
