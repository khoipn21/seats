import { useState } from 'react'
import { createRoot } from 'react-dom/client'
import '@fontsource-variable/geist/wght.css'
import './style.css'
import chair from './chair.svg'
import { CreateEvent } from './CreateEvent'
import { EventPage } from './EventPage'

function CopyLink() {
  const [state, setState] = useState<'idle' | 'pending' | 'copied' | 'manual'>('idle')
  const link = location.origin + location.pathname

  async function copy() {
    setState('pending')
    try {
      await navigator.clipboard.writeText(link)
      setState('copied')
    } catch {
      setState('manual')
    }
  }

  return (
    <div className="share">
      <button onClick={copy} disabled={state === 'pending'}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7L11.8 5M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.5" />
        </svg>
        <span role="status">{state === 'copied' ? 'Link copied' : state === 'pending' ? 'Copying…' : 'Copy link'}</span>
      </button>
      {state === 'manual' && (
        <label className="note">Copy this link manually:
          <input readOnly autoFocus value={link} onFocus={e => e.currentTarget.select()} />
        </label>
      )}
    </div>
  )
}

function App() {
  const creating = location.pathname === '/'
  return (
    <>
      <header>
        <a className="wordmark" href="/"><img src={chair} alt="" />Seats</a>
        {creating ? (
          <a href="/e/demo">View demo<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 19 19 5M6 5h13v13" /></svg></a>
        ) : (
          <a href="/"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h18M12 3v18" /></svg>Create event</a>
        )}
      </header>
      <main>
        <div className="poster">
          <img className="print" src="/chairs.webp" alt="" />
          {!creating && <CopyLink />}
        </div>
        <div className="page">
          {creating ? <CreateEvent /> : <EventPage />}
        </div>
      </main>
    </>
  )
}

// A back/forward restoration can otherwise show old ownership or a pending form.
window.addEventListener('pageshow', event => {
  if (event.persisted) location.reload()
})

createRoot(document.getElementById('root')!).render(<App />)
