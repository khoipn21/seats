// The device clock can be ahead of the event server. HTTP Date is rounded
// down to seconds; keep the closest lower bound, ignoring delayed responses.
let origin: number | undefined

export function noteServerTime(response: Response) {
  const date = Date.parse(response.headers.get('Date') ?? '')
  if (Number.isFinite(date)) origin = Math.max(origin ?? -Infinity, date - performance.now())
}

export function serverNow() {
  return origin === undefined ? Date.now() : origin + performance.now()
}
