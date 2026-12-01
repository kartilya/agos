import { memo } from 'react'
import { probe } from '../lib/probe'
import { dialPoint, DIAL_SIZE, OUTCOME_DOT, outcomeOf, secondOfDay, hhmm, type DayEntry } from '../lib/home'

const C = DIAL_SIZE / 2
const FILL: Record<string, string> = { g: 'var(--ok)', a: 'var(--ac)', b: 'var(--bad)' }
/** Dots take one of four rings so entries close in time do not sit on top of each other. */
const RING = (i: number) => 50 + (i % 4) * 10
const NUMERALS: [string, number, number, 'middle' | 'end' | 'start'][] = [
  ['00', C, 9, 'middle'],
  ['06', DIAL_SIZE - 4, C + 3, 'end'],
  ['12', C, DIAL_SIZE - 2, 'middle'],
  ['18', 4, C + 3, 'start'],
]

/**
 * A 24-hour clock face for the day so far: midnight at the top, clockwise, one
 * dot per entry coloured by what came of it, and a hand at the time now. It is
 * hidden from screen readers: the timeline beside it lists the same entries
 * in words.
 */
export const Dial = memo(function Dial({ entries, now }: { entries: readonly DayEntry[]; now: Date }) {
  probe.home?.('dial')
  const nowSecs = now.getHours() * 3600 + now.getMinutes() * 60
  const hand = dialPoint(nowSecs, 88)
  const ticks = Array.from({ length: 24 }, (_, h) => {
    const a = dialPoint(h * 3600, h % 6 ? 96 : 91)
    const b = dialPoint(h * 3600, 100)
    return <line key={h} x1={a.x} y1={a.y} x2={b.x} y2={b.y} className="dial-tick" />
  })
  return (
    <svg className="dial" viewBox={`0 0 ${DIAL_SIZE} ${DIAL_SIZE}`} aria-hidden="true" focusable="false">
      <circle cx={C} cy={C} r={88} className="dial-face" />
      {ticks}
      {entries.map((e, i) => {
        const p = dialPoint(secondOfDay(e.at), RING(i))
        const dot = OUTCOME_DOT[outcomeOf(e.kind)]
        return <circle key={e.id} cx={p.x} cy={p.y} r={5} className="dial-dot" data-kind={e.kind} data-at={hhmm(e.at)} style={{ fill: FILL[dot] }} />
      })}
      <line x1={C} y1={C} x2={hand.x} y2={hand.y} className="dial-hand" />
      <circle cx={C} cy={C} r={27} className="dial-hub" />
      <text x={C} y={C - 2} textAnchor="middle" className="dial-now">
        {hhmm(Math.floor(now.getTime() / 1000))}
      </text>
      <text x={C} y={C + 11} textAnchor="middle" className="dial-label">
        Now
      </text>
      {NUMERALS.map(([t, x, y, anchor]) => (
        <text key={t} x={x} y={y} textAnchor={anchor} className="dial-label">
          {t}
        </text>
      ))}
    </svg>
  )
})
