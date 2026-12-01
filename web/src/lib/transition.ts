// Moving between screens, tabs and layouts. Where the browser has view
// transitions the change is animated: screens slide the way the rail runs, a
// torrent's tile stays put between the list and its own screen, and rows turn
// into cards. Where it does not, or the person asked for less motion, the
// change is plain and immediate.
import { flushSync } from 'react-dom'
import { base } from './base'

export const TILE = 'torrent-tile'

/** What kind of move this is; the stylesheet picks the animation by it. */
export type MoveType = 'tab-fwd' | 'tab-back' | 'deeper' | 'shallower' | 'pane-fwd' | 'pane-back' | 'seg' | 'layout'

interface Transition {
  finished?: Promise<unknown>
}
type Update = () => void | Promise<void>
type Start = (arg: Update | { update: Update; types: string[] }) => Transition | undefined
const starter = (): Start | undefined => {
  const f = (document as unknown as { startViewTransition?: Start }).startViewTransition
  return typeof f === 'function' ? f.bind(document) : undefined
}
/** Older browsers take only a function; handing them the typed form would throw. */
const typed = (): boolean => {
  const VT = (globalThis as { ViewTransition?: { prototype: object } }).ViewTransition
  return !!VT && 'types' in VT.prototype
}
const reducedMotion = () => !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches

// True while a transition is drawing its new screen, so a navigation made
// inside one does not start another.
let inside = false

/** True while a view transition is drawing its new screen. */
export const moving = (): boolean => inside

/**
 * Make a change to the screen, animated where the browser can. `update` runs
 * exactly once, at once where there is no animation. `after` runs when the
 * animation is over, or straight away. `settle` runs after `update` only when
 * there is an animation, and the new screen is pictured once it is done.
 */
export function move(update: () => void, types: MoveType[] = [], after?: () => void, settle?: Update): void {
  const start = starter()
  if (!start || inside || reducedMotion()) {
    update()
    after?.()
    return
  }
  let ran = false
  const run = () => {
    ran = true
    inside = true
    try {
      flushSync(update)
    } finally {
      inside = false
    }
    return settle?.()
  }
  let t: Transition | undefined
  try {
    t = typed() ? start({ update: run, types }) : start(run)
  } catch {
    if (!ran) update()
  }
  const done = () => after?.()
  if (t?.finished) void t.finished.then(done, done)
  else done()
}

// The rail's order. A screen later in it comes in from further along.
const SECTIONS = ['/', '/torrents', '/following', '/activity', '/settings']
const pathOf = (to: string) => to.split(/[?#]/)[0].replace(/\/+$/, '') || '/'
const section = (p: string) => Math.max(0, SECTIONS.findIndex((s, i) => i > 0 && (p === s || p.startsWith(s + '/'))))
const depth = (p: string) => p.split('/').filter(Boolean).length

/** The move from one app path to another, or null when the screen stays the same. */
export function kindOf(from: string, to: string): MoveType[] | null {
  const a = pathOf(from)
  const b = pathOf(to)
  if (a === b) return null
  if (section(a) !== section(b)) return [section(b) > section(a) ? 'tab-fwd' : 'tab-back']
  if (depth(a) === depth(b)) return []
  return [depth(b) > depth(a) ? 'deeper' : 'shallower']
}

const inApp = (path: string) => {
  const b = base()
  return b && (path === b || path.startsWith(b + '/')) ? path.slice(b.length) || '/' : path
}

/**
 * For the router: every link and every navigate() goes through here. A
 * replace is a correction to the address, not a move, and is left alone.
 */
export function aroundNav<O extends { replace?: boolean }>(navigate: (to: string, opts?: O) => void, to: string, opts?: O): void {
  const types = inside || opts?.replace ? null : kindOf(inApp(window.location.pathname), inApp(to))
  if (!types) navigate(to, opts)
  else move(() => navigate(to, opts), types)
}

/**
 * Go to a path. `tile` is the element on the screen being left that should
 * morph into the detail tile; it carries the shared name only while the
 * transition runs, because a name may be on one element at a time.
 */
export function goTo(navigate: (to: string) => void, to: string, tile?: HTMLElement | null): void {
  if (tile) tile.style.viewTransitionName = TILE
  move(
    () => navigate(to),
    kindOf(inApp(window.location.pathname), to) ?? [],
    () => {
      if (tile) tile.style.viewTransitionName = ''
    },
  )
}

const SEG_ON = 'seg-on'
/** As many rows as fill a screen; more names than this cost more than they show. */
const MOST_ITEMS = 40
const canClass = () => typeof CSS !== 'undefined' && !!CSS.supports?.('view-transition-class', 'item')
const onScreen = (el: Element) => {
  const r = el.getBoundingClientRect()
  return r.bottom > 0 && r.top < window.innerHeight
}
/** The next frame, or a moment later where frames are not being drawn. */
const frame = () =>
  new Promise<void>((done) => {
    const late = setTimeout(done, 60)
    requestAnimationFrame(() => {
      clearTimeout(late)
      done()
    })
  })
const unname = (el: HTMLElement | null | undefined) => {
  if (!el) return
  el.style.viewTransitionName = ''
  el.style.removeProperty('view-transition-class')
}

/**
 * A choice in a segmented control. The pressed segment's background glides to
 * the new choice. With `items`, the rows on screen (`[data-hash]` inside that
 * box) travel to where the same torrent is drawn afterwards, which is how a
 * table turns into cards.
 */
export function chooseSeg(control: HTMLElement | null, update: () => void, types: MoveType[] = ['seg'], items?: () => HTMLElement | null): void {
  if (!starter() || reducedMotion() || inside) {
    update()
    return
  }
  const group = control?.closest<HTMLElement>('.seg') ?? null
  const pressed = () => group?.querySelector<HTMLElement>('[aria-pressed="true"]') ?? null
  const was = pressed()
  if (was) was.style.viewTransitionName = SEG_ON

  const named = new Map<string, HTMLElement>()
  const rows = () => (items && canClass() ? [...(items()?.querySelectorAll<HTMLElement>('[data-hash]') ?? [])].filter(onScreen).slice(0, MOST_ITEMS) : [])
  const name = (el: HTMLElement) => {
    const hash = el.dataset.hash!
    el.style.viewTransitionName = `item-${CSS.escape(hash)}`
    el.style.setProperty('view-transition-class', 'item')
    named.set(hash, el)
  }
  rows().forEach(name)

  move(
    update,
    types,
    () => {
      named.forEach(unname)
      unname(was)
      unname(pressed())
    },
    async () => {
      const before = new Map(named)
      before.forEach(unname)
      named.clear()
      unname(was)
      const now = pressed()
      if (now) now.style.viewTransitionName = SEG_ON
      // A list that was just swapped for another draws its rows a frame or two later.
      for (let i = 0; before.size && i < 4 && !rows().length; i++) await frame()
      // Only a torrent drawn on both sides travels; the rest fade with the page.
      for (const el of rows()) if (before.has(el.dataset.hash!)) name(el)
    },
  )
}

// After the one-torrent screen is left, focus belongs on the list's tab stop,
// not on the page. The list reads this when it has drawn its rows.
const WINDOW_MS = 3000
let wantedAt = 0
export const requestListFocus = (): void => {
  wantedAt = Date.now()
}
export const listFocusWanted = (): boolean => wantedAt > 0 && Date.now() - wantedAt < WINDOW_MS
export const listFocusDone = (): void => {
  wantedAt = 0
}
