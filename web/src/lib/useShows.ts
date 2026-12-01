// The list of followed shows, shared by the header's count line and the Shows
// screen so the list is asked for once. Each mount of a screen reloads it (the
// answer on screen is the last one held, so a return visit shows the cards at
// once and then refreshes them).
import { useCallback, useEffect, useSyncExternalStore } from 'react'
import { listShows, type Show } from './shows'

interface State {
  shows: Show[] | null
  failed: boolean
}
let state: State = { shows: null, failed: false }
const listeners = new Set<() => void>()
const emit = (s: State) => {
  state = s
  listeners.forEach((l) => l())
}
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => {
    listeners.delete(l)
  }
}

/** Test hook: forget what is held. */
export function resetShows(): void {
  state = { shows: null, failed: false }
}

/** Replace one show in the held list (an optimistic switch, a saved edit). */
export function patchShow(id: number, change: Partial<Show>): void {
  if (!state.shows) return
  emit({ ...state, shows: state.shows.map((s) => (s.id === id ? { ...s, ...change } : s)) })
}

let inflight: Promise<void> | null = null
export function loadShows(): Promise<void> {
  inflight ??= listShows()
    .then((shows) => emit({ shows, failed: false }))
    .catch(() => emit({ shows: state.shows, failed: true }))
    .finally(() => {
      inflight = null
    })
  return inflight
}

/** The held list (null until the first answer), and a way to ask again. Pass `load` to fetch on mount. */
export function useShows(load = false): { shows: Show[] | null; failed: boolean; reload: () => Promise<void> } {
  const s = useSyncExternalStore(subscribe, () => state)
  useEffect(() => {
    if (load) void loadShows()
  }, [load])
  const reload = useCallback(() => loadShows(), [])
  return { shows: s.shows, failed: s.failed, reload }
}

/** "59 followed · 4 grabbed today · 1 needs you": the header's line. Counts shows, not episodes. */
export function showsLine(shows: readonly Show[], now: number = Math.floor(Date.now() / 1000)): string {
  const midnight = new Date(now * 1000).setHours(0, 0, 0, 0) / 1000
  const today = shows.filter((s) => s.last && s.last.at >= midnight).length
  const needs = shows.filter((s) => s.problem !== '').length
  return `${shows.length.toLocaleString()} followed · ${today.toLocaleString()} grabbed today · ${needs.toLocaleString()} ${needs === 1 ? 'needs' : 'need'} you`
}
