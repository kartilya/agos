// Progress for a big removal (or stop) the owner started from a rule card or "Remove all":
// the server answers with the ids of the actions it queued, and the live stream says as each
// one changes state. This keeps the ids of the latest such click and counts them against that stream.
import { useSyncExternalStore } from 'react'
import type { Action } from './types'

export interface Removal {
  ids: readonly string[]
  /** What was asked, for the words. */
  verb: 'remove' | 'stop'
  /** When the click was accepted, in ms. */
  at: number
}

export interface Progress {
  total: number
  /** Done or failed: no longer waiting. */
  finished: number
  failed: number
}

/**
 * An id the stream has not mentioned is still queued for 30 s after the click: its first event may
 * not have arrived yet. After that it counts as done, because a snapshot after a reconnect lists
 * every waiting action and this one is not among them. How it ended is unknown, so it is not a failure.
 */
export const UNSEEN_GRACE_MS = 30_000

export function countRemoval(
  removal: Pick<Removal, 'ids' | 'at'>,
  pending: readonly Pick<Action, 'id'>[],
  settled: ReadonlyMap<string, 'done' | 'failed'>,
  now: number,
): Progress {
  const waiting = new Set(pending.map((a) => a.id))
  let finished = 0
  let failed = 0
  for (const id of removal.ids) {
    const s = settled.get(id)
    if (s) {
      finished++
      if (s === 'failed') failed++
    } else if (!waiting.has(id) && now - removal.at >= UNSEEN_GRACE_MS) finished++
  }
  return { total: removal.ids.length, finished, failed }
}

/** "Removed 77 torrents." / "Removed 70. 7 couldn't be removed.": what to say once nothing is waiting. */
export function doneText(p: Progress, verb: Removal['verb']): string {
  const stop = verb === 'stop'
  const n = p.total.toLocaleString()
  const done = `${stop ? 'Stopped' : 'Removed'}`
  if (p.failed === 0) return `${done} ${n} ${p.total === 1 ? 'torrent' : 'torrents'}.`
  return `${done} ${(p.total - p.failed).toLocaleString()}. ${p.failed.toLocaleString()} couldn't be ${stop ? 'stopped' : 'removed'}.`
}

let current: Removal | null = null
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())

/** A new click replaces the last one's row. Nothing to follow (no ids) clears it. */
export function startRemoval(ids: readonly string[], verb: Removal['verb'], at: number = Date.now()): void {
  current = ids.length > 0 ? { ids, verb, at } : null
  emit()
}
export function clearRemoval(): void {
  if (!current) return
  current = null
  emit()
}
export function useRemoval(): Removal | null {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
    () => current,
    () => null,
  )
}
