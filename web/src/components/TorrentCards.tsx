import { memo, useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { withBase } from '../lib/base'
import { useFlip } from '../lib/flip'
import { ago, bytes, ratio } from '../lib/format'
import { probe } from '../lib/probe'
import { subline } from '../lib/status'
import { useLabelTone } from '../lib/live'
import { tileGradient } from '../lib/tile'
import type { Torrent } from '../lib/types'
import { useTop, useWindowList } from '../lib/windowList'
import { Bar, Status, Tick } from './ListParts'
import { tabStop, type ListProps } from './listTypes'

export const CARD_H = 224
export const CARD_GAP = 14
const CARD_MIN = 250

interface CardProps {
  t: Torrent
  col: number
  y: number
  selected: boolean
  busy: boolean
  needs: boolean
  tabbable: boolean
}

const Card = memo(function Card({ t, col, y, selected, busy, needs, tabbable }: CardProps) {
  const tone = useLabelTone()
  probe.row?.(t.hash)
  const sub = subline(t)
  const style = { '--c': col, transform: `translate(calc(${col} * (100% + ${CARD_GAP}px)), ${y}px)` } as CSSProperties
  return (
    <div role="listitem" className="card tc" data-hash={t.hash} tabIndex={tabbable ? 0 : -1} data-selected={selected || undefined} aria-busy={busy || undefined} style={style}>
      <div className="art" style={{ background: tileGradient(tone(t.label)) }}>
        <span className="tickbox">
          <Tick name={t.name} checked={selected} />
        </span>
        <a href={withBase(`/torrents/${t.hash}`)} tabIndex={-1}>
          {t.name}
        </a>
      </div>
      <div className="b">
        <div className="x">
          {t.label && <span className="tag">{t.label}</span>}
          <Status t={t} busy={busy} />
        </div>
        <Bar t={t} />
        <p className="sub">
          {needs && <b className="need">Needs you</b>}
          {needs && sub ? ' · ' : ''}
          {sub}
        </p>
        <dl className="kv">
          <div>
            <dt>Size</dt>
            <dd>{bytes(t.size)}</dd>
          </div>
          <div>
            <dt>Ratio</dt>
            <dd>{ratio(t.ratio, t.complete)}</dd>
          </div>
          <div>
            <dt>Added</dt>
            <dd>{ago(t.added)}</dd>
          </div>
        </dl>
      </div>
    </div>
  )
})

/** How many cards fit across a box this wide. */
export function columnsFor(width: number): number {
  return Math.max(1, Math.floor((width + CARD_GAP) / (CARD_MIN + CARD_GAP)))
}

export function TorrentCards({ items, selected, busy, needs, activeHash, focusRef, apiRef, onClick, onKeyDown, onFocus }: ListProps) {
  const box = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  const top = useTop(box)
  const cols = width > 0 ? columnsFor(width) : 1
  const v = useWindowList({ count: Math.ceil(items.length / cols), rowHeight: CARD_H + CARD_GAP, top, padEnd: 96, overscan: 2 })

  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    setWidth(el.clientWidth)
    if (typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver(() => setWidth(el.clientWidth))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  useFlip(box)
  useLayoutEffect(() => {
    apiRef.current = { scrollToIndex: (i) => v.scrollToIndex(Math.floor(i / cols)), cols }
  })
  useLayoutEffect(() => {
    const h = focusRef.current
    if (!h) return
    const el = box.current?.querySelector<HTMLElement>(`[data-hash="${h}"]`)
    if (el) {
      el.focus()
      focusRef.current = null
    }
  })

  const rows = v.getVirtualItems()
  const firstIdx = rows.length ? rows[0].index * cols : 0
  const lastIdx = rows.length ? Math.min(items.length - 1, rows[rows.length - 1].index * cols + cols - 1) : -1
  const stop = tabStop(items, firstIdx, lastIdx, activeHash)
  const cards = []
  for (const r of rows) {
    for (let c = 0; c < cols; c++) {
      const t = items[r.index * cols + c]
      if (!t) break
      cards.push(
        <Card
          key={t.hash}
          t={t}
          col={c}
          y={r.start - top}
          selected={selected.has(t.hash)}
          busy={busy.has(t.hash)}
          needs={needs.has(t.hash)}
          tabbable={t.hash === stop}
        />,
      )
    }
  }
  return (
    <div
      ref={box}
      role="list"
      aria-label="Torrents"
      className="cardlist"
      style={{ height: v.getTotalSize(), '--cols': cols, '--gap': `${CARD_GAP}px`, '--card-h': `${CARD_H}px` } as CSSProperties}
      onClick={onClick}
      onKeyDown={onKeyDown}
      onFocus={onFocus}
    >
      {cards}
    </div>
  )
}
