// The live store: one EventSource on /api/events, read through
// useSyncExternalStore. A patch replaces only the torrents that changed, so a
// row whose torrent did not change keeps the same object and React skips it.
import { createContext, createElement, useContext, useEffect, useSyncExternalStore, type ReactNode } from 'react'
import { withBase } from './base'
import { cachedLabelTones, type LabelTone } from './tile'
import { cachedSilentTrackers, type SilentTracker } from './tracker'
import type { Action, AttentionItem, PatchMessage, SnapshotMessage, Torrent, Totals } from './types'

/**
 * What needs the person, without the card that says the client isn't answering
 * while the refusal banner already says why. The one place that decides it.
 */
export function needsYou(attention: readonly AttentionItem[], reason: Live['reason']): AttentionItem[] {
  return reason === 'signin_refused' ? attention.filter((a) => a.kind !== 'rtorrent_unreachable') : [...attention]
}

export interface Live {
  /** A snapshot has arrived at least once. */
  loaded: boolean
  /** The stream is open right now. */
  connected: boolean
  /** The stream dropped and is being retried. */
  reconnecting: boolean
  /** Whether Agos could reach the client at the last check. */
  rtOK: boolean
  /** Unix time of the last time the client answered; 0 if it has not yet. */
  lastOKAt: number
  /** Why it is not answering, when the client refused the name or password. */
  reason?: 'signin_refused'
  totals: Totals
  /** Actions waiting or running, oldest first. */
  pending: Action[]
  /** How the actions that finished since the page opened ended, by id: the last SETTLED_KEEP. A page that was closed when one finished never saw it. */
  settled: ReadonlyMap<string, 'done' | 'failed'>
  /** What needs the person, as the server lists it. */
  attention: AttentionItem[]
}

const noTotals: Totals = { count: 0, downloading: 0, seeding: 0, stopped: 0, errors: 0, upRate: 0, downRate: 0 }
const first: Live = {
  loaded: false, connected: false, reconnecting: false, rtOK: true, lastOKAt: 0,
  totals: noTotals, pending: [], settled: new Map(), attention: [],
}

/** Finished actions remembered, newest last. A removal of thousands is counted from these. */
const SETTLED_KEEP = 5000

const EVENTS = '/api/events' // an app path; withBase() puts the base in front
const BACKOFF_START = 1000
const BACKOFF_MAX = 30_000

export interface LiveOptions {
  eventSource?: typeof EventSource
  /** Reports whether the session is still good (false: signed out). */
  probe?: () => Promise<boolean>
  onSignedOut?: () => void
}

/** True unless /api/me says nobody is signed in; a network error is "unknown", so keep retrying. */
async function sessionStillGood(): Promise<boolean> {
  try {
    const res = await fetch(withBase('/api/me'), { headers: { 'X-Agos': '1' }, credentials: 'same-origin' })
    if (!res.ok) return true
    return ((await res.json()) as { user: string | null }).user !== null
  } catch {
    return true
  }
}

function sameTorrent(a: Torrent, b: Torrent): boolean {
  const ka = Object.keys(a) as (keyof Torrent)[]
  return ka.length === Object.keys(b).length && ka.every((k) => a[k] === b[k])
}

export class LiveStore {
  private readonly ES: typeof EventSource
  private readonly probe: () => Promise<boolean>
  private readonly onSignedOut?: () => void

  private torrents = new Map<string, Torrent>()
  private list: Torrent[] = []
  private live: Live = first
  private rev = 0
  private source: EventSource | null = null
  private timer: ReturnType<typeof setTimeout> | null = null
  private backoff = BACKOFF_START
  private wanted = false
  private paused = false
  private readonly listeners = new Set<() => void>()

  constructor(opts: LiveOptions = {}) {
    this.ES = opts.eventSource ?? (typeof EventSource === 'undefined' ? (undefined as never) : EventSource)
    this.probe = opts.probe ?? sessionStillGood
    this.onSignedOut = opts.onSignedOut
  }

