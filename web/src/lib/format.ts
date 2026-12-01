// Number and time formatting. Every numeral is tabular (base.css sets
// font-variant-numeric on the whole page), so columns of these line up.
import type { Torrent } from './types'

const DASH = '—'
const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB']

/** 1536 is "1.5 KB". Powers of 1024. */
export function bytes(n: number): string {
  if (!Number.isFinite(n) || n < 0) return DASH
  if (n < 1024) return `${Math.round(n)} B`
  let i = 0
  let v = n
  // Compare the rounded value, so 1,048,575 B reads "1.0 MB", never "1024.0 KB".
  while (i < UNITS.length - 1 && Math.round(v * 10) / 10 >= 1024) {
    v /= 1024
    i++
  }
  return `${v.toFixed(1)} ${UNITS[i]}`
}

export function rate(n: number): string {
  const b = bytes(n)
  return b === DASH ? b : `${b}/s`
}

/** Share ratio; a torrent that has not finished has none yet. */
export function ratio(n: number, complete: boolean): string {
  return complete && Number.isFinite(n) ? n.toFixed(2) : DASH
}

const now = () => Math.floor(Date.now() / 1000)

/** "8 min ago", "5 h ago", "2 d ago", and a date after a week. */
export function ago(unix: number, at: number = now()): string {
  if (!unix || unix <= 0) return DASH
  const s = Math.max(0, at - unix)
  if (s < 60) return 'just now'
  if (s < 3600) return `${Math.floor(s / 60)} min ago`
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`
  if (s < 7 * 86400) return `${Math.floor(s / 86400)} d ago`
  return new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' }).format(new Date(unix * 1000))
}

/** "Nov 27, 2026, 1:36 PM" in the viewer's time zone; a dash for no time. */
export function dateTime(unix: number): string {
  if (!unix || unix <= 0) return DASH
  return new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(unix * 1000))
}

/** "1:36 PM" in the viewer's time zone. */
export function clock(unix: number): string {
  return new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit' }).format(new Date(unix * 1000))
}

/** A clock time with seconds, for "live as of": the seconds show it is still ticking. */
export function clockSeconds(unix: number): string {
  return new Intl.DateTimeFormat('en-US', { hour: 'numeric', minute: '2-digit', second: '2-digit' }).format(new Date(unix * 1000))
}

/** When a download will finish: a clock time today, else "in 3 d". */
export function eta(t: Pick<Torrent, 'size' | 'done' | 'downRate' | 'complete'>, at: number = now()): string {
  if (t.complete || t.downRate <= 0 || t.size <= t.done) return DASH
  const secs = Math.ceil((t.size - t.done) / t.downRate)
  if (secs >= 86400) return `in ${Math.floor(secs / 86400)} d`
  return clock(at + secs)
}

/** "1 torrent", "12 torrents". */
export function torrents(n: number): string {
  return `${n.toLocaleString()} ${n === 1 ? 'torrent' : 'torrents'}`
}
