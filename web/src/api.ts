import { noteServerTime } from './clock'

export type Guest = { name: string; registrationId?: string }

type Inline = { type: 'hardBreak' } | {
  type: 'text'
  text: string
  marks?: { type: 'bold' | 'italic' | 'underline' }[]
}

export type DescriptionBlock = { type: 'paragraph'; content?: Inline[] } | {
  type: 'orderedList' | 'bulletList'
  attrs?: { start?: number; type?: '1' | null }
  content: { type: 'listItem'; content: DescriptionBlock[] }[]
}

export type Description = { type: 'doc'; content: DescriptionBlock[] }

export type SeatEvent = {
  id: string
  title: string
  description?: Description | null
  thumbnail?: string
  startsAt: string
  capacity: number
  listed: boolean
  seatsLeft: number
  status: 'open' | 'paused' | 'canceled'
  revision: number
  version: number
  closed: boolean
  attendees: Guest[]
  waitlist: Guest[]
}

export type EventDetails = Pick<SeatEvent, 'title' | 'startsAt' | 'capacity' | 'description' | 'listed'>
export type EventSummary = Pick<SeatEvent, 'id' | 'title' | 'thumbnail' | 'startsAt' | 'capacity' | 'status' | 'closed' | 'listed'> & {
  confirmed: number
  waiting: number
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

function isInline(node: unknown): node is Inline {
  if (!isObject(node)) return false
  if (node.type === 'hardBreak') return true
  return node.type === 'text' && typeof node.text === 'string' && node.text.length > 0 &&
    (node.marks === undefined || (Array.isArray(node.marks) && node.marks.length <= 3 && node.marks.every((mark: unknown) =>
      isObject(mark) && (mark.type === 'bold' || mark.type === 'italic' || mark.type === 'underline'))))
}

function isBlock(node: unknown, depth: number): node is DescriptionBlock {
  if (!isObject(node)) return false
  if (node.type === 'paragraph') {
    return node.content === undefined || (Array.isArray(node.content) && node.content.every(isInline))
  }
  if (depth >= 3 || (node.type !== 'bulletList' && node.type !== 'orderedList')) return false
  if (node.attrs !== undefined) {
    if (node.type !== 'orderedList' || !isObject(node.attrs)) return false
    const { start, type } = node.attrs
    if (start !== undefined && !(typeof start === 'number' && Number.isInteger(start) && start >= 1 && start <= 9999)) return false
    if (type !== undefined && type !== null && type !== '1') return false
  }
  return Array.isArray(node.content) && node.content.length > 0 && node.content.every((item: unknown) =>
    isObject(item) && item.type === 'listItem' && Array.isArray(item.content) &&
    item.content[0]?.type === 'paragraph' && item.content.every((child: unknown) => isBlock(child, depth + 1)))
}

export function isDescription(value: unknown): value is Description {
  return isObject(value) && value.type === 'doc' && Array.isArray(value.content) &&
    value.content.length > 0 && value.content.every((block: unknown) => isBlock(block, 0))
}

function isEvent(value: unknown): value is SeatEvent {
  return isObject(value) && typeof value.id === 'string' && typeof value.title === 'string' &&
    (value.description == null || isDescription(value.description)) &&
    (value.thumbnail === undefined || typeof value.thumbnail === 'string') &&
    typeof value.listed === 'boolean' &&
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
  const timeout = AbortSignal.timeout(options.body instanceof FormData ? 100_000 : 12_000)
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
  return readEvent(isObject(data) && 'event' in data ? data.event : data)
}

export function readEvent(event: unknown) {
  if (!isEvent(event)) throw new RequestError('Couldn’t read the event. Please reload the page.')
  return event
}

export function eventWrite(method: 'POST' | 'PATCH', fields: object, thumbnail?: File): RequestInit {
  const payload = JSON.stringify(fields)
  const maxBytes = 64 * 1024
  // One UTF-16 code unit needs at most three UTF-8 bytes. Skip encoding short submissions.
  if (payload.length * 3 > maxBytes && new TextEncoder().encode(payload).length > maxBytes) {
    throw new RequestError('The event details are too large. Shorten the text or simplify the formatting.', 400)
  }
  if (!thumbnail) return { method, headers: { 'Content-Type': 'application/json' }, body: payload }
  const body = new FormData()
  body.append('event', payload)
  body.append('thumbnail', thumbnail)
  return { method, body }
}

export function createEvent(details: EventDetails, thumbnail?: File) {
  return request('', eventWrite('POST', details, thumbnail))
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
