import { useState } from 'react'

export function CopyLink({ path, onInviteCopied }: { path: string; onInviteCopied?: () => void }) {
  const [state, setState] = useState<'idle' | 'pending' | 'copied' | 'manual'>('idle')
  const link = location.origin + path

  async function copy() {
    setState('pending')
    try {
      await navigator.clipboard.writeText(link)
      setState('copied')
      onInviteCopied?.()
    } catch {
      setState('manual')
    }
  }

  return (
    <div className="share" aria-live="polite">
      <button type="button" onClick={copy} disabled={state === 'pending'}>
        <svg viewBox="0 0 24 24" aria-hidden="true">
          <path d="M10 13a5 5 0 0 0 7.5.5l3-3a5 5 0 0 0-7-7L11.8 5M14 11a5 5 0 0 0-7.5-.5l-3 3a5 5 0 0 0 7 7l1.7-1.5" />
        </svg>
        {state === 'copied' ? 'Link copied' : state === 'pending' ? 'Copying…' : onInviteCopied ? 'Copy invite link' : 'Copy link'}
      </button>
      {state === 'manual' && (
        <label className="note">Copy this link manually:
          <input readOnly autoFocus autoComplete="off" value={link} onFocus={e => e.currentTarget.select()}
            onCopy={e => {
              const input = e.currentTarget
              // Let the browser copy the selection before removing the invitation.
              if (onInviteCopied && input.selectionStart === 0 && input.selectionEnd === link.length) {
                window.setTimeout(onInviteCopied, 0)
              }
            }} />
        </label>
      )}
    </div>
  )
}
