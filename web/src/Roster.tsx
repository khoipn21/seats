import type { Guest } from './api'

export function Roster({ guests, waiting = false }: { guests: Guest[]; waiting?: boolean }) {
  return (
    <section>
      <h2>{waiting ? 'Waitlist' : 'Going'} ({guests.length})</h2>
      {guests.length === 0 ? <p className="empty">No one yet</p> : (
        <ol>
          {guests.map((guest, index) => (
            <li key={index}>
              {waiting && <span className="rank">{index + 1}.</span>}
              <span><bdi>{guest.name}</bdi>{guest.registrationId && <small> (yours)</small>}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}
