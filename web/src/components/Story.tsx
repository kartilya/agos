import { useEffect, useState } from 'react'
import { api, ApiError } from '../lib/api'
import { useClient } from '../lib/client'
import { ago, clock } from '../lib/format'
import { STATUS_TEXT } from '../lib/status'
import { isFailure, STORY_KINDS, storySentence } from '../lib/story'
import { progress } from '../lib/filter'
import type { ActivityRow, Torrent } from '../lib/types'

interface Page {
  items: ActivityRow[] | null
  next: number
}

type Loaded = { state: 'waiting' } | { state: 'ok'; rows: ActivityRow[] } | { state: 'failed'; message: string }

/** One request: the server filters the log by torrent. 200 rows is the most it gives at once. */
async function readStory(hash: string): Promise<ActivityRow[]> {
  const q = new URLSearchParams({ hash, limit: '200', kinds: STORY_KINDS.join(',') })
  const res = await api<Page>(`/api/activity?${q}`)
  return [...(res.items ?? [])].sort((a, b) => a.at - b.at || a.id - b.id)
}

const nowSentence = (t: Torrent) =>
  t.status === 'downloading' ? `${STATUS_TEXT[t.status]}, ${Math.floor(progress(t) * 100)}% here` : STATUS_TEXT[t.status]

/** Its story: what Agos recorded about this torrent, oldest first, ending with where it is now. */
export function Story({ t }: { t: Torrent }) {
  const { name } = useClient()
  const [loaded, setLoaded] = useState<Loaded>({ state: 'waiting' })
  const [tries, setTries] = useState(0)
  // Read again only when something that writes a row happens: finished, labelled, moved.
  // Starting, stopping and checking write none, so status is not part of the key.
  const key = `${t.hash}|${t.complete}|${t.label}|${t.dir}`
  useEffect(() => {
    let current = true
    readStory(t.hash).then(
      (rows) => current && setLoaded({ state: 'ok', rows }),
      (err: unknown) => current && setLoaded({ state: 'failed', message: err instanceof ApiError ? err.message : 'Something went wrong.' }),
    )
    return () => {
      current = false
    }
    // key stands for the fields of t that matter; t itself changes with every speed reading
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tries])

  const rows = loaded.state === 'ok' ? loaded.rows : []
  const hasAdded = rows.some((r) => r.kind === 'added')

  return (
    <section aria-labelledby="story-h" className="story" aria-busy={loaded.state === 'waiting' || undefined}>
      <h2 id="story-h">Its story</h2>
      {loaded.state === 'waiting' && (
        <div className="skeleton table storysk" role="status" aria-label="Loading its story">
          {[0, 1, 2].map((i) => (
            <div key={i} className="sk-row" aria-hidden="true">
              <span className="sk-line" style={{ width: `${70 - i * 15}%` }} />
            </div>
          ))}
        </div>
      )}
      {loaded.state === 'failed' && (
        <div className="tabfail" role="status">
          <p>{loaded.message}</p>
          <button type="button" className="btn sm" onClick={() => { setLoaded({ state: 'waiting' }); setTries((n) => n + 1) }}>
            Retry
          </button>
        </div>
      )}
      {loaded.state === 'ok' && (
        <ol className="steps">
          {!hasAdded && t.added > 0 && <Step at={t.added} text={`Added to ${name}`} />}
          {rows.map((r) => (
            <Step key={r.id} at={r.at} text={storySentence(r)} warn={isFailure(r)} />
          ))}
          <li className="step now">
            <span className="o" aria-hidden="true" />
            <div>
              <small>Now</small>
              <b>{nowSentence(t)}</b>
            </div>
          </li>
        </ol>
      )}
    </section>
  )
}

function Step({ at, text, warn }: { at: number; text: string; warn?: boolean }) {
  return (
    <li className="step" data-warn={warn ? '' : undefined}>
      <span className="o" aria-hidden="true" />
      <div>
        <small>
          <time dateTime={new Date(at * 1000).toISOString()} title={`${new Date(at * 1000).toLocaleDateString()} ${clock(at)}`}>
            {ago(at)}
          </time>
        </small>
        <b>{text}</b>
      </div>
    </li>
  )
}
