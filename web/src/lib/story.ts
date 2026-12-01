// "Its story": what Agos recorded about one torrent, in plain sentences.
import { bytes } from './format'
import type { ActivityRow } from './types'

/**
 * One activity row as a sentence. The row's detail means different things per
 * kind (a byte count, a label, a folder, a reason), so it is never printed as
 * it comes. internal/api/actions.go, internal/mover and internal/state write them.
 */
export function storySentence(row: Pick<ActivityRow, 'kind' | 'detail'>): string {
  const d = row.detail.trim()
  switch (row.kind) {
    case 'added':
      return d ? `Added to Agos with the label ${d}` : 'Added to Agos'
    case 'finished': {
      const n = Number(d)
      return d !== '' && Number.isFinite(n) && n > 0 ? `Finished downloading, ${bytes(n)}` : 'Finished downloading'
    }
    case 'labelled':
      return d ? `Labelled ${d}` : 'Label cleared'
    case 'moved':
      return d ? `Moved to ${d}` : 'Moved to its new folder'
    case 'move_failed':
      return d ? `Couldn't move it. ${d}` : "Couldn't move it"
    case 'removed':
      // A rule's removal ends `, by the rule "Old TV"`; the rest is kept as written.
      return d.startsWith('files deleted') ? `Removed, and its files deleted${d.slice('files deleted'.length)}`
        : d.startsWith('files kept') ? `Removed, files kept${d.slice('files kept'.length)}`
        : 'Removed'
    case 'grabbed':
      return d ? `Grabbed by a follow. ${d}` : 'Grabbed by a follow'
    case 'grab_failed':
      return d ? `Couldn't get it. ${d}` : "Couldn't get it"
    case 'stopped':
      return d ? `Stopped ${d}` : 'Stopped'
    case 'error':
      return 'Had a problem'
    default:
      return 'Something happened to it'
  }
}

/** The kinds that belong in a torrent's story (the others, such as rtorrent_up, have no torrent). */
export const STORY_KINDS = ['added', 'finished', 'labelled', 'moved', 'move_failed', 'removed', 'stopped', 'grabbed', 'grab_failed']

/** True for a step that went wrong, so the screen can tint it. */
export const isFailure = (row: Pick<ActivityRow, 'kind'>): boolean => row.kind === 'move_failed' || row.kind === 'grab_failed'
