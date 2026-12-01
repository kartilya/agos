// The Health rows of one torrent, worked out from what the live store holds,
// plus the one disk reading that comes from /api/home.
import { bytes, rate } from './format'
import { trackerSentence } from './tracker'
import type { AttentionItem, DiskView, Torrent } from './types'

/** `off`: the client has no disk readings, so there is nothing to ask for or show. */
export type DiskReading = { state: 'off' } | { state: 'loading' } | { state: 'failed' } | { state: 'ready'; disks: readonly DiskView[] }

export interface HealthRow {
  id: 'move' | 'tracker' | 'files' | 'peers' | 'disk'
  label: string
  text: string
  /** The original wording, when `text` rewrote it. Shown smaller. */
  detail?: string
  /** Something is wrong: the row is tinted and says so in words too. */
  warn: boolean
}

const trim = (p: string) => (p.length > 1 ? p.replace(/\/+$/, '') : p)

/**
 * The disk holding a folder. The server lists one reading per disk, with every watched folder on it
 * in `paths`; the folder that is the longest one at or above `dir` decides, across all disks.
 */
export function diskFor(dir: string, disks: readonly DiskView[]): DiskView | undefined {
  const d = trim(dir)
  let best: DiskView | undefined
  let bestLen = -1
  for (const disk of disks) {
    for (const raw of new Set([disk.path, ...(disk.paths ?? [])])) {
      const p = trim(raw)
      const holds = d === p || p === '/' || d.startsWith(p + '/')
      if (holds && p.length > bestLen) {
        best = disk
        bestLen = p.length
      }
    }
  }
  return best
}

function diskRow(t: Torrent, r: Exclude<DiskReading, { state: 'off' }>): HealthRow {
  const row = (text: string, warn = false): HealthRow => ({ id: 'disk', label: 'Disk', text, warn })
  if (r.state === 'loading') return row('Reading the disk…')
  if (r.state === 'failed') return row("Couldn't read the disk space")
  const d = diskFor(t.dir, r.disks)
  if (!d) return row('No reading for this folder')
  if (d.state === 'unknown') return row('Not measured lately')
  const free = `${bytes(d.free)} free where it saves`
  return d.state === 'low' ? row(`${free}, ${d.usedPercent}% full`, true) : row(free)
}

function peersRow(t: Torrent): HealthRow {
  const row = (text: string, warn = false): HealthRow => ({ id: 'peers', label: 'Peers', text, warn })
  if (!t.active && t.status === 'stopped') return row('None, it is stopped')
  if (t.status === 'downloading' && t.peers === 0) return row('Nobody to download from yet', true)
  const parts = [`${t.peers.toLocaleString()} connected`]
  if (t.downRate > 0) parts.push(`receiving ${rate(t.downRate)}`)
  if (t.upRate > 0) parts.push(`sending ${rate(t.upRate)}`)
  return row(parts.join(', '))
}

/** What to show under Health, in order. `attention` is what the server says needs the person. */
export function healthRows(t: Torrent, disk: DiskReading, attention: readonly AttentionItem[] = []): HealthRow[] {
  const rows: HealthRow[] = []
  const failedMove = attention.find((a) => a.hash === t.hash && a.kind === 'move_failed')
  if (t.status === 'moving') rows.push({ id: 'move', label: 'Move', text: 'Moving. Agos is moving its files to their new folder.', warn: false })
  else if (failedMove) rows.push({ id: 'move', label: 'Move', text: failedMove.reason, warn: true })

  if (t.message) {
    const m = trackerSentence(t.message)
    rows.push({ id: 'tracker', label: 'Tracker', text: m.text, detail: m.detail ?? undefined, warn: true })
  }
  else rows.push({ id: 'tracker', label: 'Tracker', text: t.active ? 'Announcing, no errors' : 'Stopped, so not announcing', warn: false })

  rows.push({
    id: 'files', label: 'Files', warn: false,
    text: t.hashing || t.status === 'checking' ? 'Being checked' : t.complete ? `All of it is here (${bytes(t.size)})` : `${bytes(t.done)} of ${bytes(t.size)} here`,
  })
  rows.push(peersRow(t))
  if (disk.state !== 'off') rows.push(diskRow(t, disk))
  return rows
}
