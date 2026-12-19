import { Fragment, useEffect, useState, type ReactNode } from 'react'
import type { Description, DescriptionBlock, SeatEvent } from './api'
import { CopyLink } from './CopyLink'

type Artwork = Pick<SeatEvent, 'id' | 'thumbnail'>
const chairs = '/chairs.webp'

export function Thumbnail({ event, poster, lazy }: { event?: Artwork; poster?: boolean; lazy?: boolean }) {
  const src = event?.thumbnail && typeof event.thumbnail === 'string'
    ? `/api/events/${encodeURIComponent(event.id)}/thumbnail/${encodeURIComponent(event.thumbnail)}`
    : chairs
  const [failed, setFailed] = useState<string>()
  useEffect(() => {
    if (!failed) return
    const retry = () => setFailed(undefined)
    window.addEventListener('online', retry)
    window.addEventListener('focus', retry)
    return () => {
      window.removeEventListener('online', retry)
      window.removeEventListener('focus', retry)
    }
  }, [failed])
  const visible = src === failed ? chairs : src
  return (
    <img key={visible} className={poster ? 'thumbnail print' : 'thumbnail'} src={visible} alt="" loading={lazy ? 'lazy' : undefined}
      onError={visible === chairs ? undefined : () => setFailed(src)} />
  )
}

export function Poster({ children, event, share }: { children: ReactNode; event?: Artwork; share?: boolean }) {
  return (
    <main>
      <div className="poster">
        <Thumbnail event={event} poster />
        {share && <CopyLink path={location.pathname} />}
      </div>
      <div className="page">{children}</div>
    </main>
  )
}

// Only the supported nodes have a rendering. Text and attributes never become markup.
function renderBlock(block: DescriptionBlock, index: number): ReactNode {
  if (block.type === 'paragraph') {
    return <p key={index}>{block.content?.map((node, i) => {
      if (node.type === 'hardBreak') return <br key={i} />
      let content: ReactNode = node.text
      for (const mark of node.marks ?? []) {
        if (mark.type === 'bold') content = <strong>{content}</strong>
        if (mark.type === 'italic') content = <em>{content}</em>
        if (mark.type === 'underline') content = <u>{content}</u>
      }
      return <Fragment key={i}>{content}</Fragment>
    })}</p>
  }
  const items = block.content.map((item, i) => <li key={i}>{item.content.map(renderBlock)}</li>)
  return block.type === 'orderedList'
    ? <ol key={index} start={block.attrs?.start}>{items}</ol>
    : <ul key={index}>{items}</ul>
}

export function EventDescription({ value }: { value?: Description | null }) {
  if (!value) return null
  return (
    <section className="event-description rich-text" aria-label="Event description" dir="auto">
      {value.content.map(renderBlock)}
    </section>
  )
}
