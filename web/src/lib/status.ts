import type { Status, Torrent } from './types'
import { eta, rate } from './format'

export const STATUS_TEXT: Record<Status, string> = {
  downloading: 'Arriving', seeding: 'Seeding', stopped: 'Stopped', checking: 'Checking', error: 'Problem', moving: 'Moving',
}
/** The dot colour class from the mockup: a accent, g green, w amber, b red, o hollow. */
export const STATUS_DOT: Record<Status, string> = {
  downloading: 'a', seeding: 'g', stopped: 'o', checking: 'w', error: 'b', moving: 'w',
}

/** "3 seeds, 2 leechers": who this torrent is connected to right now. A seed has all of it; a leecher is still downloading. */
export function swarm(t: Pick<Torrent, 'peers' | 'seeds'>): string {
  const seeds = Math.max(0, Math.min(t.seeds ?? 0, t.peers))
  const leechers = Math.max(0, t.peers - seeds)
  return `${seeds.toLocaleString()} ${seeds === 1 ? 'seed' : 'seeds'}, ${leechers.toLocaleString()} ${leechers === 1 ? 'leecher' : 'leechers'}`
}

/** The small line under a name. */
export function subline(t: Torrent): string {
  if (t.status === 'error') return t.message
  if (t.status === 'downloading') {
    const left = eta(t)
    const speed = t.downRate > 0 ? `${rate(t.downRate)}${left === '—' ? '' : ` · lands ${left}`}` : 'Waiting for peers'
    return `${speed} · ${swarm(t)}`
  }
  if (t.status === 'seeding' && t.upRate > 0) return `Sending ${rate(t.upRate)}`
  return ''
}

export const initial = (name: string): string => (name.trim()[0] ?? '?').toUpperCase()
