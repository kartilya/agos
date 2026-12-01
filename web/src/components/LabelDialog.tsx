import { useTorrents } from '../lib/live'
import { LabelPicker } from './LabelPicker'

/** The label picker for a screen that does not otherwise follow every torrent: it reads the list only while it is open. */
export function LabelDialog({ count, onConfirm, onClose }: { count: number; onConfirm: (label: string) => void; onClose: () => void }) {
  const all = useTorrents()
  return <LabelPicker count={count} all={all} onConfirm={onConfirm} onClose={onClose} />
}
