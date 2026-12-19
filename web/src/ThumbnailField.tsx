import { useEffect, useRef, useState } from 'react'
import type { SeatEvent } from './api'
import { Thumbnail } from './EventContent'

const formats = ['image/jpeg', 'image/png', 'image/webp']

type Props = {
  initial?: Pick<SeatEvent, 'id' | 'thumbnail'>
  onChange: (file?: File | null) => void
}

export function ThumbnailField({ initial, onChange }: Props) {
  const input = useRef<HTMLInputElement>(null)
  const [preview, setPreview] = useState<string | null>()
  const [error, setError] = useState('')
  const hasImage = preview || (preview === undefined && initial?.thumbnail)

  useEffect(() => () => {
    if (preview) URL.revokeObjectURL(preview)
  }, [preview])

  function validate(message: string) {
    input.current?.setCustomValidity(message)
    setError(message)
  }

  function choose(file?: File | null) {
    if (file && !formats.includes(file.type)) return validate('Choose a JPEG, PNG or WebP image.')
    if (file && file.size > 5 * 1024 * 1024) return validate('Choose an image no larger than 5 MiB.')
    validate('')
    setPreview(file ? URL.createObjectURL(file) : file)
    onChange(file)
  }

  return (
    <div>
      <div className="field-label">Event thumbnail <span>Optional</span></div>
      <div className="thumbnail-row">
        {preview ? (
          <img key={preview} className="thumbnail" src={preview} alt="Thumbnail preview"
            onLoad={({ currentTarget: image }) => {
              if (image.naturalWidth * image.naturalHeight > 20_000_000) validate('Choose an image no larger than 20 megapixels.')
              else if (Math.max(image.naturalWidth, image.naturalHeight) > 8192) validate('Choose an image up to 8,192 pixels per side.')
            }}
            onError={() => validate('We couldn’t read this image. Choose another JPEG, PNG or WebP file.')} />
        ) : <Thumbnail event={preview === undefined ? initial : undefined} />}
        <div>
          <div className="thumbnail-actions">
            <label className="choose-thumbnail">
              {hasImage ? 'Change image' : 'Choose image'}
              <input ref={input} type="file" accept={formats.join(',')} aria-label="Event thumbnail"
                aria-describedby={error ? 'thumbnail-error' : 'thumbnail-tip'} aria-invalid={!!error}
                onChange={e => {
                  const file = e.currentTarget.files?.[0]
                  e.currentTarget.value = '' // Allow choosing the same file again after a removal or error.
                  if (file) choose(file)
                }} />
            </label>
            {hasImage && <button className="text-action" type="button" onClick={() => choose(null)}>Remove thumbnail</button>}
            {(error || (preview === null && initial?.thumbnail)) && (
              <button className="text-action" type="button" onClick={() => choose()}>
                {initial?.thumbnail ? 'Restore original' : 'Use default image'}
              </button>
            )}
          </div>
          <p className="note" id="thumbnail-tip">JPEG, PNG or WebP up to 5 MiB. Shown as a square.</p>
        </div>
      </div>
      {error && <p id="thumbnail-error" role="alert">{error}</p>}
    </div>
  )
}
