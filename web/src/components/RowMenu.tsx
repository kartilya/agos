// The menu a right-click, or the keyboard's menu key, opens on a torrent row.
// It holds what the bar for the selection holds, at the pointer. The row is
// selected first, so the bar says the same thing and stays the way to reach
// these actions by touch, where a long press selects the row instead.
//
// A popover at a point: a zero-size anchor is moved to the pointer and the
// popover is tethered to it, so the browser flips it at the screen's edges.
// Without anchor positioning the place is worked out here.
import { Fragment, useEffect, useId, useLayoutEffect, useRef, type KeyboardEvent, type PointerEvent } from 'react'
import { Icon, type IconName } from '../app/icons'
import type { BulkChoice } from './BulkBar'

export type RowChoice = BulkChoice
export interface RowMenuItem {
  id: RowChoice
  text: string
  icon: IconName
  danger?: boolean
  /** A rule above this item. */
  rule?: boolean
}

/** Whether this browser can show the menu. Where it can't, a right-click keeps the browser's own. */
export const canRowMenu = () => typeof HTMLElement !== 'undefined' && 'popover' in HTMLElement.prototype && typeof HTMLElement.prototype.showPopover === 'function'
// Arrow keys between the items are the browser's where it has focusgroup, and ours where it doesn't.
const nativeGroup = () => 'focusGroup' in HTMLElement.prototype
const anchored = () => typeof CSS !== 'undefined' && !!CSS.supports?.('position-area: block-end')
const EDGE = 8

export function RowMenu({
  x, y, label, heading, items, onChoose, onClose,
}: {
  /** Where the pointer was, in the viewport. */
  x: number
  y: number
  /** The menu's name: what it acts on. */
  label: string
  /** Shown above the items when the menu acts on more than one torrent. */
  heading?: string
  items: readonly RowMenuItem[]
  onChoose: (c: RowChoice) => void
  onClose: () => void
}) {
  const pop = useRef<HTMLDivElement>(null)
  const anchor = useRef<HTMLSpanElement>(null)
  const group = useRef<HTMLDivElement>(null)
  const name = `--rowmenu-${useId().replace(/[^a-zA-Z0-9]/g, '')}`
  const native = nativeGroup()
  const closed = useRef(onClose)
  const hideRef = useRef(() => {})
  useEffect(() => {
    closed.current = onClose
  })

  useLayoutEffect(() => {
    const el = pop.current
    const at = anchor.current
    if (!el || !at) return
    // Focus goes back where it was (the row) when the menu closes without a choice.
    const before = document.activeElement as HTMLElement | null
    at.style.left = `${x}px`
    at.style.top = `${y}px`
    if (anchored()) {
      // Named, as well as passed as the source: not every browser with anchor positioning takes the source.
      at.style.setProperty('anchor-name', name)
      el.style.setProperty('position-anchor', name)
    }
    try {
      el.showPopover({ source: at } as Parameters<HTMLElement['showPopover']>[0])
    } catch {
      el.showPopover()
    }
    if (!anchored()) {
      const r = el.getBoundingClientRect()
      const left = x + r.width > window.innerWidth - EDGE ? Math.max(EDGE, x - r.width) : x
      const top = y + r.height > window.innerHeight - EDGE ? Math.max(EDGE, y - r.height) : y
      el.style.left = `${left}px`
      el.style.top = `${top}px`
    }
    group.current?.querySelector<HTMLElement>('button')?.focus({ preventScroll: true })

    let open = true
    const hide = () => {
      if (open) el.hidePopover()
    }
    const onToggle = (e: Event) => {
      if ((e as ToggleEvent).newState !== 'closed') return
      open = false
      if (el.contains(document.activeElement) || document.activeElement === document.body) {
        if (before?.isConnected) before.focus({ preventScroll: true })
      }
      closed.current()
    }
    hideRef.current = hide
    el.addEventListener('toggle', onToggle)
    // The list moving under a menu that stays put would leave it pointing at another row.
    window.addEventListener('scroll', hide, { capture: true, passive: true })
    window.addEventListener('resize', hide)
    return () => {
      el.removeEventListener('toggle', onToggle)
      window.removeEventListener('scroll', hide, { capture: true })
      window.removeEventListener('resize', hide)
    }
  }, [x, y, name])

  const enabled = () => [...(group.current?.querySelectorAll<HTMLElement>('button') ?? [])]
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Tab') {
      // Tab leaves the menu: it closes, focus returns to the row, and the key carries on from there.
      hideRef.current()
      return
    }
    const all = enabled()
    const i = all.indexOf(document.activeElement as HTMLElement)
    let to = -1
    if (e.key === 'Home') to = 0
    else if (e.key === 'End') to = all.length - 1
    else if (!native && e.key === 'ArrowDown') to = (i + 1) % all.length
    else if (!native && e.key === 'ArrowUp') to = (i - 1 + all.length) % all.length
    if (to < 0) return
    e.preventDefault()
    e.stopPropagation()
    all[to]?.focus({ preventScroll: true })
  }
  // Hover follows focus, so the pointer and the arrow keys never mark two items.
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    const b = (e.target as HTMLElement).closest('button')
    if (b && b !== document.activeElement) b.focus({ preventScroll: true })
  }
  const choose = (id: RowChoice) => {
    hideRef.current()
    onChoose(id)
  }

  return (
    <>
      <span ref={anchor} className="rowmenu-anchor" />
      <div ref={pop} popover="auto" className="rowmenu">
        {heading && <p className="rm-head">{heading}</p>}
        <div
          ref={group}
          {...({ focusgroup: 'menu nomemory' } as object)}
          role={native ? undefined : 'menu'}
          aria-label={label}
          onKeyDown={onKeyDown}
          onPointerMove={onPointerMove}
        >
          {items.map((it) => (
            <Fragment key={it.id}>
              {it.rule && <hr />}
              <button type="button" role={native ? undefined : 'menuitem'} className={it.danger ? 'danger' : undefined} onClick={() => choose(it.id)}>
                <Icon name={it.icon} />
                {it.text}
              </button>
            </Fragment>
          ))}
        </div>
      </div>
    </>
  )
}
