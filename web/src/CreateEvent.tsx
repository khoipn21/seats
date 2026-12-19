import { useState, type FormEvent } from 'react'
import { createEvent, type SeatEvent } from './api'
import { privateError } from './Access'
import { serverNow } from './clock'

export type EventDetails = Pick<SeatEvent, 'title' | 'startsAt' | 'capacity'>
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

type Editor = {
  initial: EventDetails & { version: number }
  current: SeatEvent
  discard: () => void
}

export function EventForm({ edit, save }: { edit?: Editor; save: (details: EventDetails) => Promise<void> }) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const originalTime = edit && localMinute(new Date(edit.initial.startsAt))
  const minimum = edit ? Math.max(1, edit.current.attendees.length) : 1
  const stale = edit && edit.current.version !== edit.initial.version
  const closed = edit?.current.closed

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (pending || stale || closed) return
    const form = new FormData(e.currentTarget)
    const local = `${form.get('date')}T${String(form.get('time')).slice(0, 5)}`
    // Retain the original instant (including seconds and repeated local hours) on unrelated edits.
    const originalStart = edit && originalTime === local ? edit.initial.startsAt : undefined
    const start = new Date(originalStart ?? local)
    if (!(start.getTime() > serverNow())) {
      setError('Choose a date and time in the future.')
      return
    }
    // The Date constructor silently moves nonexistent local times past a daylight saving gap.
    if (localMinute(start) !== local) {
      setError('That time doesn’t exist in your time zone. Choose another start time.')
      return
    }
    setPending(true)
    setError('')
    try {
      await save({
        title: String(form.get('title')).trim(),
        startsAt: originalStart ?? start.toISOString(),
        capacity: Number(form.get('capacity')),
      })
    } catch (err) {
      setError(privateError(err))
      setPending(false)
    }
  }

  return (
    <form className={edit ? 'editor' : undefined} onSubmit={submit} aria-busy={pending}>
      <fieldset disabled={pending}>
        <label>Event title<input name="title" required pattern=".*\S.*" title="Enter an event title." defaultValue={edit?.initial.title} autoFocus={!!edit} /></label>
        <div>
          <div className="schedule">
            <label>Date<input type="date" name="date" min={localMinute(new Date(serverNow())).slice(0, 10)} max="9999-12-31" defaultValue={originalTime?.slice(0, 10)} aria-describedby="zone" required /></label>
            <label>Start time<input type="time" name="time" defaultValue={originalTime?.slice(11)} aria-describedby="zone" required /></label>
          </div>
          <p className="note" id="zone">Time zone: {zone}</p>
        </div>
        <label>Capacity<input name="capacity" type="number" inputMode="numeric" min={minimum} max="1000" defaultValue={edit?.initial.capacity} required aria-describedby="capacity" /></label>
        <p className="note" id="capacity">
          {edit ? `Choose ${minimum} to 1,000 seats. You can’t remove booked seats. Adding seats moves guests off the waitlist in order.` : 'Choose 1 to 1,000 seats. When a seat opens up, it goes to the first person on the waitlist.'}
        </p>
        {!pending && (closed ? (
          <p role="alert">This event is closed. You can still copy your draft, but you can’t save it.</p>
        ) : stale ? (
          <p role="alert">The event changed while you were editing. Your draft hasn’t been saved. Copy any changes you want to keep, then discard this draft and edit the latest details.</p>
        ) : error && <p role="alert">{error}</p>)}
        {edit ? (
          <div className="actions">
            {!closed && <button className="primary" type="submit" disabled={stale}>{pending ? 'Saving…' : 'Save changes'}</button>}
            <button type="button" onClick={edit.discard}>Discard draft</button>
          </div>
        ) : <button className="primary" type="submit">{pending ? 'Creating…' : 'Create event'}</button>}
      </fieldset>
    </form>
  )
}

export function CreateEvent() {
  async function save({ title, startsAt, capacity }: EventDetails) {
    const event = await createEvent(title, startsAt, capacity)
    location.assign(`/organizer/events/${encodeURIComponent(event.id)}`)
  }

  return (
    <>
      <title>Create an event · Seats</title>
      <h1>Create an event</h1>
      <div className="content">
        <p className="intro">Set a time and a seat limit. You’ll get a link to share with your guests.</p>
        <EventForm save={save} />
      </div>
    </>
  )
}
