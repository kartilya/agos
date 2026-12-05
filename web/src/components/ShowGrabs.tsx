import { useEffect, useRef, useState } from 'react'
import { Link } from 'wouter'
import { Icon } from '../app/icons'
import { ago } from '../lib/format'
import { showGrabs, type GrabPage, type GrabRow } from '../lib/shows'

const STATE_TEXT: Record<string, string> = { failed: 'Failed', retry: 'Trying again', dismissed: 'Dismissed' }

function when(g: GrabRow): string {
  return g.source === 'rutorrent' ? `${ago(g.at)} · ruTorrent` : ago(g.at)
}

function Row({ g }: { g: GrabRow }) {
  const name = g.hash ? (
    <Link href={`/torrents/${g.hash}`} className="inlink">
      {g.name}
    </Link>
  ) : (
    g.name
  )
  return (
    <li className="grow" data-state={g.state}>
      <p className="what">
        <b>{name}</b>
        {STATE_TEXT[g.state] && <span className="do">{STATE_TEXT[g.state]}</span>}
        <span className="at">{when(g)}</span>
      </p>
      {g.title && <small className="rel">{g.title}</small>}
      {g.state !== 'grabbed' && g.reason && <small className="why">{g.reason}</small>}
    </li>
  )
}

function Skeleton({ rows }: { rows: number }) {
  return (
    <div className="pvlist sk" role="status" aria-busy="true" aria-label="Loading what it grabbed">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="grow" aria-hidden="true">
          <span className="sk-line" style={{ width: `${62 - (i % 4) * 8}%` }} />
          <span className="sk-line w40" style={{ height: 8, marginTop: 8 }} />
        </div>
      ))}
    </div>
  )
}

/** What a follow has taken so far, newest first, a page at a time. */
export function ShowGrabs({ id }: { id: number }) {
  const [page, setPage] = useState(1)
  const [data, setData] = useState<GrabPage | null>(null)
  const [failed, setFailed] = useState(false)
  const [busy, setBusy] = useState(true)
  const [attempt, setAttempt] = useState(0)
  const head = useRef<HTMLHeadingElement>(null)
  const moved = useRef(false)

  useEffect(() => {
    const stop = new AbortController()
    showGrabs(id, page, stop.signal)
      .then((d) => {
        setData(d)
        setFailed(false)
        setBusy(false)
        // After a page turn the heading takes focus, so the new rows are read from the top.
        if (moved.current) head.current?.focus()
      })
      .catch(() => {
        if (stop.signal.aborted) return
        setFailed(true)
        setBusy(false)
      })
    return () => stop.abort()
  }, [id, page, attempt])

  const turn = (to: number) => {
    moved.current = true
    setBusy(true)
    setPage(to)
  }

  return (
    <section className="card grabs" aria-labelledby={`grabs-${id}`}>
      <div className="hd">
        <h2 id={`grabs-${id}`} ref={head} tabIndex={-1}>
          What it grabbed
        </h2>
        {data && data.total > 0 && <span className="r">{data.total.toLocaleString()} in all</span>}
      </div>
      {failed && !data ? (
        <div className="graberr">
          <p className="error" role="alert">
            Couldn't load what it grabbed.
          </p>
          <button type="button" className="btn sm ghost" onClick={() => (setBusy(true), setAttempt((n) => n + 1))}>
            Try again
          </button>
        </div>
      ) : !data ? (
        <Skeleton rows={5} />
      ) : data.total === 0 ? (
        <p className="hint">Nothing yet. What this follow takes is listed here, newest first.</p>
      ) : (
        <>
          <ul className="pvlist pvscroll" tabIndex={0} aria-label="What it grabbed" aria-busy={busy || undefined} data-stale={busy ? '' : undefined}>
            {data.grabs.map((g) => (
              <Row key={g.id} g={g} />
            ))}
          </ul>
          {data.pages > 1 && (
            <nav className="pager" aria-label="Pages of what it grabbed">
              <button type="button" className="btn sm ghost" disabled={data.page <= 1 || busy} onClick={() => turn(data.page - 1)}>
                <Icon name="back" />
                Newer
              </button>
              <span role="status">
                Page {data.page} of {data.pages}
              </span>
              <button type="button" className="btn sm ghost next" disabled={data.page >= data.pages || busy} onClick={() => turn(data.page + 1)}>
                Older
                <Icon name="back" />
              </button>
            </nav>
          )}
        </>
      )}
    </section>
  )
}
