import { useState, type FormEvent } from 'react'
import { createEvent, errorMessage } from './api'

function localMinute(date: Date) {
  return new Date(date.getTime() - date.getTimezoneOffset() * 60_000).toISOString().slice(0, 16)
}

export function CreateEvent() {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (pending) return
    const form = new FormData(e.currentTarget)
    const local = `${form.get('date')}T${String(form.get('time')).slice(0, 5)}`
    const start = new Date(local)
    if (!(start.getTime() > Date.now())) {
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
      const event = await createEvent(String(form.get('title')).trim(), start.toISOString(), Number(form.get('capacity')))
      location.assign(`/e/${encodeURIComponent(event.id)}`)
    } catch (err) {
      setError(errorMessage(err))
      setPending(false)
    }
  }

  return (
    <>
      <title>Create an event · Seats</title>
      <h1>Create an event</h1>
      <div className="content">
        <p className="intro">Set a time and a seat limit. You’ll get a link to share with your guests.</p>
        <form onSubmit={submit} aria-busy={pending}>
          <fieldset disabled={pending}>
            <label>Event title<input name="title" required pattern=".*\S.*" title="Enter an event title." /></label>
            <div>
              <div className="schedule">
                <label>Date<input type="date" name="date" min={localMinute(new Date()).slice(0, 10)} max="9999-12-31" aria-describedby="zone" required /></label>
                <label>Start time<input type="time" name="time" aria-describedby="zone" required /></label>
              </div>
              <p className="note" id="zone">Time zone: {Intl.DateTimeFormat().resolvedOptions().timeZone}</p>
            </div>
            <label>Capacity<input name="capacity" type="number" inputMode="numeric" min="1" max="1000" required aria-describedby="capacity" /></label>
            <p className="note" id="capacity">Choose 1 to 1,000 seats. When a guest cancels, the first person on the waitlist gets their seat.</p>
            {error && <p role="alert">{error}</p>}
            <button className="primary" type="submit">{pending ? 'Creating…' : 'Create event'}</button>
          </fieldset>
        </form>
      </div>
    </>
  )
}
