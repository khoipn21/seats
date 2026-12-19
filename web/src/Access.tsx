import { useState, type FormEvent } from 'react'
import { api, errorMessage, json, RequestError } from './api'

export type Session = { username: string; role: 'owner' | 'organizer' }

export const accountChanges = typeof BroadcastChannel === 'function' ? new BroadcastChannel('seats:account') : undefined

function accountChanged(destination: string) {
  accountChanges?.postMessage('changed')
  location.replace(destination)
}

// Only use this on authenticated requests, never on a failed password attempt.
export function privateError(err: unknown) {
  if (err instanceof RequestError && (err.status === 401 || err.status === 403)) {
    location.replace('/organizer')
    return 'Your session has ended. Sign in again.'
  }
  return errorMessage(err)
}

export function SignOut({ username }: { username: string }) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  async function signOut() {
    if (pending) return
    setPending(true)
    setError('')
    try {
      await api<void>('/api/session', { method: 'DELETE' })
      accountChanged('/organizer')
    } catch (err) {
      setError(privateError(err))
      setPending(false)
    }
  }

  return (
    <div className="account">
      <span title={username}>@{username}</span>
      <button disabled={pending} onClick={signOut}>{pending ? 'Signing out…' : 'Sign out'}</button>
      {error && <p role="alert">{error}</p>}
    </div>
  )
}

export function Access({ token, returnTo = '/organizer' }: { token?: string; returnTo?: string }) {
  const redeem = token !== undefined
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (pending) return
    const form = new FormData(e.currentTarget)
    const username = String(form.get('username')).trim()
    const password = String(form.get('password'))
    if (redeem) {
      if (!/^[a-zA-Z0-9_-]{3,32}$/.test(username)) {
        setError('Use 3 to 32 letters, numbers, dashes or underscores for your username.')
        return
      }
      const size = new TextEncoder().encode(password).length
      if (size < 12 || size > 72) {
        setError('Choose a password of 12 to 72 bytes. Some characters take more than one byte.')
        return
      }
    }
    setPending(true)
    setError('')
    try {
      if (redeem) await api<Session>('/api/invitations/redeem', json('POST', { token, username, password }))
      else await api<Session>('/api/session', json('POST', { username, password }))
      accountChanged(returnTo)
    } catch (err) {
      setError(errorMessage(err))
      setPending(false)
    }
  }

  if (redeem && !token) return (
    <>
      <title>Invitation incomplete · Seats</title>
      <h1>Invitation incomplete</h1>
      <p className="content">Reopen the full link you received or ask the site owner for a new invitation.</p>
    </>
  )

  const heading = redeem ? 'Create account' : 'Organizer sign in'
  return (
    <>
      <title>{`${heading} · Seats`}</title>
      <h1>{heading}</h1>
      <div className="content">
        <p className="intro">{redeem ? 'You’ve been invited to host events on Seats. Choose a username and password to get started.' : 'Manage your events, guest lists and waitlists.'}</p>
        <form method="post" onSubmit={submit} aria-busy={pending}>
          <fieldset disabled={pending}>
            <label>Username<input name="username" autoComplete="username" autoCapitalize="none" spellCheck={false} required aria-describedby={redeem ? 'username-help' : undefined} /></label>
            {redeem && <p className="note" id="username-help">Use 3 to 32 letters (A–Z), numbers, dashes or underscores. Case doesn’t matter.</p>}
            <label>Password<input type="password" name="password" autoComplete={redeem ? 'new-password' : 'current-password'} required aria-describedby={redeem ? 'password-help' : undefined} /></label>
            {redeem && <p className="note" id="password-help">Use 12 to 72 bytes. English letters and numbers each count as one byte.</p>}
            {error && <p role="alert">{error}</p>}
            <button type="submit" className="primary">{redeem ? (pending ? 'Creating…' : 'Create account') : (pending ? 'Signing in…' : 'Sign in')}</button>
          </fieldset>
        </form>
        {!redeem && <p className="note">Organizer accounts are by invitation. Joining an event? Use the link your host shared. Guests don’t need an account.</p>}
      </div>
    </>
  )
}
