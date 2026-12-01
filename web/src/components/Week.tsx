import { memo, useEffect, useRef, useState } from 'react'
import { bytes } from '../lib/format'
import { dateOf, weekdayOf, type HomeBody } from '../lib/home'
import { probe } from '../lib/probe'

type Day = NonNullable<HomeBody['week']>[number]

/** The last seven days: how many torrents finished each day, and how much came in. */
export const Week = memo(function Week({ days }: { days: readonly Day[] | null }) {
  probe.home?.('week')
  // Which day's count is showing: the one under the pointer, focused, or tapped.
  const [shown, setShown] = useState<number | null>(null)
  const cols = useRef<HTMLOListElement>(null)
  useEffect(() => {
    if (shown === null) return
    // Escape puts it away without moving the pointer or focus; a tap elsewhere does the same on a phone.
    const key = (e: KeyboardEvent) => e.key === 'Escape' && setShown(null)
    const away = (e: PointerEvent) => !cols.current?.contains(e.target as Node) && setShown(null)
    document.addEventListener('keydown', key)
    document.addEventListener('pointerdown', away)
    return () => {
      document.removeEventListener('keydown', key)
      document.removeEventListener('pointerdown', away)
    }
  }, [shown])
  if (!days) {
    return (
      <section className="card week" aria-labelledby="week-h">
        <div className="hd">
          <h2 id="week-h">This week</h2>
        </div>
        <p className="hint">Couldn't load the week.</p>
      </section>
    )
  }
  const total = days.reduce((n, d) => n + d.finished, 0)
  const size = days.reduce((n, d) => n + d.bytes, 0)
  const peak = Math.max(1, ...days.map((d) => d.finished))
  return (
    <section className="card week" aria-labelledby="week-h">
      <div className="hd">
        <h2 id="week-h">This week</h2>
        <span className="r">7 days</span>
      </div>
      <p className="big">
        {total.toLocaleString()} finished
      </p>
      <p className="hint">{total === 0 ? 'Nothing has finished in the last 7 days.' : size > 0 ? `${bytes(size)} came in` : 'Finished downloading'}</p>
      <ol className="cols" aria-label="Finished each day" ref={cols} onPointerLeave={(e) => e.pointerType === 'mouse' && setShown(null)}>
        {days.map((d, i) => {
          const count = `${d.finished.toLocaleString()} finished`
          const came = d.bytes > 0 ? bytes(d.bytes) : ''
          return (
            <li key={d.day} className={[i === days.length - 1 ? 'today' : '', shown === i ? 'on' : ''].join(' ').trim()} style={{ '--h': `${d.finished ? Math.max(8, (d.finished / peak) * 100) : 4}%` } as React.CSSProperties}>
              <button type="button" className="colbtn" onPointerEnter={(e) => e.pointerType === 'mouse' && setShown(i)} onFocus={() => setShown(i)} onBlur={() => setShown(null)} onClick={() => setShown(i)}>
                <span className="col" aria-hidden="true" />
                <span className="sr-only">
                  {dateOf(d.day)}: {count}
                  {came && `, ${came}`}
                </span>
              </button>
              {/* The button's name already says this, so the bubble is for the eye only. */}
              {shown === i && (
                <span className={`coltip ${i < 2 ? 'at-start' : i > days.length - 3 ? 'at-end' : ''}`} aria-hidden="true">
                  <b>{count}</b>
                  <span>{came ? `${came} · ${dateOf(d.day)}` : dateOf(d.day)}</span>
                </span>
              )}
            </li>
          )
        })}
      </ol>
      <p className="days" aria-hidden="true">
        {days.map((d) => (
          <span key={d.day}>{weekdayOf(d.day)}</span>
        ))}
      </p>
    </section>
  )
})

export function WeekSkeleton() {
  return (
    <div className="card week sk" aria-hidden="true">
      <span className="sk-line w40" />
      <span className="sk-line big" />
      <span className="sk-block-sm" />
    </div>
  )
}
