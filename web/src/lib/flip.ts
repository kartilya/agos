// When a list redraws itself (a torrent starts and leaves "Stopped", a sort
// changes, new rows arrive), the rows that stay slide from where they were to
// where they are now, and a row that is new to the screen fades in. A list
// that asks for it (`leave`) also shows a row on its way out: a copy of it
// fades where it was while the rest close the gap. Nothing moves when the
// person asked for less motion, or while a view transition is already carrying
// the screen.
import { useLayoutEffect, useRef, type RefObject } from 'react'
import { moving } from './transition'

interface Spot {
  x: number
  y: number
}
interface Kept extends Spot {
  el: HTMLElement
  w: number
  h: number
}
export interface FlipOptions {
  /** The data attribute that names a row: `hash` reads `data-hash`. */
  attr?: string
  /** Fade a copy of a row that left. For short lists whose rows leave one at a time. */
  leave?: boolean
}
const MS = 260
const LEAVE_MS = 200
/** More rows than this gone at once is a list being cut short, not a row leaving. */
const LEAVE_MAX = 3
const EASE = 'cubic-bezier(0.2, 0, 0, 1)'
const reducedMotion = () => !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

/** How far the element is drawn from its place right now by an animation of ours. */
function drift(el: HTMLElement): Spot {
  const t = getComputedStyle(el).translate
  if (!t || t === 'none') return { x: 0, y: 0 }
  const [x = 0, y = 0] = t.split(' ').map((n) => parseFloat(n) || 0)
  return { x, y }
}

/** A copy of a row that has left the list, drawn where it was and faded away. `box` must be a positioned element. */
function fadeOut(box: HTMLElement, was: Kept, attr: string) {
  const ghost = was.el.cloneNode(true) as HTMLElement
  delete ghost.dataset[attr]
  ghost.setAttribute('aria-hidden', 'true')
  ghost.inert = true
  const b = box.getBoundingClientRect()
  Object.assign(ghost.style, {
    position: 'absolute',
    left: `${was.x - (b.left + window.scrollX) - box.clientLeft}px`,
    top: `${was.y - (b.top + window.scrollY) - box.clientTop}px`,
    width: `${was.w}px`,
    height: `${was.h}px`,
    margin: '0',
    listStyle: 'none',
    boxSizing: 'border-box',
    pointerEvents: 'none',
  })
  // First in the box, so the rows closing the gap slide over it.
  box.prepend(ghost)
  const gone = () => ghost.remove()
  ghost.animate([{ opacity: 1, scale: 1 }, { opacity: 0, scale: 0.97 }], { duration: LEAVE_MS, easing: 'ease-in', fill: 'forwards' }).finished.then(gone, gone)
}

/**
 * Animate the rows inside `box` (`[data-hash]` unless `attr` says otherwise)
 * whenever a render leaves them in a different place. Scrolling a windowed
 * list does not count: its rows keep their place on the page.
 */
export function useFlip(box: RefObject<HTMLElement | null>, { attr = 'hash', leave = false }: FlipOptions = {}): void {
  const last = useRef(new Map<string, Kept>())
  const wide = useRef(0)
  const running = useRef(new WeakMap<HTMLElement, Animation>())
  // After every render: the list has no single value that says "the rows moved".
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const rows = [...el.querySelectorAll<HTMLElement>(`[data-${attr}]`)]
    const now = new Map<string, Kept>()
    const drifts = new Map<HTMLElement, Spot>()
    for (const row of rows) {
      const r = row.getBoundingClientRect()
      const d = running.current.has(row) ? drift(row) : { x: 0, y: 0 }
      drifts.set(row, d)
      now.set(row.dataset[attr]!, { el: row, x: r.left + window.scrollX - d.x, y: r.top + window.scrollY - d.y, w: r.width, h: r.height })
    }
    const before = last.current
    last.current = now
    const width = el.clientWidth
    const resized = wide.current !== 0 && wide.current !== width
    wide.current = width
    if (!before.size || resized || moving() || reducedMotion() || typeof el.animate !== 'function') return

    const moved: [HTMLElement, Spot][] = []
    const fresh: HTMLElement[] = []
    for (const row of rows) {
      const was = before.get(row.dataset[attr]!)
      const is = now.get(row.dataset[attr]!)!
      if (!was) {
        fresh.push(row)
        continue
      }
      const d = drifts.get(row)!
      const dx = was.x - is.x + d.x
      const dy = was.y - is.y + d.y
      if (Math.abs(was.x - is.x) > 1 || Math.abs(was.y - is.y) > 1) moved.push([row, { x: dx, y: dy }])
    }
    const left = leave ? [...before].filter(([key, was]) => !now.has(key) && !was.el.isConnected).map(([, was]) => was) : []
    const leaving = left.length > 0 && left.length <= LEAVE_MAX
    if (!moved.length && !leaving) return // rows only came or went at the edges: that is scrolling
    if (leaving) for (const was of left) fadeOut(el, was, attr)
    const far = window.innerHeight
    const play = (row: HTMLElement, frames: Keyframe[]) => {
      running.current.get(row)?.cancel()
      const a = row.animate(frames, { duration: MS, easing: EASE })
      running.current.set(row, a)
      const done = () => {
        if (running.current.get(row) === a) running.current.delete(row)
      }
      a.finished.then(done, done)
    }
    for (const [row, d] of moved) {
      const y = Math.max(-far, Math.min(far, d.y))
      play(row, [{ translate: `${d.x}px ${y}px` }, { translate: '0px 0px' }])
    }
    for (const row of fresh) play(row, [{ opacity: 0 }, { opacity: 1 }])
  })
}
