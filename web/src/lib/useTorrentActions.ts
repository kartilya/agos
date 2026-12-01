// What the buttons do, shared by the list's bulk bar and the one-torrent screen
// so both behave the same: the pending mark, the toast, Undo.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useToast } from '../components/Toasts'
import { api } from './api'
import { useClient } from './client'
import { destinationFor, reasonOf, sendAction, undoAll, type ActionOutcome, type Extra, type Kind, type MoverInfo } from './actions'
import { useLiveValue, useStore } from './live'
import { startRemoval } from './removal'
import type { Torrent } from './types'

const VERB: Record<Kind, string> = { start: 'start', stop: 'stop', recheck: 'recheck', remove: 'remove', label: 'label', moveTo: 'move', retry: 'retry', announce: 'ask the trackers about' }
export const PAST: Record<Kind, string> = { start: 'Started', stop: 'Stopped', recheck: 'Rechecked', remove: 'Removed', label: 'Labelled', moveTo: 'Moved', retry: 'Retried', announce: 'Asked the trackers' }
/** How a toast starts: the same words for all of it and for part of it. The server has only queued the work, so remove and move are not past tense. */
const LEAD: Record<Kind, string> = { start: 'Started', stop: 'Stopped', recheck: 'Rechecked', remove: 'Removing', label: 'Labelled', moveTo: 'Moving', retry: 'Retried', announce: 'Asked the trackers about' }
export const skippedNote = (n: number) => (n ? ` Skipped ${n.toLocaleString()} that ${n === 1 ? 'is' : 'are'} being moved.` : '')
/** How long a row keeps its spinner after the server accepted an action, if no queued action for it shows up. */
const SPINNER_HOLD = 1500
/**
 * How long a started or stopped row keeps its spinner while the list still shows its old state. rtorrent is
 * asked every few seconds, so without this the row reads "Stopped" again between the action and the next answer.
 */
export const STATE_HOLD = 10_000
export const plural = (n: number) => `${n.toLocaleString()} ${n === 1 ? 'torrent' : 'torrents'}`

export interface TorrentActions {
  /** Torrents with an action on its way: queued on the server, or just sent from this screen. */
  busy: ReadonlySet<string>
  /** Start, stop or recheck. */
  simple: (kind: 'start' | 'stop' | 'recheck' | 'retry', group: readonly Torrent[], skipped?: number) => Promise<void>
  label: (text: string, group: readonly Torrent[], skipped?: number) => Promise<void>
  remove: (withData: boolean, group: readonly Torrent[], skipped?: number) => Promise<boolean>
  move: (dir: string, group: readonly Torrent[], skipped?: number) => Promise<void>
}

