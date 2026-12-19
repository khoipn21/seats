import { useImperativeHandle, useMemo, useRef, type Ref } from 'react'
import { EditorContent, useEditor, type JSONContent, type UseEditorOptions } from '@tiptap/react'
import StarterKit from '@tiptap/starter-kit'
import { isDescription, RequestError, type Description } from './api'

const limit = 5000
const extensions = [StarterKit.configure({
  blockquote: false, code: false, codeBlock: false, heading: false, horizontalRule: false,
  link: false, strike: false, dropcursor: false, gapcursor: false, trailingNode: false,
})]
const editorProps: UseEditorOptions['editorProps'] = {
  attributes: {
    class: 'rich-text', role: 'textbox', 'aria-label': 'Description',
    'aria-multiline': 'true', 'aria-describedby': 'description-count',
  },
  transformPastedText: text => text.replaceAll('\t', ' '),
  handleDOMEvents: {
    // A paragraph in the third list is seven levels deep (list, item, ... paragraph).
    // At that point leave Tab to the browser instead of indenting beyond the limit.
    keydown: (view, event) => event.key === 'Tab' && !event.shiftKey && view.state.selection.$from.depth >= 7,
  },
}

const formats = [
  ['Bold', 'bold', 'toggleBold', <b>B</b>],
  ['Italic', 'italic', 'toggleItalic', <em>I</em>],
  ['Underline', 'underline', 'toggleUnderline', <u>U</u>],
  ['Bulleted list', 'bulletList', 'toggleBulletList', (
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M9 5h12M9 12h12M9 19h12M3 5h1M3 12h1M3 19h1" /></svg>
  )],
  ['Numbered list', 'orderedList', 'toggleOrderedList', (
    <svg viewBox="0 0 24 24" aria-hidden="true"><path d="M10 7h11M10 17h11M3 5l2-1v6m-2 0h4M3 15a2 2 0 1 1 3 2l-3 3h4" /></svg>
  )],
] as const

// Pasted lists may have letter, roman numeral or unsupported start attributes.
// Keep decimal numbering and text marks only, on the JSON snapshot (not the editor state).
function clean(node: JSONContent) {
  if (node.text?.includes('\t')) node.text = node.text.replaceAll('\t', ' ')
  if (node.type === 'hardBreak') delete node.marks
  if (node.type === 'orderedList') {
    const start: unknown = node.attrs?.start
    if (typeof start === 'number' && Number.isInteger(start) && start > 1 && start <= 9999) node.attrs = { start }
    else delete node.attrs
  }
  node.content?.forEach(clean)
}

function characterCount(text: string) {
  let count = 0
  for (let i = 0; i < text.length; i++) {
    if (text.codePointAt(i)! > 0xffff) i++
    count++
  }
  return count
}

export type DescriptionInput = { read: () => Description | null | undefined }

type Props = { initial?: Description | null; ref: Ref<DescriptionInput> }

export default function DescriptionEditor({ initial, ref }: Props) {
  const changed = useRef(false)
  const editor = useEditor({
    extensions, editorProps, content: initial ?? null, injectCSS: false,
    shouldRerenderOnTransaction: true,
    onUpdate() { changed.current = true },
  })
  const doc = editor.state.doc
  const count = useMemo(() => characterCount(doc.textContent), [doc])

  // Keep the live ProseMirror document, selection and undo history local to the draft.
  // Only serialize on submit, and omit untouched descriptions even on existing events.
  useImperativeHandle(ref, () => ({
    read() {
      if (!changed.current) return undefined
      if (!editor.state.doc.textContent.trim()) return null
      if (count > limit) throw new RequestError('Shorten the description to 5,000 characters or fewer.')
      const value = editor.getJSON()
      clean(value)
      if (!isDescription(value)) throw new RequestError('Use at most three levels of lists in the description.')
      return value
    },
  }), [editor, count])

  return (
    <>
      <div className="description-editor">
        <div className="formatting" role="group" aria-label="Description formatting">
          {formats.map(([name, format, command, icon]) => (
            <button key={format} type="button" title={name} aria-label={name} aria-pressed={editor.isActive(format)}
              onMouseDown={e => e.preventDefault()} onClick={() => editor.chain().focus()[command]().run()}>
              {icon}
            </button>
          ))}
        </div>
        <EditorContent editor={editor} />
      </div>
      <p id="description-count" className={count > limit ? 'description-count danger' : 'description-count note'}>
        {count.toLocaleString('en-US')} / 5,000 characters
      </p>
    </>
  )
}
