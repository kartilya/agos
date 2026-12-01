import { useEffect, useState } from 'react'
import { torrents } from '../lib/format'
import { useLiveValue } from '../lib/live'
import { clearRemoval, countRemoval, doneText, useRemoval } from '../lib/removal'

/** How long "Removed 77 torrents." stays once everything has finished. */
const LINGER_MS = 6000

/**
 * "Removing 77 torrents · 12 done" with a thin bar, then "Removed 77 torrents.", where the person
 * clicked. It follows the ids of the latest rule run or "Remove all". Nothing is drawn without one.
 */
export function RemovalRow() {
  const removal = useRemoval()
  const pending = useLiveValue((l) => l.pending)
  const settled = useLiveValue((l) => l.settled)
  const [now, setNow] = useState(() => Date.now())
  // The clock ticks only while something is waiting, so an id the stream never mentioned is counted after the grace.
  const p = removal ? countRemoval(removal, pending, settled, now) : null
  const over = !!p && p.finished >= p.total
  useEffect(() => {
    if (!removal) return
    // eslint-disable-next-line react-hooks/set-state-in-effect -- a new click starts a new count
    setNow(Date.now())
    if (over) {
      const t = setTimeout(clearRemoval, LINGER_MS)
      return () => clearTimeout(t)
    }
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [removal, over])
  if (!removal || !p) return <p className="sr-only" role="status" aria-live="polite" />
  const stop = removal.verb === 'stop'
  const text = over ? doneText(p, removal.verb) : `${stop ? 'Stopping' : 'Removing'} ${torrents(p.total)} · ${p.finished.toLocaleString()} done`
  return (
    <div className="removal" role="status" aria-live="polite">
      <p data-bad={over && p.failed > 0 ? '' : undefined}>{text}</p>
      {!over && (
        <span className="bar wide" role="progressbar" aria-label={text} aria-valuemin={0} aria-valuemax={p.total} aria-valuenow={p.finished}>
          <i style={{ width: `${Math.round((p.finished / p.total) * 100)}%` }} />
        </span>
      )}
    </div>
  )
}
