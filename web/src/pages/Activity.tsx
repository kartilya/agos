import { useEffect, useMemo, useRef } from 'react'
import { Link, useLocation, useSearch } from 'wouter'
import { useWindowVirtualizer } from '@tanstack/react-virtual'
import { Icon } from '../app/icons'
import { ACTIVITY_FILTERS, filterFromSearch, rowText, searchFor, stamp } from '../lib/activity'
import { useLabelTone, useLive, useTorrent, useTorrents } from '../lib/live'
import { initial } from '../lib/status'
import { chooseSeg } from '../lib/transition'
import { useActivity } from '../lib/useActivity'
import { useClient } from '../lib/client'
import { useMinute } from '../lib/useHome'
import { useTop } from '../lib/windowList'
import type { ActivityRow } from '../lib/types'

const ROW = 60
/** Rows drawn beyond the screen, each way. */
const OVERSCAN = 8
/** Ask for the next page when the last row drawn is this close to the end of what is loaded. */
const NEAR_END = 20

function Row({ r, index, exists, now, y, measure }: { r: ActivityRow; index: number; exists: boolean | null; now: Date; y: number; measure: (el: HTMLElement | null) => void }) {
  const { name: clientName } = useClient()
  const t = rowText(r, clientName)
  const label = t.who
  const live = useTorrent(r.hash ?? '')
  const tone = useLabelTone()
  return (
    <li
      ref={measure}
      className="act-row"
      style={{ transform: `translateY(${y}px)` }}
      data-bad={t.bad ? '' : undefined}
      data-index={index}
      aria-posinset={index + 1}
      aria-setsize={-1}
    >
      <time dateTime={new Date(r.at * 1000).toISOString()}>{stamp(r.at, now)}</time>
      <span className="av" style={{ background: tone(live?.label ?? '') }} aria-hidden="true">
        {initial(label)}
      </span>
      <p>
        {exists ? (
          <Link href={`/torrents/${r.hash}`} className="rowlink">
            <b>{label}</b>
          </Link>
        ) : (
          <b>{label}</b>
        )}{' '}
        <span className="said">{t.said}</span>
        {t.more && <small className="more-line">{t.more}</small>}
      </p>
      {exists === false && r.hash && <span className="tag gone">Removed</span>}
    </li>
  )
}

function Skeleton() {
  return (
    <div className="act-sk" role="status" aria-label="Loading activity">
      {[0, 1, 2, 3, 4, 5].map((i) => (
        <div key={i} className="act-skrow" aria-hidden="true">
          <span className="sk-line" style={{ width: 48 }} />
          <span className="sk-dial" style={{ width: 22, height: 22, borderRadius: 7 }} />
          <span className="sk-line" style={{ width: `${72 - i * 6}%` }} />
        </div>
      ))}
    </div>
  )
}

export function Activity() {
  const search = useSearch()
  const [, navigate] = useLocation()
  const filter = useMemo(() => filterFromSearch(search), [search])
  const live = useLive()
  const torrents = useTorrents()
  const have = useMemo(() => new Set(torrents.map((t) => t.hash)), [torrents])

  const listRef = useRef<HTMLOListElement>(null)
  /** The person is reading the top when the list's first row is on or just above the screen's top edge. */
  const atTop = () => (listRef.current?.getBoundingClientRect().top ?? 0) >= -ROW
  const feed = useActivity(filter.kinds, atTop)
  const { rows } = feed

  const now = useMinute()
  // Where the rows start in the page; the toolbar above may wrap to two lines.
  const top = useTop(listRef)

  const v = useWindowVirtualizer({
    count: rows.length,
    estimateSize: () => ROW,
    overscan: OVERSCAN,
    scrollMargin: top,
    getItemKey: (i) => rows[i]?.id ?? i,
  })
  const items = v.getVirtualItems()
  const last = items.length ? items[items.length - 1].index : -1

  useEffect(() => {
    if (feed.more && !feed.error && !feed.loadingMore && last >= rows.length - NEAR_END) feed.loadMore()
    // feed's functions are stable per filter; its fields are listed
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [last, rows.length, feed.more, feed.error, feed.loadingMore])

  const pick = (id: string) => {
    const f = ACTIVITY_FILTERS.find((x) => x.id === id)!
    navigate(`/activity${searchFor(f)}`, { replace: true })
  }
  const jump = () => {
    feed.showWaiting()
    window.scrollTo({ top: Math.max(0, top - 80), behavior: window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' })
  }

  const n = feed.waiting.length
  const empty = !feed.loading && !feed.error && rows.length === 0
  return (
    <div className="activity">
      <div className="tools">
        <div className="seg" role="group" aria-label="Show">
          {ACTIVITY_FILTERS.map((f) => (
            <button key={f.id} type="button" aria-pressed={f.id === filter.id} onClick={(e) => chooseSeg(e.currentTarget, () => pick(f.id))}>
              {f.label}
            </button>
          ))}
        </div>
      </div>

      {n > 0 && (
        <div className="newbar">
          <button type="button" className="btn sm" onClick={jump}>
            <Icon name="arrowUp" />
            {n.toLocaleString()} new
          </button>
        </div>
      )}

      <section className="card feed" aria-label="Activity, newest first" aria-busy={feed.loading || undefined}>
        {feed.loading && <Skeleton />}
        {feed.error && rows.length === 0 && !feed.loading && (
          <div className="inline-fail" role="alert">
            <p>{feed.error}</p>
            <button type="button" className="btn sm" onClick={feed.retry}>
              Try again
            </button>
          </div>
        )}
        {empty && (
          <div className="empty">
            <h2>{filter.id === 'all' ? 'Nothing has happened yet' : 'Nothing here'}</h2>
            <p className="hint">
              {filter.id === 'all' ? 'Torrents that are added, finish or move will show up here.' : 'No entries match this view yet.'}
            </p>
            {filter.id !== 'all' && (
              <button type="button" className="btn sm ghost" onClick={() => pick('all')}>
                Show everything
              </button>
            )}
          </div>
        )}
        <ol ref={listRef} className="act-list" style={{ height: v.getTotalSize() }}>
          {items.map((it) => {
            const r = rows[it.index]
            if (!r) return null
            return <Row key={it.key} r={r} index={it.index} exists={r.hash && live.loaded ? have.has(r.hash) : null} now={now} y={it.start - v.options.scrollMargin} measure={v.measureElement} />
          })}
        </ol>
        {rows.length > 0 && (
          <div className="act-foot">
            {feed.error ? (
              <div className="inline-fail" role="alert">
                <p>{feed.error} What is loaded is still here.</p>
                <button type="button" className="btn sm" onClick={feed.retry}>
                  Try again
                </button>
              </div>
            ) : feed.loadingMore ? (
              <p className="hint" role="status">
                Loading more…
              </p>
            ) : !feed.more ? (
              <p className="hint">That is everything Agos has recorded: {rows.length.toLocaleString()} {rows.length === 1 ? 'entry' : 'entries'}.</p>
            ) : null}
          </div>
        )}
      </section>
    </div>
  )
}
