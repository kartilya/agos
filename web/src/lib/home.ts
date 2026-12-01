// What the Home screen works out from what the server and the live store hold.
// Pure functions: nothing here touches React or the network.
import type { ActivityRow, AttentionItem, DiskView, Torrent } from './types'

/** internal/api/home.go: homeBody. */
export interface HomeBody {
  attention: AttentionItem[] | null
  disks: DiskView[] | null
  today: { added: number; finished: number }
  week: { day: string; finished: number; bytes: number }[] | null
  arriving: string[] | null
}

/** The activity kinds that get a dot on the dial and a line in the timeline. */
export const TODAY_KINDS = ['added', 'finished', 'move_failed', 'error'] as const

export type Outcome = 'finished' | 'added' | 'failed'
/** Dot colour classes from the mockup: g green, a accent, b red. */
export const OUTCOME_DOT: Record<Outcome, string> = { finished: 'g', added: 'a', failed: 'b' }
export const OUTCOME_WORD: Record<Outcome, string> = { finished: 'Done', added: 'Added', failed: 'Needs you' }

export const outcomeOf = (kind: string): Outcome => (kind === 'finished' ? 'finished' : kind === 'added' ? 'added' : 'failed')

export interface DayEntry {
  id: number
  /** Unix seconds. */
  at: number
  kind: string
  hash: string
  name: string
  detail: string
}

/** Local midnight (the browser's time zone) at the start of the day `now` falls on. */
export function startOfDay(now: Date): Date {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate())
}

/** Morning from 05:00, afternoon from 12:00, evening from 18:00; before 05:00 counts as evening. */
export function greeting(now: Date): string {
  const h = now.getHours()
  return h >= 5 && h < 12 ? 'Good morning' : h >= 12 && h < 18 ? 'Good afternoon' : 'Good evening'
}

export const dayLine = (now: Date): string => new Intl.DateTimeFormat('en-US', { weekday: 'long', month: 'short', day: 'numeric' }).format(now)

/** Seconds since local midnight for a Unix time. */
export function secondOfDay(unix: number): number {
  const d = new Date(unix * 1000)
  return d.getHours() * 3600 + d.getMinutes() * 60 + d.getSeconds()
}

/** "08:40", on the same 24-hour clock as the dial. */
export function hhmm(unix: number): string {
  const d = new Date(unix * 1000)
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

export const DIAL_SIZE = 230
const C = DIAL_SIZE / 2

/**
 * Where a time of day sits on the dial at radius `r`: midnight at the top,
 * clockwise, so 06:00 is on the right, 12:00 at the bottom, 18:00 on the left.
 */
export function dialPoint(secondsOfDay: number, r: number): { x: number; y: number } {
  const a = (secondsOfDay / 86400) * 2 * Math.PI
  return { x: C + Math.sin(a) * r, y: C - Math.cos(a) * r }
}

/** Today's rows from a list of activity rows, newest first, with only the kinds the dial shows. */
export function todayEntries(rows: readonly ActivityRow[], now: Date): DayEntry[] {
  const from = startOfDay(now).getTime() / 1000
  const kinds: readonly string[] = TODAY_KINDS
  return rows.filter((r) => r.at >= from && kinds.includes(r.kind))
}

export function countToday(entries: readonly DayEntry[]): { added: number; finished: number } {
  let added = 0
  let finished = 0
  for (const e of entries) {
    if (e.kind === 'added') added++
    else if (e.kind === 'finished') finished++
  }
  return { added, finished }
}

/** The unix time a download will land, or null with no rate to go on. */
export function landsAt(t: Pick<Torrent, 'size' | 'done' | 'downRate' | 'complete'>, nowSec: number): number | null {
  if (t.complete || t.downRate <= 0 || t.size <= t.done) return null
  return nowSec + Math.ceil((t.size - t.done) / t.downRate)
}

/** Downloads in the order they will land: soonest first, those with no rate after. Names break ties. */
export function arrivingOrder(torrents: readonly Torrent[], nowSec: number): { t: Torrent; lands: number | null }[] {
  const out = torrents.filter((t) => t.status === 'downloading').map((t) => ({ t, lands: landsAt(t, nowSec) }))
  out.sort((a, b) => (a.lands ?? Infinity) - (b.lands ?? Infinity) || (a.t.name < b.t.name ? -1 : a.t.name > b.t.name ? 1 : 0))
  return out
}

/** The disk to put on the stat card: the fullest one that has a reading, else the first. */
export function fullestDisk(disks: readonly DiskView[]): DiskView | undefined {
  let best: DiskView | undefined
  for (const d of disks) if (d.state !== 'unknown' && (!best || d.usedPercent > best.usedPercent)) best = d
  return best ?? disks[0]
}

/** Day labels for the week chart, from the server's "YYYY-MM-DD" (read as a calendar day, not a moment). */
export function weekdayOf(day: string): string {
  const [y, m, d] = day.split('-').map(Number)
  return new Intl.DateTimeFormat('en-US', { weekday: 'short' }).format(new Date(y, m - 1, d))
}

/** The same day written out for the chart's readout: "Sun, Nov 29". */
export function dateOf(day: string): string {
  const [y, m, d] = day.split('-').map(Number)
  return new Intl.DateTimeFormat('en-US', { weekday: 'short', month: 'short', day: 'numeric' }).format(new Date(y, m - 1, d))
}
