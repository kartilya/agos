import type { Torrent } from './types'

// rtorrent hands over whatever text the tracker sent. Turn the cases people meet
// into a plain sentence and keep the original as smaller detail.

export interface TrackerText {
  /** What to show first. */
  text: string
  /** The tracker's own words; null only for an empty message. */
  detail: string | null
}

const UNREGISTERED = /unregistered|not registered|torrent not found|unknown torrent/i
const NO_ANSWER = /timed? ?out|time-out|could not connect|couldn'?t connect|unable to connect|connection (refused|failed|reset)|no route to host|name or service not known|could not resolve|failed to resolve|could not parse bencoded data|failed sending data/i
const FROM_TRACKER = /^tracker:/i
const REFUSED = /failure reason\s*[:=]?\s*["'“]([^"'”]+)["'”]/i

export function trackerSentence(raw: string): TrackerText {
  const m = raw.trim()
  if (!m) return { text: '', detail: null }
  if (UNREGISTERED.test(m)) return { text: 'The tracker no longer lists this torrent.', detail: m }
  // A refusal first: rtorrent 0.16 can report a timeout on one address family beside it.
  const refused = REFUSED.exec(m)
  if (refused) return { text: `The tracker refused: ${refused[1].trim()}`, detail: m }
  if (NO_ANSWER.test(m)) return { text: "The tracker isn't answering.", detail: m }
  return { text: 'The tracker reported a problem.', detail: m }
}

/**
 * Whether the message only says the tracker could not be reached: any tracker
 * message that is not the tracker's own refusal (the server's rule, internal/rt).
 */
export function trackerSilent(raw: string): boolean {
  const m = raw.trim()
  return FROM_TRACKER.test(m) && !UNREGISTERED.test(m) && !REFUSED.test(m)
}

/** A tracker the client can't reach, and how many running torrents are waiting for it. */
export interface SilentTracker {
  host: string
  torrents: number
}

/** Fewer waiting torrents than this is one slow announce, not a tracker that is down. */
const SILENT_MIN = 3

/**
 * The trackers that aren't answering: at least SILENT_MIN running torrents
 * can't reach the host, and they are half or more of its running torrents.
 * Most waiting torrents first, then by name.
 */
export function silentTrackers(torrents: readonly Torrent[]): SilentTracker[] {
  const by = new Map<string, { silent: number; running: number }>()
  for (const t of torrents) {
    if (!t.tracker || !t.active) continue
    let c = by.get(t.tracker)
    if (!c) by.set(t.tracker, (c = { silent: 0, running: 0 }))
    c.running++
    if (t.message && trackerSilent(t.message)) c.silent++
  }
  const out: SilentTracker[] = []
  for (const [host, c] of by) {
    if (c.silent >= SILENT_MIN && c.silent * 2 >= c.running) out.push({ host, torrents: c.silent })
  }
  return out.sort((a, b) => b.torrents - a.torrents || a.host.localeCompare(b.host))
}

let lastSilent: SilentTracker[] = []
let lastFrom: readonly Torrent[] | null = null

/** silentTrackers, handing back the same array while nothing in it changed (for useSyncExternalStore). */
export function cachedSilentTrackers(torrents: readonly Torrent[]): SilentTracker[] {
  if (torrents === lastFrom) return lastSilent
  lastFrom = torrents
  const next = silentTrackers(torrents)
  const same = next.length === lastSilent.length && next.every((n, i) => n.host === lastSilent[i].host && n.torrents === lastSilent[i].torrents)
  if (!same) lastSilent = next
  return lastSilent
}

/** "a", "a and b", "a, b and c". */
function listed(names: string[]): string {
  return names.length < 2 ? names.join('') : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/** The notice for trackers that aren't answering: who, then how many torrents wait and that nothing is needed. */
export function silentNotice(down: readonly SilentTracker[]): { who: string; rest: string } | null {
  if (down.length === 0) return null
  const n = down.reduce((sum, d) => sum + d.torrents, 0)
  const hosts = down.slice(0, 3).map((d) => d.host)
  const who =
    down.length === 1
      ? `The tracker ${hosts[0]} isn't answering.`
      : down.length <= 3
        ? `${down.length} trackers aren't answering: ${listed(hosts)}.`
        : `${down.length} trackers aren't answering, ${hosts[0]} among them.`
  const rest = `${n.toLocaleString()} torrents are waiting for ${down.length === 1 ? 'it' : 'them'} and will announce again by themselves. There's nothing you need to do.`
  return { who, rest }
}
