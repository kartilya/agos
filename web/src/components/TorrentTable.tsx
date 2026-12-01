import { type CSSProperties, type ReactNode, memo, useLayoutEffect, useRef, useState } from 'react'
import { withBase } from '../lib/base'
import { useFlip } from '../lib/flip'
import { tableWidth, type Column } from '../lib/columns'
import { folder } from '../lib/dataPath'
import type { Sort, SortKey } from '../lib/filter'
import { ago, bytes, rate, ratio } from '../lib/format'
import { probe } from '../lib/probe'
import { initial, subline } from '../lib/status'
import { useLabelTone } from '../lib/live'
import type { Torrent } from '../lib/types'
import { useTop, useWindowList } from '../lib/windowList'
import { Bar, SortIcon, Status, Tick } from './ListParts'
import { tabStop, type ListProps } from './listTypes'

export const ROW_H = 53
const HEAD_H = 40
/** The card's side padding, which the table does not get. */
const PAD = 24

const DASH = '—'
/** What one cell says. Name, status and progress have cells of their own. */
function cell(t: Torrent, key: SortKey): ReactNode {
  switch (key) {
    case 'label': return t.label && <span className="tag">{t.label}</span>
    case 'size': return bytes(t.size)
    case 'ratio': return ratio(t.ratio, t.complete)
    case 'down': return t.downRate > 0 ? rate(t.downRate) : DASH
    case 'up': return t.upRate > 0 ? rate(t.upRate) : DASH
    case 'uploaded': return bytes(t.upTotal)
    case 'seeds': return t.seeds.toLocaleString()
    case 'peers': return t.peers.toLocaleString()
    case 'added': return ago(t.added)
    case 'finished': return t.finished > 0 ? ago(t.finished) : DASH
    case 'lastActive': return t.upRate > 0 || t.downRate > 0 ? 'now' : ago(t.lastActive)
    case 'tracker': return t.tracker || DASH
    case 'folder': return folder(t) || DASH
    default: return null
  }
}
/** Long values are cut short in their cell; the whole value shows on hover. */
const full = (t: Torrent, key: SortKey) => (key === 'folder' ? folder(t) : key === 'tracker' ? t.tracker : '') || undefined

interface RowProps {
  t: Torrent
  cols: readonly Column[]
  index: number
  selected: boolean
  busy: boolean
  needs: boolean
  tabbable: boolean
}

// A row re-renders only when its own torrent or one of these flags changes.
const Row = memo(function Row({ t, cols, index, selected, busy, needs, tabbable }: RowProps) {
  const tone = useLabelTone()
  probe.row?.(t.hash)
  const sub = subline(t)
  return (
    <tr data-hash={t.hash} aria-rowindex={index + 2} tabIndex={tabbable ? 0 : -1} data-selected={selected || undefined} aria-busy={busy || undefined}>
      <td className="c-tick">
        <Tick name={t.name} checked={selected} />
      </td>
      <th scope="row" className="c-name">
        <span className="nm">
          <span className="av" style={{ background: tone(t.label) }} aria-hidden="true">
            {initial(t.name)}
          </span>
          <span className="nt">
            <a href={withBase(`/torrents/${t.hash}`)} tabIndex={-1}>
              {t.name}
            </a>
            {(sub || needs) && (
              <small>
                {needs && <b className="need">Needs you</b>}
                {needs && sub ? ' · ' : ''}
                {sub}
              </small>
            )}
          </span>
        </span>
      </th>
      {cols.map((c) =>
        c.key === 'name' ? null : c.key === 'status' ? (
          <td key={c.key} className="c-status">
            <Status t={t} busy={busy} />
          </td>
        ) : c.key === 'progress' ? (
          <td key={c.key} className="c-progress">
            <Bar t={t} />
          </td>
        ) : (
          <td key={c.key} className={`${c.key === 'label' ? '' : 'm '}c-${c.key}`} title={full(t, c.key)}>
            {cell(t, c.key)}
          </td>
        ),
      )}
    </tr>
  )
})

export function TorrentTable({
  items, selected, busy, needs, activeHash, focusRef, apiRef, sort, onSort, onClick, onKeyDown, onFocus, headTick, columns,
}: ListProps & { sort: Sort; onSort: (k: SortKey) => void; /** The columns to draw, from shownColumns. */ columns: readonly Column[]; /** What sits above the tick boxes: the page's "select all". */ headTick?: ReactNode }) {
  const body = useRef<HTMLTableSectionElement>(null)
  const wrap = useRef<HTMLDivElement>(null)
  // With more columns than the page has room for, the table keeps its width
  // and scrolls sideways inside its card; the name stays in view.
  const need = tableWidth(columns)
  const [scrolls, setScrolls] = useState(false)
  useLayoutEffect(() => {
    const el = wrap.current
    if (!el) return
    const measure = () => setScrolls(el.clientWidth > 0 && el.clientWidth < need + PAD)
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(measure)
    ro.observe(el)
    return () => ro.disconnect()
  }, [need])
  const top = useTop(body)
  useFlip(body)
  const v = useWindowList({ count: items.length, rowHeight: ROW_H, top, padStart: HEAD_H, padEnd: 96 })
  const rows = v.getVirtualItems()

  useLayoutEffect(() => {
    apiRef.current = { scrollToIndex: (i) => v.scrollToIndex(i), cols: 1 }
  })
  useLayoutEffect(() => {
    const h = focusRef.current
    if (!h) return
    const el = body.current?.querySelector<HTMLElement>(`[data-hash="${h}"]`)
    if (el) {
      el.focus()
      focusRef.current = null
    }
  })

  const before = rows.length ? rows[0].start - top : 0
  const after = rows.length ? v.getTotalSize() - (rows[rows.length - 1].end - top) : 0
  const stop = tabStop(items, rows[0]?.index ?? 0, rows.length ? rows[rows.length - 1].index : -1, activeHash)

  return (
    <div
      ref={wrap}
      className="listwrap"
      data-scrolls={scrolls || undefined}
      // A region that scrolls must be reachable from the keyboard.
      {...(scrolls ? { role: 'region', 'aria-label': 'Torrents table', tabIndex: 0 } : {})}
      style={{ '--need': `${need}px` } as CSSProperties}
    >
      <table aria-label="Torrents" aria-rowcount={items.length + 1}>
        <thead>
          <tr aria-rowindex={1}>
            <th scope="col" className="c-tick">
              {headTick ?? <span className="sr-only">Select</span>}
            </th>
            {columns.map((c) => {
              const on = sort.key === c.key
              return (
                <th key={c.key} scope="col" className={`c-${c.key}`} aria-sort={on ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
                  <button type="button" className="sortbtn" onClick={() => onSort(c.key)}>
                    {c.head}
                    {on && <SortIcon dir={sort.dir} />}
                  </button>
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody ref={body} onClick={onClick} onKeyDown={onKeyDown} onFocus={onFocus}>
          {before > 0 && (
            <tr aria-hidden="true" className="gap" style={{ height: before }}>
              <td colSpan={columns.length + 1} />
            </tr>
          )}
          {rows.map((r) => {
            const t = items[r.index]
            return (
              <Row
                key={t.hash}
                t={t}
                cols={columns}
                index={r.index}
                selected={selected.has(t.hash)}
                busy={busy.has(t.hash)}
                needs={needs.has(t.hash)}
                tabbable={t.hash === stop}
              />
            )
          })}
          {after > 0 && (
            <tr aria-hidden="true" className="gap" style={{ height: after }}>
              <td colSpan={columns.length + 1} />
            </tr>
          )}
        </tbody>
      </table>
    </div>
  )
}
