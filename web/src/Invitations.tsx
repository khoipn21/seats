import { useState, type FormEvent } from 'react'
import { api, json } from './api'
import { privateError } from './Access'
import { CopyLink } from './CopyLink'
import { LiveStatus } from './LiveStatus'
import { useOrganizerStream } from './useOrganizerStream'

type Invitation = {
  id: string
  label: string
  expiresAt: string
  username: string
  status: 'pending' | 'active' | 'expired' | 'revoked'
}

type Link = { id: string; token: string; expiresAt: string }
const expiry = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'short' })
const status = { pending: 'Pending', active: 'Active', expired: 'Expired', revoked: 'Revoked' }
const path = '/api/invitations'

export function Invitations() {
  const [invitations, setInvitations] = useState<Invitation[]>()
  const [issued, setIssued] = useState<Link>()
  const [confirm, setConfirm] = useState<Invitation>()
  const [pending, setPending] = useState(false)
  const [notice, setNotice] = useState('')
  const [error, setError] = useState('')

  // Use the same cutoff timer as event starts. No one needs to write to
  // the database for a pending invitation to expire.
  let nextExpiry = issued?.expiresAt
  for (const invite of invitations ?? []) {
    if (invite.status === 'pending' && (!nextExpiry || Date.parse(invite.expiresAt) < Date.parse(nextExpiry))) {
      nextExpiry = invite.expiresAt
    }
  }
  const feed = useOrganizerStream<{ invitations: Invitation[] }>(path, ({ invitations }) => {
    setInvitations(invitations)
    // A read that predates creation can omit this link. Only a positive match
    // for a used, revoked or expired link should remove its one-time secret.
    setIssued(link => link && invitations.some(i => i.id === link.id && i.status !== 'pending') ? undefined : link)
    setConfirm(old => old && invitations.some(i => i.id === old.id && i.status === old.status) ? old : undefined)
  }, nextExpiry)

  async function create(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (pending || issued) return
    const form = e.currentTarget
    const label = String(new FormData(form).get('label')).trim()
    setPending(true)
    setConfirm(undefined)
    setNotice('')
    setError('')
    try {
      const link = await api<Link>(path, json('POST', { label }))
      setIssued(link)
      form.reset()
      if (feed.state !== 'live') await feed.refresh()
    } catch (err) {
      setError(privateError(err))
    } finally {
      setPending(false)
    }
  }

  async function revoke(invitation: Invitation) {
    if (pending) return
    setPending(true)
    setNotice('')
    setError('')
    try {
      await api<void>(`${path}/${encodeURIComponent(invitation.id)}`, { method: 'DELETE' })
      if (issued?.id === invitation.id) setIssued(undefined)
      setNotice(`Access revoked for ${invitation.label}.`)
      setConfirm(undefined)
      if (feed.state !== 'live') await feed.refresh()
    } catch (err) {
      setError(privateError(err))
    } finally {
      setPending(false)
    }
  }

  if (feed.unavailable) return (
    <>
      <title>Invitations unavailable · Seats</title>
      <h1>Invitations unavailable</h1>
      <p role="alert">{feed.unavailable}</p>
    </>
  )

  return (
    <>
      <title>Invitations · Seats</title>
      <div className="workspace-heading">
        <img src="/chairs.webp" alt="" />
        <div>
          <h1>Invitations</h1>
          <p className="note">Invite someone to host their own events. Each link works once and expires in seven days.</p>
        </div>
      </div>
      {issued ? (
        <section className="issued">
          <h2>Invitation ready</h2>
          <p className="note">Copy this private link now. You won’t see it again after copying or leaving this page. It expires {expiry.format(new Date(issued.expiresAt))}.</p>
          <div className="actions">
            <CopyLink path={`/organizer/invite#${issued.token}`} onInviteCopied={() => {
              setIssued(undefined); setNotice('Invite link copied. Share it privately with the organizer.')
            }} />
            <button onClick={() => setIssued(undefined)}>Dismiss link</button>
          </div>
        </section>
      ) : (
        <form className="invite-form" onSubmit={create} aria-busy={pending && !confirm}>
          <fieldset disabled={pending}>
            <label>Invite label<input name="label" required pattern=".*\S.*" title="Enter a label for this invitation." aria-describedby="label-help" autoComplete="off" /></label>
            <button className="primary" type="submit">{pending && !confirm ? 'Creating…' : 'Create invitation'}</button>
          </fieldset>
          <p className="note" id="label-help">Use a name you’ll recognize, up to 60 characters. Only you can see it.</p>
        </form>
      )}
      {notice && <p role="status" className="notice">{notice}</p>}
      {error && !confirm && <p role="alert">{error}</p>}
      <section className="invite-list">
        <div className="list-heading">
          <h2>Organizer access</h2>
          <LiveStatus state={feed.state} />
        </div>
        {feed.error && <p role="alert">{feed.error}</p>}
        {!invitations ? (!feed.error && <p role="status">Loading invitations…</p>) : invitations.length === 0 ? (
          <p className="note">No invitations yet. New links and active organizers will appear here.</p>
        ) : (
          <ol>
            {invitations.map(invite => {
              const revocable = invite.status === 'pending' || invite.status === 'active'
              const selected = confirm?.id === invite.id && confirm.status === invite.status
              return (
                <li key={invite.id}>
                  <div id={`invite-${invite.id}`}>
                    <bdi>{invite.label}</bdi>
                    {invite.username && <p className="note">@{invite.username}</p>}
                    {invite.status === 'pending' && <p className="note">Expires {expiry.format(new Date(invite.expiresAt))}</p>}
                  </div>
                  <span className={revocable ? 'current' : 'past'} role="status" aria-label={invite.label}>{status[invite.status]}</span>
                  {revocable && (
                    <button className="text-action" aria-expanded={selected} aria-describedby={`invite-${invite.id}`} disabled={pending}
                      onClick={() => { setConfirm(selected ? undefined : invite); setError(''); setNotice('') }}>
                      {selected ? 'Keep access' : 'Revoke access'}
                    </button>
                  )}
                  {selected && (
                    <div className="revocation" aria-busy={pending}>
                      <p className="note" id="revocation-warning">Revoke access for <bdi>{invite.username || invite.label}</bdi>? This disables the invitation and signs out anyone who used it. They’ll lose access to their events. This can’t be undone.</p>
                      <button className="danger" disabled={pending} aria-describedby="revocation-warning" onClick={() => void revoke(invite)}>
                        {pending ? 'Revoking…' : 'Confirm revocation'}
                      </button>
                      {error && <p role="alert">{error}</p>}
                    </div>
                  )}
                </li>
              )
            })}
          </ol>
        )}
      </section>
    </>
  )
}
