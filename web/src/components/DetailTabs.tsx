import { memo, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { reasonOf, sendAction } from '../lib/actions'
import { api, ApiError, json } from '../lib/api'
import { useClient } from '../lib/client'
import { ago, bytes, rate } from '../lib/format'
import { move } from '../lib/transition'
import { useLazy, type Lazy } from '../lib/useLazy'
import { trackerSentence } from '../lib/tracker'
import type { FileRow, PeerRow, TorrentInfo, TrackerRow } from '../lib/types'
import { About } from './About'
import { SortIcon } from './ListParts'
import { Switch } from './SettingsParts'
import { useToast } from './Toasts'

const TABS = [
  { id: 'files', label: 'Files' },
  { id: 'peers', label: 'Peers' },
  { id: 'trackers', label: 'Trackers' },
  { id: 'about', label: 'About' },
] as const
type TabId = (typeof TABS)[number]['id']

/** Rows drawn before "Show all"; a torrent can hold thousands of files. */
const FIRST_ROWS = 300

function Skeleton({ what }: { what: string }) {
  return (
    <div className="skeleton table tabsk" aria-busy="true" role="status" aria-label={`Loading ${what}`}>
      {[0, 1, 2, 3].map((i) => (
        <div key={i} className="sk-row" aria-hidden="true">
          <span className="sk-line" style={{ width: `${68 - i * 11}%` }} />
          <span className="sk-line short" />
        </div>
      ))}
    </div>
  )
}

/** A tab's body: the shape of rows while rtorrent answers, the reason and Retry if it does not, else the table. */
function Body<T>({ what, lazy, retry, children }: { what: string; lazy: Lazy<T>; retry: () => void; children: (data: T) => ReactNode }) {
  if (lazy.state === 'waiting') return <Skeleton what={what} />
  if (lazy.state === 'failed') {
    return (
      <div className="tabfail" role="status">
        <p>{lazy.message}</p>
        <p className="hint">{lazy.status === 503 ? 'Agos will keep showing everything else it knows.' : 'Try again in a moment.'}</p>
        <button type="button" className="btn sm" onClick={retry}>
          Retry
        </button>
      </div>
    )
  }
  return <>{children(lazy.data)}</>
}

/** rtorrent's numbers for a file's priority, in the order they are offered. */
const PRIORITIES = [
  { value: 1, label: 'Normal' },
  { value: 2, label: 'High' },
  { value: 0, label: 'Skip' },
] as const
const pct = (done: number, size: number) => (size > 0 ? `${Math.floor((done / size) * 100)}%` : '—')

function FilesTable({ hash, rows, onRows }: { hash: string; rows: FileRow[]; onRows: (rows: FileRow[]) => void }) {
  const toast = useToast()
  const id = useId()
  const [all, setAll] = useState(false)
  const [busy, setBusy] = useState(false)
  const latest = useRef(rows)
  useEffect(() => {
    latest.current = rows
  }, [rows])
  const alive = useRef(true)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
    }
  }, [])
  if (!rows.length) return <p className="hint">No files are listed.</p>
  const shown = all ? rows : rows.slice(0, FIRST_ROWS)

  /** One file, or every file when `index` is null. Shown at once; put back if rtorrent says no. */
  async function set(index: number | null, priority: number) {
    const before = rows
    onRows(rows.map((f, n) => (index === null || n === index ? { ...f, priority } : f)))
    setBusy(true)
    try {
      const list = await api<FileRow[] | null>(`/api/torrents/${encodeURIComponent(hash)}/files/priority`, json('PUT', index === null ? { all: true, priority } : { indexes: [index], priority }))
      if (alive.current) onRows(list ?? [])
    } catch (err) {
      if (!alive.current) return
      onRows(before)
      toast({ tone: 'bad', text: `Couldn’t change ${index === null ? 'the files’ priority' : 'that file’s priority'}. ${reasonOf(err)}` })
    } finally {
      if (alive.current) setBusy(false)
    }
  }

  return (
    <>
      {rows.length > 1 && (
        <div className="dtools">
          <label className="dall">
            <span>Every file</span>
            <select
              value=""
              disabled={busy}
              onChange={(e) => {
                if (e.target.value !== '') void set(null, Number(e.target.value))
              }}
            >
              <option value="">Set priority…</option>
              {PRIORITIES.map((p) => (
                <option key={p.value} value={p.value}>
                  {p.label}
                </option>
              ))}
            </select>
          </label>
        </div>
      )}
      <table className="dtable" aria-label="Files">
        <thead>
          <tr>
            <th scope="col">File</th>
            <th scope="col">Size</th>
            <th scope="col">Done</th>
            <th scope="col" id={`${id}-p`}>
              Priority
            </th>
          </tr>
        </thead>
        <tbody>
          {shown.map((f, i) => (
            <tr key={i} data-skipped={f.priority === 0 ? '' : undefined}>
              <th scope="row" id={`${id}-f${i}`}>
                {f.path}
              </th>
              <td data-label="Size">{bytes(f.size)}</td>
              <td data-label="Done">{pct(f.done, f.size)}</td>
              <td data-label="Priority" className="dprio">
                <select value={f.priority} disabled={busy} aria-labelledby={`${id}-p ${id}-f${i}`} onChange={(e) => void set(i, Number(e.target.value))}>
                  {PRIORITIES.map((p) => (
                    <option key={p.value} value={p.value}>
                      {p.label}
                    </option>
                  ))}
                </select>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {!all && rows.length > FIRST_ROWS && (
        <button type="button" className="btn sm ghost showall" onClick={() => setAll(true)}>
          Show all {rows.length.toLocaleString()} files
        </button>
      )}
    </>
  )
}

type PeerKey = 'address' | 'client' | 'link' | 'downRate' | 'upRate' | 'progress'
const PEER_COLS: { key: PeerKey; head: string }[] = [
  { key: 'address', head: 'Address' },
  { key: 'client', head: 'Client' },
  { key: 'link', head: 'Connection' },
  { key: 'downRate', head: 'Receiving' },
  { key: 'upRate', head: 'Sending' },
  { key: 'progress', head: 'Has' },
]
/** "Incoming, encrypted": who connected to whom, and whether the link is encrypted. */
const peerLink = (p: PeerRow) => `${p.incoming ? 'Incoming' : 'Outgoing'}, ${p.encrypted ? 'encrypted' : 'not encrypted'}`
const peerValue = (p: PeerRow, key: PeerKey): string | number => (key === 'link' ? peerLink(p) : p[key])

function PeersTable({ rows }: { rows: PeerRow[] }) {
  // Unsorted, the peers come in rtorrent's order. A column starts with words A to Z and numbers biggest first.
  const [sort, setSort] = useState<{ key: PeerKey; dir: 'asc' | 'desc' } | null>(null)
  const shown = useMemo(() => {
    if (!sort) return rows
    const sign = sort.dir === 'asc' ? 1 : -1
    return [...rows].sort((a, b) => {
      const x = peerValue(a, sort.key)
      const y = peerValue(b, sort.key)
      return sign * (typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y), 'en-US', { numeric: true })) || a.address.localeCompare(b.address)
    })
  }, [rows, sort])
  if (!rows.length) return <p className="hint">No one is connected.</p>
  const pick = (key: PeerKey) =>
    setSort((s) => (s?.key === key ? { key, dir: s.dir === 'asc' ? 'desc' : 'asc' } : { key, dir: key === 'address' || key === 'client' || key === 'link' ? 'asc' : 'desc' }))
  return (
    <table className="dtable" aria-label="Peers">
      <thead>
        <tr>
          {PEER_COLS.map((c) => {
            const on = sort?.key === c.key
            return (
              <th key={c.key} scope="col" aria-sort={on ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
                <button type="button" className="sortbtn" onClick={() => pick(c.key)}>
                  {c.head}
                  {on && <SortIcon dir={sort.dir} />}
                </button>
              </th>
            )
          })}
        </tr>
      </thead>
      <tbody>
        {shown.map((p, i) => (
          <tr key={i}>
            <th scope="row">{p.address}</th>
            <td data-label="Client">{p.client || '—'}</td>
            <td data-label="Connection">{peerLink(p)}</td>
            <td data-label="Receiving">{rate(p.downRate)}</td>
            <td data-label="Sending">{rate(p.upRate)}</td>
            <td data-label="Has">{p.progress}%</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

function TrackerMessage({ raw }: { raw: string }) {
  if (!raw) return <>—</>
  const m = trackerSentence(raw)
  return (
    <>
      {m.text}
      {m.detail && <small className="raw">{m.detail}</small>}
    </>
  )
}

/** internal/api/change.go: trackerURL. The server checks again; this only saves a round trip. */
function addressProblem(raw: string): string {
  const v = raw.trim()
  if (!v) return 'Enter the tracker’s address.'
  if (!/^(https?|udp):\/\/[^\s/]+/i.test(v) || /\s/.test(v)) return 'That isn’t a tracker address. It starts with http://, https:// or udp://.'
  return ''
}

/** How long after "ask again" the list is read once more, so the answer shows without a reload. */
const ANNOUNCE_REFRESH = 5000

function TrackersTable({ hash, rows, onRows }: { hash: string; rows: TrackerRow[]; onRows: (rows: TrackerRow[]) => void }) {
  const { can } = useClient()
  const toast = useToast()
  const id = useId()
  const base = `/api/torrents/${encodeURIComponent(hash)}/trackers`
  // The newest list, for a change that finishes after another one started.
  const latest = useRef(rows)
  useEffect(() => {
    latest.current = rows
  }, [rows])
  const alive = useRef(true)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => {
    alive.current = true
    return () => {
      alive.current = false
      clearTimeout(timer.current)
    }
  }, [])

  const [switching, setSwitching] = useState<ReadonlySet<number>>(new Set())
  const [asking, setAsking] = useState(false)
  const [adding, setAdding] = useState(false)
  const [address, setAddress] = useState('')
  const [problem, setProblem] = useState('')
  const [sending, setSending] = useState(false)
  const input = useRef<HTMLInputElement>(null)

  async function flip(i: number, on: boolean) {
    const row = rows[i]
    // Shown at once; put back if rtorrent says no.
    onRows(rows.map((r, n) => (n === i ? { ...r, enabled: on } : r)))
    setSwitching((s) => new Set(s).add(i))
    try {
      const list = await api<TrackerRow[] | null>(`${base}/${i}`, json('PUT', { url: row.url, enabled: on }))
      if (alive.current) onRows(list ?? [])
    } catch (err) {
      if (!alive.current) return
      onRows(latest.current.map((r, n) => (n === i && r.url === row.url ? { ...r, enabled: !on } : r)))
      toast({ tone: 'bad', text: `Couldn’t switch that tracker ${on ? 'on' : 'off'}. ${reasonOf(err)}` })
    } finally {
      if (alive.current)
        setSwitching((s) => {
          const n = new Set(s)
          n.delete(i)
          return n
        })
    }
  }

  async function ask() {
    setAsking(true)
    const out = await sendAction('announce', [hash])
    if (!alive.current) return
    setAsking(false)
    if (out.failed) {
      toast({ tone: 'bad', text: `Couldn’t ask the trackers. ${out.reason}` })
      return
    }
    toast({ text: 'Asked the trackers again. Their answers show here in a few seconds.' })
    clearTimeout(timer.current)
    timer.current = setTimeout(() => {
      api<TrackerRow[] | null>(base).then(
        (list) => alive.current && onRows(list ?? []),
        () => {},
      )
    }, ANNOUNCE_REFRESH)
  }

  async function add(e: FormEvent) {
    e.preventDefault()
    const bad = addressProblem(address)
    if (bad) {
      setProblem(bad)
      input.current?.focus()
      return
    }
    setSending(true)
    try {
      const list = await api<TrackerRow[] | null>(base, json('POST', { url: address.trim() }))
      if (!alive.current) return
      onRows(list ?? [])
      setAddress('')
      setProblem('')
      setAdding(false)
      toast({ text: 'Added the tracker.' })
    } catch (err) {
      if (!alive.current) return
      // What the server refused about the address goes beside the field; anything else is a toast.
      if (err instanceof ApiError && (err.status === 400 || err.status === 409)) {
        setProblem(err.message)
        input.current?.focus()
      } else toast({ tone: 'bad', text: `Couldn’t add the tracker. ${reasonOf(err)}` })
    } finally {
      if (alive.current) setSending(false)
    }
  }

  return (
    <>
      <div className="dtools">
        <button type="button" className="btn sm ghost" onClick={ask} disabled={asking || !rows.length} aria-busy={asking || undefined}>
          {asking ? 'Asking…' : 'Ask the trackers again'}
        </button>
        {!adding && (
          <button type="button" className="btn sm ghost" onClick={() => setAdding(true)}>
            Add a tracker
          </button>
        )}
      </div>
      {adding && (
        <form className="dadd" onSubmit={add} noValidate>
          <label htmlFor={`${id}-url`}>Tracker address</label>
          <p className="hint" id={`${id}-hint`}>
            The announce address, starting with http://, https:// or udp://. It is asked when the others fail.
          </p>
          <div className="daddline">
            <input
              ref={input}
              id={`${id}-url`}
              type="url"
              inputMode="url"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              autoFocus
              value={address}
              aria-invalid={problem ? true : undefined}
              aria-describedby={`${id}-hint${problem ? ` ${id}-err` : ''}`}
              onChange={(e) => {
                setAddress(e.target.value)
                if (problem) setProblem(addressProblem(e.target.value))
              }}
              onBlur={() => address.trim() && setProblem(addressProblem(address))}
            />
            <button type="submit" className="btn sm" disabled={sending}>
              {sending ? 'Adding…' : 'Add'}
            </button>
            <button
              type="button"
              className="btn sm ghost"
              onClick={() => {
                setAdding(false)
                setAddress('')
                setProblem('')
              }}
            >
              Cancel
            </button>
          </div>
          {problem && (
            <p className="error" id={`${id}-err`} role="alert">
              {problem}
            </p>
          )}
        </form>
      )}
      {!rows.length ? (
        <p className="hint">This torrent has no trackers.</p>
      ) : (
        <table className="dtable" aria-label="Trackers">
          <thead>
            <tr>
              <th scope="col">Tracker</th>
              {can.trackerToggle && <th scope="col">In use</th>}
              <th scope="col">Seeders</th>
              <th scope="col">Leechers</th>
              <th scope="col">Last asked</th>
              <th scope="col">Message</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={i} data-warn={r.message ? '' : undefined}>
                <th scope="row" id={`${id}-t${i}`}>
                  {r.url}
                </th>
                {can.trackerToggle && (
                  <td data-label="In use" className="dswitch">
                    <span className="dswitchin">
                      <Switch checked={r.enabled} onChange={(on) => void flip(i, on)} labelledBy={`${id}-use ${id}-t${i}`} disabled={switching.has(i)} />
                      <span className="dstate">{r.enabled ? 'On' : 'Off'}</span>
                    </span>
                  </td>
                )}
                <td data-label="Seeders">{r.seeders.toLocaleString()}</td>
                <td data-label="Leechers">{r.leechers.toLocaleString()}</td>
                <td data-label="Last asked">{ago(r.lastAnnounce)}</td>
                <td data-label="Message"><TrackerMessage raw={r.message} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      <span id={`${id}-use`} hidden>
        Use
      </span>
    </>
  )
}

/**
 * Files, Peers, Trackers and About. Each asks rtorrent the first time it is opened,
 * and only then. Arrow keys, Home and End move between the tabs; Enter or
 * Space opens the one with focus, because opening costs a request to rtorrent
 * and passing over a tab on the way should not pay it.
 */
export const DetailTabs = memo(function DetailTabs({ hash }: { hash: string }) {
  const { name: clientName } = useClient()
  const [tab, setTab] = useState<TabId>('files')
  const [opened, setOpened] = useState<ReadonlySet<TabId>>(new Set<TabId>(['files']))
  const buttons = useRef<(HTMLButtonElement | null)[]>([])
  // The tab that is the tab stop: the open one, until arrows move it.
  const [stop, setStop] = useState<TabId>('files')

  const base = `/api/torrents/${encodeURIComponent(hash)}`
  const [files, retryFiles, setFiles] = useLazy<FileRow[]>(`${base}/files`, opened.has('files'))
  const [peers, retryPeers] = useLazy<PeerRow[]>(`${base}/peers`, opened.has('peers'))
  const [trackers, retryTrackers, setTrackers] = useLazy<TrackerRow[]>(`${base}/trackers`, opened.has('trackers'))
  const [info, retryInfo] = useLazy<TorrentInfo>(`${base}/info`, opened.has('about'))

  function open(id: TabId) {
    if (id === tab) return
    const order = (x: TabId) => TABS.findIndex((t) => t.id === x)
    // The panel comes in from the side its tab is on.
    move(() => {
      setTab(id)
      setStop(id)
      setOpened((s) => (s.has(id) ? s : new Set(s).add(id)))
    }, [order(id) > order(tab) ? 'pane-fwd' : 'pane-back'])
  }
  function onKeyDown(e: KeyboardEvent<HTMLDivElement>) {
    const at = TABS.findIndex((t) => t.id === stop)
    let to = -1
    if (e.key === 'ArrowRight') to = (at + 1) % TABS.length
    else if (e.key === 'ArrowLeft') to = (at - 1 + TABS.length) % TABS.length
    else if (e.key === 'Home') to = 0
    else if (e.key === 'End') to = TABS.length - 1
    if (to < 0) return
    e.preventDefault()
    setStop(TABS[to].id)
    buttons.current[to]?.focus()
  }

  return (
    <section className="tabs-card card" aria-label={`Details from ${clientName}`}>
      <div className="tabs" role="tablist" aria-label="Files, peers, trackers and about" onKeyDown={onKeyDown}
        onBlur={(e) => {
          // Leaving the tabs: the next Tab lands on the open one again.
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setStop(tab)
        }}
      >
        {TABS.map((t, i) => (
          <button
            key={t.id}
            ref={(el) => {
              buttons.current[i] = el
            }}
            type="button"
            role="tab"
            id={`tab-${t.id}`}
            aria-controls={`panel-${t.id}`}
            aria-selected={tab === t.id}
            tabIndex={stop === t.id ? 0 : -1}
            onClick={() => open(t.id)}
            onFocus={() => setStop(t.id)}
          >
            {t.label}
          </button>
        ))}
      </div>
      <div role="tabpanel" id="panel-files" aria-labelledby="tab-files" hidden={tab !== 'files'} tabIndex={tab === 'files' ? 0 : undefined} className="panel">
        {opened.has('files') && (
          <Body what="files" lazy={files} retry={retryFiles}>
            {(rows) => <FilesTable hash={hash} rows={rows ?? []} onRows={setFiles} />}
          </Body>
        )}
      </div>
      <div role="tabpanel" id="panel-peers" aria-labelledby="tab-peers" hidden={tab !== 'peers'} tabIndex={tab === 'peers' ? 0 : undefined} className="panel">
        {opened.has('peers') && (
          <Body what="peers" lazy={peers} retry={retryPeers}>
            {(rows) => <PeersTable rows={rows ?? []} />}
          </Body>
        )}
      </div>
      <div role="tabpanel" id="panel-trackers" aria-labelledby="tab-trackers" hidden={tab !== 'trackers'} tabIndex={tab === 'trackers' ? 0 : undefined} className="panel">
        {opened.has('trackers') && (
          <Body what="trackers" lazy={trackers} retry={retryTrackers}>
            {(rows) => <TrackersTable hash={hash} rows={rows ?? []} onRows={setTrackers} />}
          </Body>
        )}
      </div>
      <div role="tabpanel" id="panel-about" aria-labelledby="tab-about" hidden={tab !== 'about'} tabIndex={tab === 'about' ? 0 : undefined} className="panel">
        {opened.has('about') && (
          <Body what="details" lazy={info} retry={retryInfo}>
            {(data) => <About hash={hash} info={data} />}
          </Body>
        )}
      </div>
    </section>
  )
})
