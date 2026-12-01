// What the Torrents page was showing (state, label, tracker, search, sort, saved filter),
// kept for the tab's session so that opening a torrent and coming back lands on
// the same list. An address that names a view (?filter=, ?saved=, ?added=) wins.
import { DEFAULT_SORT, FILTERS, SORT_LABELS, type Filter, type Sort } from './filter'

export interface TorrentsView {
  filter: Filter
  /** null: any label. '': only torrents with no label. */
  label: string | null
  /** null: any tracker. '': only torrents with none. */
  tracker: string | null
  query: string
  sort: Sort
  saved: number | null
}
export const VIEW_KEY = 'agos-torrents-view'
export const DEFAULT_VIEW: TorrentsView = { filter: 'all', label: null, tracker: null, query: '', sort: DEFAULT_SORT, saved: null }

/** The view kept for this tab, or the default when there is none or it can't be read. */
export function recallView(): TorrentsView {
  try {
    const v = JSON.parse(sessionStorage.getItem(VIEW_KEY) ?? 'null') as Partial<TorrentsView> | null
    if (!v || typeof v !== 'object') return DEFAULT_VIEW
    const saved = Number.isInteger(v.saved) && (v.saved as number) > 0 ? (v.saved as number) : null
    return {
      // A saved filter and the other controls don't combine.
      filter: saved === null && FILTERS.some((f) => f.id === v.filter) ? (v.filter as Filter) : 'all',
      label: saved === null && typeof v.label === 'string' ? v.label : null,
      tracker: saved === null && typeof v.tracker === 'string' ? v.tracker : null,
      query: saved === null && typeof v.query === 'string' ? v.query : '',
      sort: v.sort && v.sort.key in SORT_LABELS && (v.sort.dir === 'asc' || v.sort.dir === 'desc') ? { key: v.sort.key, dir: v.sort.dir } : DEFAULT_SORT,
      saved,
    }
  } catch {
    return DEFAULT_VIEW // storage blocked or not ours: the default view
  }
}

export function keepView(v: TorrentsView): void {
  try {
    sessionStorage.setItem(VIEW_KEY, JSON.stringify(v))
  } catch {
    // the view lasts until the page is left
  }
}