  // useSyncExternalStore reads: each returns the same value until something changes.
  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }
  getTorrents = (): Torrent[] => this.list
  getTorrent = (hash: string): Torrent | undefined => this.torrents.get(hash)
  getLive = (): Live => this.live

  connect(): void {
    this.wanted = true
    if (this.source || this.timer || this.paused) return
    this.open()
  }

  /**
   * Stop listening while the tab is hidden. A browser allows six connections
   * to one host over HTTP/1.1 and every tab holds one for its stream, so a
   * seventh tab would wait for ever. What was shown stays until resume().
   */
  pause(): void {
    this.paused = true
    this.source?.close()
    this.source = null
    if (this.timer) clearTimeout(this.timer)
    this.timer = null
  }

  /** Listen again; the stream starts with a fresh snapshot. */
  resume(): void {
    if (!this.paused) return
    this.paused = false
    this.backoff = BACKOFF_START
    // A banner that was counting the silence is out of date: the count ran
    // while nobody listened. Show "reconnecting" until the new snapshot says.
    if (!this.live.rtOK) this.set({ connected: false, reconnecting: true })
    if (this.wanted && !this.source && !this.timer) this.open()
  }

  /** Stop for good (signed out, or the app is gone) and forget what was shown. */
  disconnect(): void {
    this.wanted = false
    this.paused = false
    this.source?.close()
    this.source = null
    if (this.timer) clearTimeout(this.timer)
    this.timer = null
    this.torrents = new Map()
    this.list = []
    this.rev = 0
    this.backoff = BACKOFF_START
    this.live = first
    this.listeners.forEach((fn) => fn())
  }

  private open(): void {
    const es = new this.ES(withBase(EVENTS))
    this.source = es
    es.addEventListener('snapshot', (e) => this.onSnapshot(JSON.parse((e as MessageEvent).data)))
    es.addEventListener('patch', (e) => this.onPatch(JSON.parse((e as MessageEvent).data)))
    es.addEventListener('action', (e) => this.onAction(JSON.parse((e as MessageEvent).data)))
    es.addEventListener('attention', (e) => this.onAttention(JSON.parse((e as MessageEvent).data)))
    es.onerror = () => this.drop(es)
  }

  /** The stream failed or lost its place: close it and try again after a pause. */
  private drop(es: EventSource): void {
    if (es !== this.source) return
    es.close()
    this.source = null
    this.set({ connected: false, reconnecting: true })
    const delay = this.backoff
    this.backoff = Math.min(this.backoff * 2, BACKOFF_MAX)
    this.timer = setTimeout(async () => {
      this.timer = null
      if (!this.wanted) return
      if (!(await this.probe())) {
        this.wanted = false
        this.onSignedOut?.()
        return
      }
      if (this.wanted && !this.source) this.open()
    }, delay)
  }

  private onSnapshot(m: SnapshotMessage): void {
    const next = new Map<string, Torrent>()
    for (const t of m.torrents) {
      const old = this.torrents.get(t.hash)
      next.set(t.hash, old && sameTorrent(old, t) ? old : t)
    }
    const same = next.size === this.torrents.size && [...next].every(([h, t]) => this.torrents.get(h) === t)
    if (!same) {
      this.torrents = next
      this.list = [...next.values()]
    }
    this.rev = m.rev
    this.backoff = BACKOFF_START
    this.set({
      loaded: true, connected: true, reconnecting: false, rtOK: m.rtOK, lastOKAt: m.lastOKAt,
      totals: m.totals, pending: m.pending ?? [], reason: m.reason,
    }, !same)
  }

  private onPatch(m: PatchMessage): void {
    if (m.rev <= this.rev) return // the snapshot or an earlier patch already has it
    if (m.rev !== this.rev + 1) {
      // A patch went missing; only a new snapshot can be trusted.
      if (this.source) this.drop(this.source)
      return
    }
    this.rev = m.rev
    let changed = false
    const next = new Map(this.torrents)
    for (const t of m.upsert) {
      const old = next.get(t.hash)
      if (old && sameTorrent(old, t)) continue
      next.set(t.hash, t)
      changed = true
    }
    for (const h of m.remove) changed = next.delete(h) || changed
    if (changed) {
      this.torrents = next
      this.list = [...next.values()]
    }
    this.set({ rtOK: m.rtOK, lastOKAt: m.lastOKAt, totals: m.totals, reason: m.reason }, changed)
  }

  private onAction(a: Action): void {
    const rest = this.live.pending.filter((p) => p.id !== a.id)
    const waiting = a.state === 'pending' || a.state === 'running'
    // Keep an action's place in the queue while its state changes.
    const at = this.live.pending.findIndex((p) => p.id === a.id)
    if (waiting && at >= 0) {
      const pending = [...this.live.pending]
      pending[at] = a
      this.set({ pending })
    } else if (waiting) {
      this.set({ pending: [...rest, a] })
    } else {
      const settled = new Map(this.live.settled)
      settled.delete(a.id)
      settled.set(a.id, a.state === 'failed' ? 'failed' : 'done')
      for (const old of settled.keys()) {
        if (settled.size <= SETTLED_KEEP) break
        settled.delete(old)
      }
      this.set({ pending: rest, settled })
    }
  }

  private onAttention(items: AttentionItem[] | null): void {
    this.set({ attention: items ?? [] })
  }

  /** Replace the Live object (and tell readers) only if a field changed or the torrent list did. */
  private set(patch: Partial<Live>, listChanged = false): void {
    const next = { ...this.live, ...patch }
    const changed = (Object.keys(next) as (keyof Live)[]).some((k) =>
      k === 'totals' ? !sameTotals(next.totals, this.live.totals) : next[k] !== this.live[k],
    )
    if (!changed && !listChanged) return
    if (changed) this.live = next
    this.listeners.forEach((fn) => fn())
  }
}