export function useTorrentActions(): TorrentActions {
  const toast = useToast()
  const { can } = useClient()
  const pending = useLiveValue((l) => l.pending)
  const [marks, setMarks] = useState<ReadonlySet<string>>(new Set())

  const busy = useMemo(() => {
    const s = new Set(marks)
    for (const a of pending) s.add(a.hash)
    return s
  }, [marks, pending])

  const mark = useCallback((hashes: readonly string[], on: boolean) => {
    setMarks((m) => {
      const n = new Set(m)
      for (const h of hashes) {
        if (on) n.add(h)
        else n.delete(h)
      }
      return n
    })
  }, [])

  // Rows whose request was accepted keep their spinner until the server lists
  // an action for them or SPINNER_HOLD passes, so it does not blink off and on.
  const inflight = useRef(new Set<string>())
  const accepted = useRef(new Set<string>())
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>())
  useEffect(() => {
    const held = timers.current
    return () => {
      for (const t of held) clearTimeout(t)
      held.clear()
    }
  }, [])
  // Started or stopped rows, with the state each was in when asked: the spinner stays until the list shows another.
  const store = useStore()
  const awaiting = useRef(new Map<string, { was: string; ids: readonly string[] }>())
  useEffect(
    () =>
      store.subscribe(() => {
        if (!awaiting.current.size) return
        // Turned, or the action failed on the server and the row will not turn.
        const settled = store.getLive().settled
        const turned = [...awaiting.current].filter(([h, a]) => store.getTorrent(h)?.status !== a.was || a.ids.some((id) => settled.get(id) === 'failed')).map(([h]) => h)
        for (const h of turned) awaiting.current.delete(h)
        if (turned.length) mark(turned, false)
      }),
    [store, mark],
  )
  const awaitTurn = useCallback(
    (was: ReadonlyMap<string, string>, ids: readonly string[]) => {
      if (!was.size) return
      for (const [h, s] of was) awaiting.current.set(h, { was: s, ids })
      const t = setTimeout(() => {
        timers.current.delete(t)
        const late = [...was.keys()].filter((h) => awaiting.current.delete(h))
        if (late.length) mark(late, false)
      }, STATE_HOLD)
      timers.current.add(t)
    },
    [mark],
  )
  const release = useCallback(
    (hashes: readonly string[]) => {
      for (const h of hashes) accepted.current.add(h)
      const t = setTimeout(() => {
        timers.current.delete(t)
        const gone = hashes.filter((h) => accepted.current.delete(h))
        if (gone.length) mark(gone, false)
      }, SPINNER_HOLD)
      timers.current.add(t)
    },
    [mark],
  )
  useEffect(() => {
    if (!accepted.current.size) return
    const seen: string[] = []
    for (const a of pending) if (accepted.current.delete(a.hash)) seen.push(a.hash)
    // eslint-disable-next-line react-hooks/set-state-in-effect -- a marker handed over to the live store's own entry
    if (seen.length) mark(seen, false)
  }, [pending, mark])

  /** Send an action for a group. Returns null if nothing was accepted (the failure is already in a toast). */
  async function run(kind: Kind, group: readonly Torrent[], extra: Extra, skipped: number) {
    // A torrent that already has this action on its way is left out, so a double click sends one request.
    const hashes = group.map((t) => t.hash).filter((h) => !inflight.current.has(`${kind}:${h}`))
    if (!hashes.length) return null
    for (const h of hashes) inflight.current.add(`${kind}:${h}`)
    mark(hashes, true)
    let out: ActionOutcome
    try {
      out = await sendAction(kind, hashes, extra)
    } finally {
      for (const h of hashes) inflight.current.delete(`${kind}:${h}`)
    }
    if (out.done) {
      // A start or stop that will change what the row says waits for the list to say it.
      const turning = new Map<string, string>()
      if (kind === 'start' || kind === 'stop') {
        for (const t of group) {
          const now = store.getTorrent(t.hash)?.status
          if (hashes.includes(t.hash) && now && (kind === 'start' ? now === 'stopped' : now !== 'stopped')) turning.set(t.hash, now)
        }
      }
      awaitTurn(turning, out.ids ?? [])
      release(hashes.filter((h) => !turning.has(h)))
    } else mark(hashes, false)
    if (!out.done) {
      toast({ tone: 'bad', text: `Couldn't ${VERB[kind]} ${plural(hashes.length)}. ${out.reason}${skippedNote(skipped)}` })
      return null
    }
    return out
  }

  /** The toast after an action: the normal text if every request worked, else how far it got and why not. */
  function report(kind: Kind, out: ActionOutcome, skipped: number, ok: string, action?: { label: string; run: () => void }) {
    const total = out.done + out.failed
    if (out.failed) {
      toast({ tone: 'bad', text: `${LEAD[kind]} ${out.done.toLocaleString()} of ${total.toLocaleString()}. The rest failed: ${out.reason}${skippedNote(skipped)}`, action })
    } else {
      toast({ text: `${ok}${skippedNote(skipped)}`, action })
    }
  }

  async function undo(tokens: string[], hashes: string[]) {
    mark(hashes, true)
    try {
      const r = await undoAll(tokens)
      const all = r.done + r.failed
      if (!r.failed) toast({ text: 'Undid the label change.' })
      else if (!r.done) toast({ tone: 'bad', text: `Couldn't undo the label change. ${r.reason}` })
      else toast({ tone: 'bad', text: `Undid ${r.done.toLocaleString()} of ${all.toLocaleString()}. The rest failed: ${r.reason}` })
    } catch (err) {
      toast({ tone: 'bad', text: `Couldn't undo the label change. ${reasonOf(err)}` })
    } finally {
      mark(hashes, false)
    }
  }

  return {
    busy,
    async simple(kind, group, skipped = 0) {
      const res = await run(kind, group, {}, skipped)
      if (res) report(kind, res, skipped, `${PAST[kind]} ${plural(group.length)}.`)
    },
    async label(text, group, skipped = 0) {
      const hashes = group.map((t) => t.hash)
      const finishedAny = group.some((t) => t.complete)
      const mover = can.mover ? api<MoverInfo>('/api/mover').catch(() => null) : Promise.resolve(null)
      const res = await run('label', group, { label: text }, skipped)
      if (!res) return
      const tokens = Object.values(res.undoTokens ?? {})
      const dest = text && finishedAny ? destinationFor(text, (await mover) ?? { enabled: false, base: '', overrides: null, ready: false }) : null
      report(
        'label', res, skipped,
        text ? `Labelled ${text}.${dest ? ` Moving to ${dest}` : ''}` : 'Cleared the label.',
        tokens.length ? { label: 'Undo', run: () => void undo(tokens, hashes) } : undefined,
      )
    },
    /** Resolves true when the server accepted the removal, false when it refused (the toast says why). */
    async remove(withData, group, skipped = 0) {
      const res = await run('remove', group, { withData }, skipped)
      if (res && res.ids.length > 1) startRemoval(res.ids, 'remove')
      if (res) report('remove', res, skipped, `Removing ${plural(group.length)}${withData ? ' and their data' : ''}.`)
      return !!res
    },
    async move(dir, group, skipped = 0) {
      const res = await run('moveTo', group, { dir }, skipped)
      if (res) report('moveTo', res, skipped, `Moving ${plural(group.length)} to ${dir}.`)
    },
  }
}
