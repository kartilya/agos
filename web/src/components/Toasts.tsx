// Short messages after something happens. A success fades after a while (it
// waits while a pointer or focus is on it); a failure stays until closed. They
// all land in one region so a screen reader can find them in the same place.
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Icon } from '../app/icons'

export interface ToastInput {
  text: string
  tone?: 'ok' | 'bad'
  /** A shortcut for something the screen already offers, such as Undo. */
  action?: { label: string; run: () => void }
}
interface Item extends ToastInput {
  id: number
}
type Show = (t: ToastInput) => void

const ToastContext = createContext<Show | null>(null)
export function useToast(): Show {
  const s = useContext(ToastContext)
  if (!s) throw new Error('Wrap the app in <ToastProvider>.')
  return s
}

const LIFETIME = 10_000
const MAC = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)
const SHORTCUT = MAC ? '⌘Z' : 'Ctrl+Z'

function Toast({ item, onDone }: { item: Item; onDone: (id: number, focusNext: boolean) => void }) {
  const [hover, setHover] = useState(false)
  const [focus, setFocus] = useState(false)
  const held = hover || focus
  const sticky = item.tone === 'bad'
  useEffect(() => {
    if (sticky || held) return
    const t = setTimeout(() => onDone(item.id, false), LIFETIME)
    return () => clearTimeout(t)
  }, [sticky, held, item.id, onDone])
  return (
    <div
      className="toast"
      data-tone={item.tone ?? 'ok'}
      data-toast={item.id}
      onMouseEnter={() => setHover(true)}
      onMouseLeave={() => setHover(false)}
      onFocus={() => setFocus(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setFocus(false)
      }}
    >
      <span className="msg">{item.text}</span>
      {item.action && (
        <button
          type="button"
          className="btn sm ghost"
          aria-keyshortcuts="Control+Z Meta+Z"
          onClick={() => {
            item.action?.run()
            onDone(item.id, true)
          }}
        >
          {item.action.label}
          <kbd aria-hidden="true">{SHORTCUT}</kbd>
        </button>
      )}
      <button type="button" className="x" aria-label="Close notification" onClick={() => onDone(item.id, true)}>
        <Icon name="x" />
      </button>
    </div>
  )
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<Item[]>([])
  const next = useRef(1)
  const region = useRef<HTMLDivElement>(null)
  const before = useRef<Element | null>(null) // where focus was before it went into a toast

  const latest = useRef<Item | undefined>(undefined)
  useEffect(() => {
    latest.current = [...items].reverse().find((i) => i.action)
  }, [items])
  const show = useCallback<Show>((t) => {
    const item = { ...t, id: next.current++ }
    if (item.action) latest.current = item // at once, not after the next render, so a key pressed now finds it
    setItems((l) => [...l, item].slice(-4))
  }, [])
  const done = useCallback((id: number, focusNext: boolean) => {
    // A toast that is going must not answer Ctrl+Z, even before React has drawn it gone.
    if (latest.current?.id === id) latest.current = undefined
    const el = region.current
    const inside = !!el?.contains(document.activeElement)
    setItems((l) => l.filter((i) => i.id !== id))
    // Closing a toast that has focus must not drop focus on the page: go to the
    // next toast, else back to where it was.
    if (focusNext && inside) {
      queueMicrotask(() => {
        const other = el?.querySelector<HTMLElement>('.toast button')
        if (other) other.focus()
        else if (before.current instanceof HTMLElement && before.current.isConnected) before.current.focus()
      })
    }
  }, [])

  // Ctrl or Cmd+Z runs the newest toast's action (Undo) from anywhere but a text field.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.repeat || e.key.toLowerCase() !== 'z' || !(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey) return
      const t = e.target as HTMLElement | null
      if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return
      if (document.querySelector('dialog[open]')) return
      const item = latest.current
      if (!item?.action) return
      e.preventDefault()
      latest.current = undefined // synchronously: a second press before the next render finds nothing
      item.action.run()
      done(item.id, true)
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [done])

  return (
    <ToastContext.Provider value={useMemo(() => show, [show])}>
      {children}
      <div
        className="toasts"
        role="region"
        aria-label="Notifications"
        ref={region}
        onFocus={(e) => {
          if (!region.current?.contains(e.relatedTarget as Node)) before.current = e.relatedTarget
        }}
      >
        <div aria-live="polite">
          {items.map((i) => (
            <Toast key={i.id} item={i} onDone={done} />
          ))}
        </div>
      </div>
    </ToastContext.Provider>
  )
}
