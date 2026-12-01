import { Icon, type IconName } from '../app/icons'
import type { Kind } from '../lib/actions'
import { useClient } from '../lib/client'
import { bytes } from '../lib/format'

export type BulkChoice = Extract<Kind, 'start' | 'stop' | 'recheck'> | 'label' | 'move' | 'remove'

const BUTTONS: { id: BulkChoice; text: string; icon: IconName; danger?: boolean }[] = [
  { id: 'start', text: 'Start', icon: 'play' },
  { id: 'stop', text: 'Stop', icon: 'stop' },
  { id: 'label', text: 'Label', icon: 'tag' },
  { id: 'move', text: 'Move to…', icon: 'folder' },
  { id: 'recheck', text: 'Recheck', icon: 'refresh' },
  { id: 'remove', text: 'Remove', icon: 'trash', danger: true },
]

/** Shown while something is selected: what you can do to all of it at once. */
export function BulkBar({
  count, total, size, onChoose, onSelectAll, onClear,
}: {
  count: number
  /** How many the current filter shows. */
  total: number
  /** Bytes the selection holds. */
  size: number
  onChoose: (c: BulkChoice) => void
  onSelectAll: () => void
  onClear: () => void
}) {
  const { can } = useClient()
  // Moving files is the mover's job; a client without one has no such control.
  const buttons = can.mover ? BUTTONS : BUTTONS.filter((b) => b.id !== 'move')
  return (
    <div className="bulk" role="group" aria-label="Actions for the selected torrents">
      <p className="count" role="status">
        <b>{count.toLocaleString()} selected</b>
        <span className="hint"> · {bytes(size)}</span>
      </p>
      {count < total && (
        <button type="button" className="btn txt" onClick={onSelectAll}>
          Select all {total.toLocaleString()}
        </button>
      )}
      <div className="acts">
        {buttons.map((b) => (
          <button key={b.id} type="button" className={`btn sm ${b.danger ? 'ghost danger-text' : ''}`} onClick={() => onChoose(b.id)}>
            <Icon name={b.icon} />
            {b.text}
          </button>
        ))}
      </div>
      <button type="button" className="round clear" aria-label="Clear selection" onClick={onClear}>
        <Icon name="x" />
      </button>
    </div>
  )
}
