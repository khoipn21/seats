import { useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/geist/wght.css'
import './style.css'
import './organizer.css'
import chair from './chair.svg'
import { api, bindOrganizer, errorMessage } from './api'
import { Access, accountChanges, SignOut, type Session } from './Access'
import { Poster } from './EventContent'
import { CreateEvent } from './CreateEvent'
import { EventDirectory } from './EventDirectory'
import { EventPage } from './EventPage'
import { MyEvents, ManageEvent } from './OrganizerEvents'
import { Invitations } from './Invitations'

const path = location.pathname
const home = path === '/'
const eventPage = path.startsWith('/e/')
const guest = home || eventPage
const invite = path === '/organizer/invite'
const managing = path.match(/^\/organizer\/events\/([a-zA-Z0-9_-]+)$/)

function Header({ session }: { session?: Session | null }) {
  const signedIn = guest ? null : session
  return (
    <header className={signedIn ? 'host-header' : eventPage ? 'event-header' : undefined}>
      <a className="wordmark" href="/"><img src={chair} alt="" />Seats</a>
      {signedIn ? (
        <>
          <nav aria-label="Organizer">
            <a href="/organizer" aria-current={path === '/organizer' ? 'page' : undefined}>My events</a>
            {signedIn.role === 'owner' && (
              <a href="/organizer/invitations" aria-current={path === '/organizer/invitations' ? 'page' : undefined}>Invitations</a>
            )}
          </nav>
          <SignOut username={signedIn.username} />
        </>
      ) : guest || invite ? (
        <nav className="guest-nav" aria-label="Guest">
          {eventPage && <a href="/">All events</a>}
          <a href="/organizer">{session ? 'My events' : 'Organizer sign in'}<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 19 19 5M6 5h13v13" /></svg></a>
        </nav>
      ) : (
        <a href="/">All events<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 19 19 5M6 5h13v13" /></svg></a>
      )}
    </header>
  )
}

function Organizer({ session, error }: { session?: Session | null; error: string }) {
  if (session === undefined) return (
    <Poster>
      <title>Organizer · Seats</title>
      <h1>Organizer</h1>
      <div className="content">
        {error ? <><p role="alert">{error}</p><a className="text-action" href={path}>Try again</a></> : <p role="status">Loading…</p>}
      </div>
    </Poster>
  )
  if (!session) return <Poster><Access returnTo={path} /></Poster>
  if (path === '/organizer/new') return <Poster><CreateEvent /></Poster>
  if (path === '/organizer/invitations' && session.role !== 'owner') return (
    <Poster>
      <title>Owner access required · Seats</title>
      <h1>Owner access required</h1>
      <p className="content">Only the site owner can invite organizers.</p>
    </Poster>
  )
  return (
    <main className="workspace">
      {path === '/organizer/invitations' ? <Invitations /> : managing ? <ManageEvent id={managing[1]} /> : <MyEvents />}
    </main>
  )
}

function App() {
  const [session, setSession] = useState<Session | null>()
  const [error, setError] = useState('')

  useEffect(() => {
    let request: AbortController | undefined
    let previous: Session | null | undefined
    async function identify() {
      request?.abort()
      request = new AbortController()
      const { signal } = request
      try {
        const { session } = await api<{ session: Session | null }>('/api/viewer', { signal })
        if (signal.aborted) return
        // Don't carry a private page or a draft across accounts in different tabs.
        if (!guest && previous !== undefined && previous?.username !== session?.username) {
          setSession(undefined)
          location.replace(previous ? '/organizer' : path)
          return
        }
        if (!guest && !session && path !== '/organizer') history.replaceState(null, '', '/organizer')
        if (!guest && session) bindOrganizer(session.username)
        previous = session
        setSession(session)
        setError('')
      } catch (err) {
        if (!signal.aborted) setError(errorMessage(err))
      }
    }
    const resume = () => { if (!document.hidden) void identify() }
    const accountChanged = () => {
      // Hide private data until the server confirms who now owns the cookie.
      if (!guest && previous) setSession(undefined)
      void identify()
    }
    accountChanges?.addEventListener('message', accountChanged)
    void identify()
    document.addEventListener('visibilitychange', resume)
    return () => {
      request?.abort()
      accountChanges?.removeEventListener('message', accountChanged)
      document.removeEventListener('visibilitychange', resume)
    }
  }, [])

  return (
    <>
      <Header session={session} />
      {home ? <EventDirectory /> : eventPage ? <EventPage /> : <Organizer session={session} error={error} />}
    </>
  )
}

// A back/forward restoration can otherwise show old ownership or a pending form.
window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload()
})

const root = createRoot(document.getElementById('root')!)
if (invite) {
  let invitation = 0
  function openInvitation() {
    // Never send the fragment in a URL or store it in history, markup or a form field.
    const token = location.hash.slice(1)
    history.replaceState(null, '', path)
    root.render(<><Header /><Poster><Access key={++invitation} token={token} /></Poster></>)
  }
  openInvitation()
  window.addEventListener('hashchange', openInvitation)
} else {
  root.render(<App />)
}
