export type Guest = { name: string; registrationId?: string }

export type SeatEvent = {
  id: string
  title: string
  startsAt: string
  capacity: number
  seatsLeft: number
  closed: boolean
  attendees: Guest[]
  waitlist: Guest[]
}

export class RequestError extends Error {
  constructor(message: string, readonly status = 0) {
    super(message)
  }
}

export function errorMessage(error: unknown) {
  return error instanceof RequestError ? error.message : 'Something went wrong. Please reload the page.'
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isRoster(value: unknown): value is Guest[] {
  return Array.isArray(value) && value.every((guest: unknown) =>
    isObject(guest) && typeof guest.name === 'string' &&
    (guest.registrationId === undefined || typeof guest.registrationId === 'string'))
}

function isEvent(value: unknown): value is SeatEvent {
  return isObject(value) && typeof value.id === 'string' && typeof value.title === 'string' &&
    typeof value.startsAt === 'string' && Number.isFinite(Date.parse(value.startsAt)) &&
    Number.isInteger(value.capacity) && Number.isInteger(value.seatsLeft) &&
    typeof value.closed === 'boolean' && isRoster(value.attendees) && isRoster(value.waitlist)
}

function post(data: object): RequestInit {
  return { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) }
}

// Every successful write returns a fresh, personalized snapshot. A signup wraps it in `event`.
async function request(path: string, options: RequestInit): Promise<SeatEvent> {
  let response: Response
  let data: unknown
  try {
    response = await fetch(`/api/events${path}`, options)
    data = await response.json()
  } catch {
    throw new RequestError('No response from Seats. Check your connection and reload the page.')
  }
  if (!response.ok) {
    const message = isObject(data) && typeof data.error === 'string'
      ? data.error : 'Seats couldn’t complete that request. Please try again.'
    throw new RequestError(message, response.status)
  }
  const event = isObject(data) && 'event' in data ? data.event : data
  if (!isEvent(event)) throw new RequestError('Couldn’t read the event. Please reload the page.')
  return event
}

export function createEvent(title: string, startsAt: string, capacity: number) {
  return request('', post({ title, startsAt, capacity }))
}

export function getEvent(id: string, signal?: AbortSignal) {
  // Two fresh tabs must not receive different HttpOnly ownership cookies.
  // Hold the origin-wide lock until the browser has received the first response.
  const load = () => request(`/${encodeURIComponent(id)}`, { signal })
  return navigator.locks ? navigator.locks.request('seats:session', { signal }, load) : load()
}

export function register(id: string, name: string, email: string) {
  return request(`/${encodeURIComponent(id)}/registrations`, post({ name, email }))
}

export function withdraw(id: string, registrationId: string) {
  return request(`/${encodeURIComponent(id)}/registrations/${encodeURIComponent(registrationId)}`, { method: 'DELETE' })
}
