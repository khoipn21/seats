const encoder = new TextEncoder()

function authorized(request, token) {
  if (!token) return false
  const actual = encoder.encode(request.headers.get('Authorization') ?? '')
  const expected = encoder.encode(`Bearer ${token}`)
  return actual.byteLength === expected.byteLength
    ? crypto.subtle.timingSafeEqual(actual, expected)
    : !crypto.subtle.timingSafeEqual(actual, actual)
}

// Only the Seats server holds this credential. Never expose bucket listing,
// arbitrary keys, or unvalidated uploads to a browser.
export default {
  async fetch(request, env) {
    if (!authorized(request, env.R2_WORKER_TOKEN)) return new Response(null, { status: 401 })
    const path = new URL(request.url).pathname
    if (!/^\/[0-9a-f]{64}$/.test(path)) return new Response(null, { status: 404 })
    const key = `${path.slice(1)}.jpg`
    switch (request.method) {
      case 'PUT': {
        const size = Number(request.headers.get('Content-Length'))
        if (!request.body || !(size > 0 && size <= 5 * 1024 * 1024)) {
          return new Response(null, { status: 413 })
        }
        await env.THUMBNAILS.put(key, request.body, { httpMetadata: { contentType: 'image/jpeg' } })
        return new Response(null, { status: 204 })
      }
      case 'GET': {
        const image = await env.THUMBNAILS.get(key)
        if (!image) return new Response(null, { status: 404 })
        return new Response(image.body, {
          headers: { 'Content-Type': 'image/jpeg', 'Cache-Control': 'private, no-store' },
        })
      }
      case 'DELETE':
        await env.THUMBNAILS.delete(key)
        return new Response(null, { status: 204 })
      default:
        return new Response(null, { status: 405, headers: { Allow: 'GET, PUT, DELETE' } })
    }
  },
}