function sameTotals(a: Totals, b: Totals): boolean {
  return (Object.keys(a) as (keyof Totals)[]).every((k) => a[k] === b[k])
}

const LiveContext = createContext<LiveStore | null>(null)

export function LiveProvider({ store, children }: { store: LiveStore; children: ReactNode }) {
  useEffect(() => {
    const follow = () => (document.visibilityState === 'hidden' ? store.pause() : store.resume())
    if (document.visibilityState === 'hidden') store.pause()
    store.connect()
    document.addEventListener('visibilitychange', follow)
    return () => {
      document.removeEventListener('visibilitychange', follow)
      store.disconnect()
    }
  }, [store])
  return createElement(LiveContext.Provider, { value: store }, children)
}

/** The store itself, for code that watches it without drawing from it. */
export function useStore(): LiveStore {
  const s = useContext(LiveContext)
  if (!s) throw new Error('Wrap the app in <LiveProvider>.')
  return s
}

/** Every torrent, in the order the server first sent them. */
export function useTorrents(): Torrent[] {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, s.getTorrents)
}

/** The trackers the client can't reach right now (lib/tracker.ts). */
export function useSilentTrackers(): SilentTracker[] {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, () => cachedSilentTrackers(s.getTorrents()))
}

/** The tile colour for a label: the four most-used labels get their own tone (lib/tile.ts). */
export function useLabelTone(): LabelTone {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, () => cachedLabelTones(s.getTorrents()))
}

export function useTorrent(hash: string): Torrent | undefined {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, () => s.getTorrent(hash))
}

export function useLive(): Live {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, s.getLive)
}

/**
 * One field of the live state, so a screen re-renders only when that field
 * changes. The selector must return the same value until the field changes
 * (a field of the Live object does).
 */
export function useLiveValue<T>(select: (live: Live) => T): T {
  const s = useStore()
  return useSyncExternalStore(s.subscribe, () => select(s.getLive()))
}
