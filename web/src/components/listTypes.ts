import type { FocusEvent, KeyboardEvent, MouseEvent, RefObject } from 'react'
import type { Torrent } from '../lib/types'
import type { ListApi } from '../lib/windowList'

/** What the table and the cards both take from the page. */
export interface ListProps {
  items: readonly Torrent[]
  selected: ReadonlySet<string>
  busy: ReadonlySet<string>
  needs: ReadonlySet<string>
  /** The row that is a tab stop and takes the arrow keys. */
  activeHash: string | null
  /** A hash to put focus on as soon as its row is on screen. */
  focusRef: RefObject<string | null>
  apiRef: RefObject<ListApi | null>
  onClick: (e: MouseEvent<HTMLElement>) => void
  onKeyDown: (e: KeyboardEvent<HTMLElement>) => void
  onFocus: (e: FocusEvent<HTMLElement>) => void
}

/** Which hash is the tab stop: the active one while on screen, else the first shown. */
export function tabStop(items: readonly Torrent[], first: number, last: number, active: string | null): string | undefined {
  for (let i = first; i <= last && i < items.length; i++) if (items[i].hash === active) return active
  return items[first]?.hash
}
