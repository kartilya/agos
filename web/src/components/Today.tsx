import { memo, useId, useState } from 'react'
import { Link } from 'wouter'
import { hhmm, OUTCOME_DOT, OUTCOME_WORD, outcomeOf, type DayEntry } from '../lib/home'
import { initial } from '../lib/status'
import { storySentence } from '../lib/story'
import { useLabelTone, useTorrent } from '../lib/live'
import { Dial } from './Dial'
import type { Fetched, TodayRows } from '../lib/useHome'

/** Entries the timeline shows before "Show all". */
const SHOWN = 8

const LEGEND: [string, string][] = [
  ['g', 'Done'],
  ['a', 'Added'],
  ['b', 'Needs you'],
]

function Row({ e }: { e: DayEntry }) {
  const tone = useLabelTone()
  const o = outcomeOf(e.kind)
  const label = e.name || 'A torrent'
  const live = useTorrent(e.hash ?? '')
  const text = e.kind === 'move_failed' ? "Couldn't be moved" : storySentence(e)
  return (
    <li className="tl">
      <time dateTime={new Date(e.at * 1000).toISOString()}>{hhmm(e.at)}</time>
      <span className="av" style={{ background: tone(live?.label ?? '') }} aria-hidden="true">
        {initial(label)}
      </span>
      <p>
        {e.hash ? (
          <Link href={`/torrents/${e.hash}`} className="rowlink">
            <b>{label}</b>
          </Link>
        ) : (
          <b>{label}</b>
        )}{' '}
        <span className="said">{text}</span>
      </p>
      <span className={`st ${OUTCOME_DOT[o]}`}>{OUTCOME_WORD[o]}</span>
    </li>
  )
}

/** Today on one clock, beside the same entries as a list. The list is the text version of the dial. */
export const Today = memo(function Today({ today, now, exact, onRetry }: { today: Fetched<TodayRows>; now: Date; exact: { added: number; finished: number } | null; onRetry: () => void }) {
  const [all, setAll] = useState(false)
  const listId = useId()
  const entries = today.state === 'ready' ? today.data.entries : []
  const capped = today.state === 'ready' && today.data.capped
  // When the rows were cut short, the server's exact counts give the real total (plus the failures among the rows read).
  const total = capped && exact ? exact.added + exact.finished + entries.filter((e) => e.kind !== 'added' && e.kind !== 'finished').length : entries.length
  const shown = all ? entries : entries.slice(0, SHOWN)
  return (
    <section className="card today-card" aria-labelledby="today-h">
      <div className="hd">
        <h2 id="today-h">Today</h2>
        <span className="hint">Everything Agos saw on one clock.</span>
      </div>
      {today.state === 'failed' ? (
        <div className="inline-fail" role="alert">
          <p>Couldn't load today's activity.</p>
          <button type="button" className="btn sm" onClick={onRetry}>
            Try again
          </button>
        </div>
      ) : today.state === 'loading' ? (
        <div className="today sk" aria-hidden="true">
          <span className="sk-dial" />
          <div>
            <span className="sk-line w70" />
            <span className="sk-line w70" />
            <span className="sk-line w70" />
          </div>
        </div>
      ) : (
        <div className="today">
          <Dial entries={entries} now={now} />
          <div className="today-list">
            <ul className="legend" aria-label="Colours on the clock">
              {LEGEND.map(([d, w]) => (
                <li key={d} className="chip">
                  <i className={`dot ${d}`} aria-hidden="true" />
                  {w}
                </li>
              ))}
            </ul>
            {capped && (
              <p className="hint capnote">
                Showing the latest {entries.length.toLocaleString()} of {total.toLocaleString()}. The clock and the list start partway through the day.
              </p>
            )}
            {entries.length === 0 ? (
              <p className="hint quiet">Nothing yet today. Torrents that are added or finish appear here.</p>
            ) : (
              <>
                <ol id={listId} className="tl-list" aria-label="Today, newest first">
                  {shown.map((e) => (
                    <Row key={e.id} e={e} />
                  ))}
                </ol>
                {entries.length > SHOWN && (
                  <button type="button" className="btn sm ghost" aria-expanded={all} aria-controls={listId} onClick={() => setAll((v) => !v)}>
                    {all ? 'Show fewer' : `Show all ${total.toLocaleString()}`}
                  </button>
                )}
              </>
            )}
          </div>
        </div>
      )}
    </section>
  )
})
