// The total speeds, always in the header. Behind the button: the last half
// hour as a graph, and the two speed limits as lists of common values.
import { useEffect, useId, useState } from 'react'
import { Link, useLocation } from 'wouter'
import { Icon } from '../app/icons'
import { api, ApiError, json } from '../lib/api'
import { rate } from '../lib/format'
import { useLiveValue } from '../lib/live'
import { ceiling, peak, shape, span, type Sample } from '../lib/rates'
import type { Limits } from './SpeedSettings'

/** The limits offered, in KiB a second. 0 is no limit. Any other value is set in Settings. */
const PRESETS = [0, 1024, 5120, 10240, 25600, 51200]
const limitWords = (kb: number) => (kb === 0 ? 'No limit' : kb % 1024 === 0 ? `${kb / 1024} MB/s` : rate(kb * 1024))
const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')
/** How often the graph asks again while it is open: the server's own poll. */
const EVERY = 5000
const W = 300
const H = 72

/** Without the Popover API the button goes to Settings, where the limits also are. */
const hasPopover = () => typeof HTMLElement !== 'undefined' && 'popover' in HTMLElement.prototype

export function Speeds() {
  const loaded = useLiveValue((l) => l.loaded)
  const down = useLiveValue((l) => l.totals.downRate)
  const up = useLiveValue((l) => l.totals.upRate)
  const [open, setOpen] = useState(false)
  const [, navigate] = useLocation()
  const id = useId()
  return (
    <>
      <button
        type="button"
        className="speeds"
        popoverTarget={id}
        onClick={() => {
          if (!hasPopover()) navigate('/settings')
        }}
      >
        <span>
          <Icon name="arrowDown" />
          <span className="sr-only">Download</span>
          {loaded ? rate(down) : '—'}
        </span>
        <span>
          <Icon name="arrowUp" />
          <span className="sr-only">Upload</span>
          {loaded ? rate(up) : '—'}
        </span>
      </button>
      {/* Filled before it shows (beforetoggle), so it never opens empty. */}
      <div id={id} popover="auto" className="speedpanel" role="dialog" aria-label="Speeds and limits" onBeforeToggle={(e) => setOpen(e.newState === 'open')}>
        {open && <Panel down={down} up={up} />}
      </div>
    </>
  )
}

function Panel({ down, up }: { down: number; up: number }) {
  const [samples, setSamples] = useState<Sample[] | null>(null)
  useEffect(() => {
    let current = true
    const ask = () => {
      if (document.visibilityState === 'hidden') return
      api<{ samples: Sample[] }>('/api/rates').then(
        (b) => current && Array.isArray(b?.samples) && setSamples(b.samples),
        // The graph keeps what it has; the numbers beside it are live anyway.
        () => current && setSamples((s) => s ?? []),
      )
    }
    ask()
    const timer = setInterval(ask, EVERY)
    return () => {
      current = false
      clearInterval(timer)
    }
  }, [])

  return (
    <>
      {samples ? <Graph samples={samples} /> : <span className="sk-block-sm" role="status" aria-label="Loading the speeds" />}
      <ul className="splegend">
        <li>
          <i className="key down" aria-hidden="true" />
          Download
          <b>{rate(down)}</b>
          <span>{samples ? `peak ${rate(peak(samples, 1))}` : ''}</span>
        </li>
        <li>
          <i className="key up" aria-hidden="true" />
          Upload
          <b>{rate(up)}</b>
          <span>{samples ? `peak ${rate(peak(samples, 2))}` : ''}</span>
        </li>
      </ul>
      <LimitPicker />
    </>
  )
}

function Graph({ samples }: { samples: Sample[] }) {
  // The server's clock, so a browser whose clock is off still draws "now" at the edge.
  const now = samples.length ? samples[samples.length - 1][0] : 0
  const highDown = peak(samples, 1)
  const highUp = peak(samples, 2)
  const top = ceiling(Math.max(highDown, highUp))
  const secs = span(samples, now)
  const mins = Math.round(secs / 60)
  const d = shape(samples, 1, now, secs, top, W, H)
  const u = shape(samples, 2, now, secs, top, W, H)
  return (
    <figure className="spgraph">
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        role="img"
        aria-label={`Speeds over the last ${mins} minutes. Download peaked at ${rate(highDown)}, upload at ${rate(highUp)}.`}
      >
        <path className="grid" d={`M0 ${H / 2}H${W}`} />
        <path className="area" d={d.area} />
        <path className="line down" d={d.line} />
        <path className="line up" d={u.line} />
      </svg>
      <figcaption aria-hidden="true">
        <span>{mins} min ago</span>
        <span>top {rate(top)}</span>
        <span>now</span>
      </figcaption>
    </figure>
  )
}

function LimitPicker() {
  const [limits, setLimits] = useState<Limits | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [tries, setTries] = useState(0)
  const [error, setError] = useState<string | null>(null)
  const ids = { down: useId(), up: useId() }
  useEffect(() => {
    let current = true
    api<Limits>('/api/limits').then(
      (l) => current && (typeof l?.down === 'number' && typeof l?.up === 'number' ? setLimits(l) : setFailed('Agos couldn’t read the speed limits.')),
      (e: unknown) => current && setFailed(why(e)),
    )
    return () => {
      current = false
    }
  }, [tries])

  if (!limits) {
    return failed ? (
      <div className="inline-fail" role="status">
        <p>{failed}</p>
        <button
          type="button"
          className="btn sm"
          onClick={() => {
            setFailed(null)
            setTries((n) => n + 1)
          }}
        >
          Try again
        </button>
      </div>
    ) : (
      <div className="sk" role="status" aria-label="Loading the speed limits">
        <span className="sk-line w70" />
        <span className="sk-line w40" />
      </div>
    )
  }

  // The list shows the new value at once; a refusal puts the old one back and says why.
  const set = async (next: { down: number; up: number }) => {
    const before = limits
    setError(null)
    setLimits({ ...limits, ...next })
    try {
      setLimits(await api<Limits>('/api/limits', json('PUT', next)))
    } catch (e) {
      setLimits(before)
      setError(why(e))
    }
  }
  const options = (now: number) => (PRESETS.includes(now) ? PRESETS : [...PRESETS, now]).map((kb) => (
    <option key={kb} value={kb}>
      {limitWords(kb)}
    </option>
  ))
  return (
    <div className="splimits">
      <label htmlFor={ids.down}>Download limit</label>
      <select id={ids.down} value={limits.down} onChange={(e) => set({ down: Number(e.target.value), up: limits.up })}>
        {options(limits.down)}
      </select>
      <label htmlFor={ids.up}>Upload limit</label>
      <select id={ids.up} value={limits.up} onChange={(e) => set({ down: limits.down, up: Number(e.target.value) })}>
        {options(limits.up)}
      </select>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      <p className="spnote">
        These cover every torrent together. <Link href="/settings">Set another value in Settings</Link>
      </p>
    </div>
  )
}
