import { Icon, type IconName } from '../app/icons'
import type { BulkChoice } from './BulkBar'
import { useClient } from '../lib/client'
import type { Torrent } from '../lib/types'

export const PAUSED_REASON = 'Actions are paused while Agos moves this torrent.'

/**
 * The same five actions as the list's bulk bar, for this one torrent. While it
 * is being moved they stay in the tab order (a disabled button would vanish from
 * it) but do nothing, and the reason is on the page, tied to each of them.
 */
export function DetailActions({ t, paused, reasonId, onChoose }: { t: Torrent; paused: boolean; reasonId: string; onChoose: (c: BulkChoice) => void }) {
  const { can } = useClient()
  const running = t.active || t.status === 'downloading' || t.status === 'seeding' || t.status === 'checking'
  const buttons: { id: BulkChoice; text: string; icon: IconName; danger?: boolean }[] = [
    running ? { id: 'stop', text: 'Stop', icon: 'stop' } : { id: 'start', text: 'Start', icon: 'play' },
    { id: 'label', text: 'Label', icon: 'tag' },
    ...(can.mover ? [{ id: 'move' as const, text: 'Move to…', icon: 'folder' as const }] : []),
    { id: 'recheck', text: 'Recheck', icon: 'refresh' },
    { id: 'remove', text: 'Remove', icon: 'trash', danger: true },
  ]
  return (
    <div className="dacts" role="group" aria-label="Actions for this torrent">
      {buttons.map((b) => (
        <button
          key={b.id}
          type="button"
          className={`btn sm ${b.id === 'stop' || b.id === 'start' ? '' : 'ghost'} ${b.danger ? 'danger-text' : ''}`}
          aria-disabled={paused || undefined}
          aria-describedby={paused ? reasonId : undefined}
          onClick={() => {
            if (!paused) onChoose(b.id)
          }}
        >
          <Icon name={b.icon} />
          {b.text}
        </button>
      ))}
    </div>
  )
}
