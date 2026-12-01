// A button that copies a value. The bubble beside it is both what a sighted
// person sees and what a screen reader hears, for a copy that worked and one
// that did not.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Icon } from '../app/icons'

const SHOWN_MS = 2000
// VoiceOver skips a message equal to the last one from the same region, even
// after the region was emptied: a repeat gets a no-break space, which is not read.
let lastSaid = ''

interface Props {
  /** What goes on the clipboard. */
  text: string
  /** Names what is copied ("Copy info hash"): the name of the icon-only button. */
  label: string
  /** Visible words. With them the button is a text button and they are its name. */
  children?: ReactNode
}

export function CopyButton({ text, label, children }: Props) {
  const [said, setSaid] = useState<{ ok: boolean; words: string } | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])

  async function copy() {
    let ok = true
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      ok = false // no clipboard here, or permission refused
    }
    let words = ok ? 'Copied' : 'Copy failed'
    if (words === lastSaid) words += ' '
    lastSaid = words
    clearTimeout(timer.current)
    setSaid({ ok, words })
    timer.current = setTimeout(() => setSaid(null), SHOWN_MS)
  }

  return (
    <span className="copy">
      <button
        type="button"
        className={children ? 'btn sm' : 'copybtn'}
        aria-label={children ? undefined : label}
        title={children ? undefined : label}
        data-copied={said?.ok ? '' : undefined}
        data-failed={said && !said.ok ? '' : undefined}
        onClick={() => void copy()}
      >
        {children ?? <Icon name={said?.ok ? 'check' : 'copy'} />}
      </button>
      <span className="tip" role="status">
        {said?.words}
      </span>
    </span>
  )
}
