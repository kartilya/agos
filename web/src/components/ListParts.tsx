import type { ChangeEventHandler } from 'react'
import { Icon } from '../app/icons'
import { progress } from '../lib/filter'
import { STATUS_DOT, STATUS_TEXT } from '../lib/status'
import type { Torrent } from '../lib/types'

const noop: ChangeEventHandler = () => {}

/** The tick box. The page reads its clicks (so Shift works); the box itself is not a tab stop, the row is. */
export function Tick({ name, checked }: { name: string; checked: boolean }) {
  return <input type="checkbox" className="tick" tabIndex={-1} checked={checked} onChange={noop} aria-label={`Select ${name}`} />
}

/** Status words with their dot, and a spinner while an action on this torrent is on its way. */
export function Status({ t, busy }: { t: Torrent; busy: boolean }) {
  return (
    <span className="st">
      <i className={`dot ${STATUS_DOT[t.status]}`} aria-hidden="true" />
      {STATUS_TEXT[t.status]}
      {(busy || t.status === 'moving') && (
        <>
          <span className="spin" aria-hidden="true" />
          <span className="sr-only">Working</span>
        </>
      )}
    </span>
  )
}

export function Bar({ t }: { t: Torrent }) {
  const p = Math.floor(progress(t) * 100)
  return (
    <span className="prog">
      <span className={`bar ${p < 100 ? 'a' : ''}`} aria-hidden="true">
        <i style={{ width: `${p}%` }} />
      </span>
      {p}%
    </span>
  )
}

export function SortIcon({ dir }: { dir: 'asc' | 'desc' }) {
  return <Icon name={dir === 'asc' ? 'arrowUp' : 'arrowDown'} />
}
