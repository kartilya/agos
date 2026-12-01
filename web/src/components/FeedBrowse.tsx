// What a feed lists right now, newest first, with a way to take any one item
// by hand: the episode no follow covers, or the one a follow passed over. An
// item's link carries the owner's passkey, so this screen never holds one; it
// asks for an item by its number.
import { useEffect, useId, useRef, useState } from 'react'
import { Link } from 'wouter'
import { ApiError } from '../lib/api'
import { ago } from '../lib/format'
import { feedItems, takeFeedItem, type Feed, type FeedItem, type FeedItemPage } from '../lib/shows'
import { useClose } from './Modal'

const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')
const count = (n: number) => n.toLocaleString('en-US')

/** One item's state after its button was pressed. */
type Took = { state: 'busy' } | { state: 'done'; hash: string; fresh: boolean } | { state: 'failed'; reason: string }

function Skeleton() {
  return (
    <div className="fb-list sk" role="status" aria-busy="true" aria-label="Loading what the feed lists">
      {Array.from({ length: 7 }, (_, i) => (
        <div key={i} className="fb-row" aria-hidden="true">
          <span className="sk-line" style={{ width: `${88 - ((i * 17) % 40)}%` }} />
        </div>
      ))}
    </div>
  )
}

function Summary({ page, q }: { page: FeedItemPage; q: string }) {
  const shown = page.items.length
  if (shown === 0) return null
  if (q) return <>{page.total > shown ? `The newest ${count(shown)} of ${count(page.total)} that match` : `${count(shown)} ${shown === 1 ? 'matches' : 'match'}`}</>
  return <>{page.total > shown ? `The newest ${count(shown)} of ${count(page.total)} listed` : `${count(shown)} listed, newest first`}</>
}

function ItemRow({ it, took, onTake }: { it: FeedItem; took: Took | undefined; onTake: () => void }) {
  const done = took?.state === 'done' ? took : null
  const again = it.taken && !done
  return (
    <li className="fb-row">
      <span className="fb-title">{it.title}</span>
      <span className="fb-at">{ago(it.at)}</span>
      <span className="fb-act">
        {done ? (
          <Link href={`/torrents/${done.hash}`} className="inlink">
            {done.fresh ? 'Added. Open it' : 'Already here. Open it'}
          </Link>
        ) : (
          <button
            type="button"
            className="btn sm ghost"
            aria-disabled={took?.state === 'busy' || undefined}
            aria-label={`${again ? 'Get again' : 'Get'}: ${it.title}`}
            onClick={() => took?.state !== 'busy' && onTake()}
          >
            {took?.state === 'busy' ? 'Getting…' : again ? 'Get again' : 'Get'}
          </button>
        )}
      </span>
      {again && took?.state !== 'failed' && <small className="fb-note">Taken before</small>}
      {took?.state === 'failed' && (
        <small className="fb-note" data-tone="warn">
          {took.reason}
        </small>
      )}
    </li>
  )
}

/** The body of the "Browse" dialog for one feed. */
export function FeedBrowse({ feed }: { feed: Feed }) {
  const close = useClose()
  const [text, setText] = useState('')
  const [q, setQ] = useState('')
  const [page, setPage] = useState<FeedItemPage | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [stale, setStale] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const [took, setTook] = useState<Record<number, Took>>({})
  const [said, setSaid] = useState('')
  const inputId = useId()
  const alive = useRef(true)
  useEffect(
    () => () => {
      alive.current = false
    },
    [],
  )

  // The search waits for a pause in typing, then asks the server.
  useEffect(() => {
    const next = text.trim()
    if (next === q) return
    const t = setTimeout(() => {
      setStale(true)
      setQ(next)
    }, 250)
    return () => clearTimeout(t)
  }, [text, q])

  useEffect(() => {
    const stop = new AbortController()
    feedItems(feed.id, q, stop.signal).then(
      (p) => {
        setPage(p)
        setFailed(null)
        setStale(false)
      },
      (e: unknown) => {
        if (stop.signal.aborted) return
        setFailed(why(e))
        setStale(false)
      },
    )
    return () => stop.abort()
  }, [feed.id, q, attempt])

  async function take(it: FeedItem) {
    setTook((m) => ({ ...m, [it.id]: { state: 'busy' } }))
    try {
      const r = await takeFeedItem(it.id)
      if (!alive.current) return
      const fresh = r.outcome === 'added'
      setTook((m) => ({ ...m, [it.id]: { state: 'done', hash: r.hash, fresh } }))
      setSaid(`${fresh ? 'Added' : 'Already here'}: ${it.title}`)
    } catch (e) {
      if (!alive.current) return
      setTook((m) => ({ ...m, [it.id]: { state: 'failed', reason: why(e) } }))
      setSaid(`Couldn't get ${it.title}. ${why(e)}`)
    }
  }

  return (
    <div className="fb-root">
      <search className="fb-find">
        <form onSubmit={(e) => e.preventDefault()}>
          <div className="field">
            <label htmlFor={inputId}>Find in this feed</label>
            <input
              id={inputId}
              type="search"
              data-autofocus
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder="A title, or part of one"
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="none"
              spellCheck={false}
              enterKeyHint="search"
            />
          </div>
        </form>
        <p className="fb-sum" aria-live="polite">
          {page && !failed && <Summary page={page} q={q} />}
        </p>
      </search>
      <div className="fb-body" data-stale={stale || undefined}>
        {failed ? (
          <div className="fb-empty" role="alert">
            <p>{`Couldn't read this feed's list. ${failed}`}</p>
            <button type="button" className="btn sm" onClick={() => setAttempt((n) => n + 1)}>
              Try again
            </button>
          </div>
        ) : !page ? (
          <Skeleton />
        ) : page.items.length === 0 ? (
          <div className="fb-empty">
            {q ? (
              <>
                <p>{`Nothing this feed lists matches "${q}".`}</p>
                <button type="button" className="btn sm ghost" onClick={() => setText('')}>
                  Show everything
                </button>
              </>
            ) : (
              <p>This feed hasn't listed anything yet. Close this and press Check now to read it.</p>
            )}
          </div>
        ) : (
          <ul className="fb-list">
            {page.items.map((it) => (
              <ItemRow key={it.id} it={it} took={took[it.id]} onTake={() => void take(it)} />
            ))}
          </ul>
        )}
      </div>
      <p className="sr-only" role="status">
        {said}
      </p>
      <div className="actions fb-foot">
        <button type="button" className="btn ghost" onClick={close}>
          Done
        </button>
      </div>
    </div>
  )
}
