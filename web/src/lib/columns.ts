// The table's columns: which exist, which show, and how wide the table must
// be to hold them. The choice is kept in this browser.
import { useState } from 'react'
import { SORT_LABELS, type SortKey } from './filter'

export interface Column {
  key: SortKey
  /** The header's words; the sort menu's longer name is SORT_LABELS[key]. */
  head: string
  /** Pixels; 0 for the name, which takes the room that is left. */
  width: number
  /** Always shown. */
  fixed?: boolean
  /** Shown until the person says otherwise. */
  on?: boolean
}

/** Every column, in the order the table shows them. */
export const COLUMNS: readonly Column[] = [
  { key: 'name', head: SORT_LABELS.name, width: 0, fixed: true },
  { key: 'label', head: SORT_LABELS.label, width: 120, on: true },
  { key: 'status', head: SORT_LABELS.status, width: 120, fixed: true },
  { key: 'progress', head: SORT_LABELS.progress, width: 140, fixed: true },
  { key: 'size', head: SORT_LABELS.size, width: 90, on: true },
  { key: 'ratio', head: SORT_LABELS.ratio, width: 70, on: true },
  { key: 'down', head: 'Down', width: 96 },
  { key: 'up', head: 'Up', width: 96 },
  { key: 'uploaded', head: SORT_LABELS.uploaded, width: 96 },
  { key: 'seeds', head: SORT_LABELS.seeds, width: 70 },
  { key: 'peers', head: SORT_LABELS.peers, width: 70 },
  { key: 'added', head: 'Added', width: 100, on: true },
  { key: 'finished', head: 'Finished', width: 100 },
  { key: 'lastActive', head: SORT_LABELS.lastActive, width: 100 },
  { key: 'tracker', head: SORT_LABELS.tracker, width: 150 },
  { key: 'folder', head: SORT_LABELS.folder, width: 190 },
]
/** The columns a person can switch on and off. */
export const OPTIONAL = COLUMNS.filter((c) => !c.fixed)
export const DEFAULT_COLUMNS: readonly SortKey[] = OPTIONAL.filter((c) => c.on).map((c) => c.key)
export const COLUMNS_KEY = 'agos-columns'

/** The narrowest the name may get before the table scrolls sideways instead. */
const NAME_MIN = 260
const TICK = 44

/** The columns to draw: the fixed ones and the chosen ones, in table order. */
export function shownColumns(chosen: readonly SortKey[]): Column[] {
  return COLUMNS.filter((c) => c.fixed || chosen.includes(c.key))
}

/** The width the table needs to show these columns with a readable name. */
export function tableWidth(shown: readonly Column[]): number {
  return TICK + NAME_MIN + shown.reduce((w, c) => w + c.width, 0)
}

function initial(): readonly SortKey[] {
  try {
    const v = JSON.parse(localStorage.getItem(COLUMNS_KEY) ?? 'null') as unknown
    if (Array.isArray(v)) return OPTIONAL.filter((c) => v.includes(c.key)).map((c) => c.key)
  } catch {
    // storage blocked or not ours: the default columns
  }
  return DEFAULT_COLUMNS
}

/** The chosen optional columns, remembered in localStorage. */
export function useColumns(): [readonly SortKey[], (keys: readonly SortKey[]) => void] {
  const [chosen, set] = useState<readonly SortKey[]>(initial)
  return [
    chosen,
    (keys) => {
      // Table order, whatever order they were ticked in.
      const next = OPTIONAL.filter((c) => keys.includes(c.key)).map((c) => c.key)
      set(next)
      try {
        localStorage.setItem(COLUMNS_KEY, JSON.stringify(next))
      } catch {
        // the choice lasts until reload
      }
    },
  ]
}
