// What the Activity screen works out from the log. Pure functions: nothing
// here touches React or the network.
import { trackerSentence } from './tracker'
import { storySentence } from './story'
import type { ActivityRow } from './types'

/** Rows asked for per page. */
export const PAGE = 100

export interface ActivityFilter {
  id: string
  label: string
  /** The kinds the server is asked for; empty means every kind. */
  kinds: readonly string[]
}

/** Seven chips: the log has a dozen kinds, and people think in these. Each kind is in one chip. */
export const ACTIVITY_FILTERS: readonly ActivityFilter[] = [
  { id: 'all', label: 'Everything', kinds: [] },
  { id: 'added', label: 'Added', kinds: ['added'] },
  { id: 'finished', label: 'Finished', kinds: ['finished'] },
  { id: 'grabbed', label: 'Grabbed', kinds: ['grabbed', 'imported'] },
  { id: 'moved', label: 'Moved', kinds: ['moved'] },
  { id: 'changes', label: 'Labels and removals', kinds: ['labelled', 'removed'] },
  { id: 'problems', label: 'Problems', kinds: ['move_failed', 'grab_failed', 'error', 'rtorrent_down', 'rtorrent_up'] },
]

export const filterFromSearch = (search: string): ActivityFilter => {
  const id = new URLSearchParams(search).get('show')
  return ACTIVITY_FILTERS.find((f) => f.id === id) ?? ACTIVITY_FILTERS[0]
}

/** The query string for a filter: empty for "Everything", so the plain address stays plain. */
export const searchFor = (f: ActivityFilter): string => (f.id === 'all' ? '' : `?show=${f.id}`)

/** What one row says, and a smaller second line when there is more worth saying. Never the row's detail as it came. */
export interface RowText {
  who: string
  said: string
  more: string | null
  /** A step that went wrong, so the row can be tinted. */
  bad: boolean
}

/** The kinds rtorrent_up and rtorrent_down keep those names for every client; `client` is what the person reads. */
export function rowText(r: Pick<ActivityRow, 'kind' | 'name' | 'detail'>, client = 'rtorrent'): RowText {
  const d = r.detail.trim()
  switch (r.kind) {
    case 'rtorrent_up':
      return { who: client, said: 'is answering again', more: null, bad: false }
    case 'rtorrent_down':
      return { who: client, said: "stopped answering. Agos kept the last list it had", more: null, bad: true }
    case 'move_failed':
      // The mover's reasons are written for people; the story sentence would run it into the line.
      return { who: r.name || 'A torrent', said: "couldn't be moved", more: d || null, bad: true }
    case 'grabbed':
      // A follow took it: "Grabbed <name>", the follow and reason after.
      return { who: 'Grabbed', said: r.name || 'a torrent', more: d || null, bad: false }
    case 'grab_failed':
      return { who: "Couldn't get", said: r.name || 'a torrent', more: d || null, bad: true }
    case 'imported':
      return { who: 'Brought over from ruTorrent', said: '', more: d || null, bad: false }
    case 'error': {
      const t = trackerSentence(d)
      return { who: r.name || 'A torrent', said: 'had a problem', more: t.text || null, bad: true }
    }
    default: {
      const s = storySentence(r)
      // "Added to Agos" reads as a sentence by itself; with the name before it, it reads as one line.
      return { who: r.name || 'A torrent', said: s.charAt(0).toLowerCase() + s.slice(1), more: null, bad: false }
    }
  }
}

/** Rows newer than `top` (the newest ID held), newest first, without any already held. */
export function newerThan(fresh: readonly ActivityRow[], top: number): ActivityRow[] {
  return fresh.filter((r) => r.id > top)
}

/** Rows joined into one list, newest first by ID, each ID once. */
export function mergeRows(a: readonly ActivityRow[], b: readonly ActivityRow[]): ActivityRow[] {
  const seen = new Set<number>()
  const out: ActivityRow[] = []
  for (const r of [...a, ...b]) {
    if (seen.has(r.id)) continue
    seen.add(r.id)
    out.push(r)
  }
  return out.sort((x, y) => y.id - x.id)
}

/** "14:02" today, "Nov 24, 2:02 PM" before. */
export function stamp(unix: number, now: Date = new Date()): string {
  const d = new Date(unix * 1000)
  const time = new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' }).format(d)
  if (d.toDateString() === now.toDateString()) return time
  return `${new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' }).format(d)}, ${time}`
}
