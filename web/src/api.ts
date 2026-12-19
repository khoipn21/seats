import { noteServerTime } from './clock'

export type Guest = { name: string; registrationId?: string }

export type SeatEvent = {
  id: string
  title: string
  startsAt: string
  capacity: number
  seatsLeft: number
  status: 'open' | 'paused' | 'canceled'
  revision: number
  version: number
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
    (value.status === 'open' || value.status === 'paused' || value.status === 'canceled') &&
    Number.isSafeInteger(value.revision) && Number.isSafeInteger(value.version) &&
    typeof value.closed === 'boolean' && isRoster(value.attendees) && isRoster(value.waitlist)
}

export function json(method: string, body: object): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

// Keep the original page identity even while a replacement page is loading.
let pageOrganizer: string | undefined

export function bindOrganizer(username: string) {
  pageOrganizer ??= username
}

function organizerRequest(path: string, method = 'GET') {
  if (path === '/api/session') return method !== 'POST'
  if (path === '/api/events') return method === 'POST'
  if (path.startsWith('/api/invitations/')) return method === 'DELETE'
  return path === '/api/invitations' || path.startsWith('/api/organizer/events')
}

export async function api<T>(path: string, options: RequestInit = {}): Promise<T> {
  // A stalled read must not hold up later invalidations indefinitely.
  const timeout = AbortSignal.timeout(12_000)
  const signal = options.signal ? AbortSignal.any([options.signal, timeout]) : timeout
  const init: RequestInit = { cache: 'no-store', ...options, signal }
  if (organizerRequest(path, options.method)) {
    if (!pageOrganizer) throw new RequestError('Sign in to continue.', 401)
    init.headers = new Headers(options.headers)
    init.headers.set('X-Seats-Organizer', pageOrganizer)
  }
  let response: Response | undefined
  let data: unknown
  const failed = 'Seats couldn’t complete that request. Please try again.'
  try {
    response = await fetch(path, init)
    noteServerTime(response)
    if (response.status === 204) return undefined as T
    data = await response.json()
  } catch {
    if (response && !response.ok) throw new RequestError(failed, response.status)
    throw new RequestError('No response from Seats. Check your connection and try again.')
  }
  if (!response.ok) {
    const message = isObject(data) && typeof data.error === 'string' ? data.error : failed
    throw new RequestError(message, response.status)
  }
  return data as T
}

// Every successful write returns a fresh, personalized snapshot. A signup wraps it in `event`.
async function request(path: string, options: RequestInit): Promise<SeatEvent> {
  const data = await api<unknown>(`/api/events${path}`, options)
  const event = isObject(data) && 'event' in data ? data.event : data
  if (!isEvent(event)) throw new RequestError('Couldn’t read the event. Please reload the page.')
  return event
}

export function createEvent(title: string, startsAt: string, capacity: number) {
  return request('', json('POST', { title, startsAt, capacity }))
}

let sessionReady = false

export function getEvent(id: string, signal?: AbortSignal) {
  // Only the first successful read can establish the HttpOnly ownership cookie.
  // Coordinate fresh tabs without making every live update wait on other tabs.
  const load = () => request(`/${encodeURIComponent(id)}`, { signal })
  if (sessionReady || !navigator.locks) return load()
  return navigator.locks.request('seats:session', { signal }, async () => {
    const event = await load()
    sessionReady = true
    return event
  })
}

export function register(id: string, name: string, email: string) {
  return request(`/${encodeURIComponent(id)}/registrations`, json('POST', { name, email }))
}

export function withdraw(id: string, registrationId: string) {
  return request(`/${encodeURIComponent(id)}/registrations/${encodeURIComponent(registrationId)}`, { method: 'DELETE' })
}
