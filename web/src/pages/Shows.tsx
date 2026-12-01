import { useMemo, useState } from 'react'
import { Link } from 'wouter'
import { Icon } from '../app/icons'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Switch } from '../components/SettingsParts'
import { useToast } from '../components/Toasts'
import { useClient } from '../lib/client'
import { ago } from '../lib/format'
import { copiesText, qualityText, setShowsEnabled, type Show } from '../lib/shows'
import { chooseSeg } from '../lib/transition'
import { patchShow, useShows } from '../lib/useShows'

type Filter = 'all' | 'on' | 'paused' | 'needs'
const FILTERS: readonly { id: Filter; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'on', label: 'On' },
  { id: 'paused', label: 'Paused' },
  { id: 'needs', label: 'Needs you' },
]
/** A search field appears once the list is longer than this. */
const SEARCH_ABOVE = 8

const matches = (s: Show, f: Filter): boolean => (f === 'all' ? true : f === 'on' ? s.enabled : f === 'paused' ? !s.enabled : s.problem !== '')

/** The one line under a follow's tags: the first of these that applies. */
function Status({ s }: { s: Show }) {
  if (s.problem) return <p className="status warn">{s.problem}</p>
  if (s.titles === 0)
    return (
      <p className="status muted">
        Nothing on your feeds matches this name yet.{' '}
        <Link href={`/following/${s.id}`} className="inlink">
          Edit
        </Link>
      </p>
    )
  if (s.waiting > 0) return <p className="status">{`Waiting for a better copy of ${s.waiting.toLocaleString()} ${s.waiting === 1 ? 'release' : 'releases'}`}</p>
  if (s.last) return <p className="status muted">{`Last: ${s.last.label || episodeOf(s.last.title)} · ${ago(s.last.at)}`}</p>
  return <p className="status muted">Nothing yet</p>
}

/** "S03E05" out of a release title, else the title as it is. */
function episodeOf(title: string): string {
  const m = /\bS\d{1,3}E\d{1,3}(?:-?E\d{1,3})?\b/i.exec(title) ?? /\b(?:19|20)\d{2}[.\- ]\d{2}[.\- ]\d{2}\b/.exec(title) ?? /\bS\d{1,3}\b/i.exec(title)
  return m ? m[0].toUpperCase() : title
}

function ShowCard({ s, onToggle }: { s: Show; onToggle: (s: Show, on: boolean) => void }) {
  const nameId = `show-name-${s.id}`
  return (
    <article className="card show" data-off={s.enabled ? undefined : ''}>
      <header>
        <h2 id={nameId}>
          <Link href={`/following/${s.id}`} className="card-link">
            {s.name}
          </Link>
        </h2>
        <Switch checked={s.enabled} onChange={(on) => onToggle(s, on)} labelledBy={nameId} />
      </header>
      <p className="sentence">{s.text}</p>
      <p className="tags">
        <span className="tag">{copiesText(s.spec.copies)}</span>
        <span className="tag">{qualityText(s.spec.quality)}</span>
        {s.source === 'rutorrent' && <span className="tag">From ruTorrent</span>}
      </p>
      <Status s={s} />
      {s.usual && <p className="status muted">{`Usually comes in ${s.usual}`}</p>}
    </article>
  )
}

/** The cards' shape while the list is on its way. */
function Skeleton() {
  return (
    <div className="shows-grid sk" role="status" aria-busy="true" aria-label="Loading what you follow">
      {Array.from({ length: 6 }, (_, i) => (
        <div key={i} className="card show" aria-hidden="true">
          <span className="sk-line" style={{ width: `${60 - i * 4}%`, height: 14 }} />
          <span className="sk-line w70" style={{ marginTop: 12 }} />
          <span className="sk-line w40" style={{ marginTop: 8 }} />
          <span className="sk-line" style={{ width: '30%', height: 21, borderRadius: 7, marginTop: 14 }} />
          <span className="sk-line w40" style={{ marginTop: 12 }} />
        </div>
      ))}
    </div>
  )
}

export function Shows() {
  const { can } = useClient()
  const { shows, failed, reload } = useShows(true)
  const toast = useToast()
  const [filter, setFilter] = useState<Filter>('all')
  const [query, setQuery] = useState('')
  const [asking, setAsking] = useState(false)

  const paused = useMemo(() => (shows ?? []).filter((s) => s.source === 'rutorrent' && !s.enabled), [shows])
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase()
    return (shows ?? []).filter((s) => matches(s, filter) && (!q || s.name.toLowerCase().includes(q)))
  }, [shows, filter, query])

  /** Flip at once; put it back, with a reason, if the server says no. */
  async function toggle(s: Show, on: boolean) {
    patchShow(s.id, { enabled: on })
    try {
      await setShowsEnabled([s.id], on)
    } catch {
      patchShow(s.id, { enabled: !on })
      toast({
        text: `Couldn't ${on ? 'turn on' : 'pause'} ${s.name}. It is back as it was.`,
        tone: 'bad',
      })
    }
  }

  async function turnAllOn(): Promise<string | null> {
    const ids = paused.map((s) => s.id)
    ids.forEach((id) => patchShow(id, { enabled: true }))
    try {
      await setShowsEnabled(ids, true)
      toast({
        text: `${ids.length.toLocaleString()} follows are on.`,
        tone: 'ok',
      })
      return null
    } catch {
      void reload()
      return "Couldn't turn them on. Try again."
    }
  }

  if (!shows && !failed) return <Skeleton />
  if (!shows)
    return (
      <div className="card empty">
        <h2>Couldn't load what you follow</h2>
        <p className="hint">Agos didn't get an answer. Nothing was changed.</p>
        <button type="button" className="btn" onClick={() => void reload()}>
          Try again
        </button>
      </div>
    )
  if (shows.length === 0)
    return (
      <div className="card empty">
        <h2>You aren't following anything yet</h2>
        <p className="hint">Name a show, a film, an app or anything else, and Agos grabs the best copy of each new release from your feeds.</p>
        <Link href="/following/new" className="btn">
          <Icon name="plus" />
          Follow something
        </Link>
        {can.rutorrentImport && (
          <Link href="/settings" className="btn txt">
            Bring them over from ruTorrent
          </Link>
        )}
      </div>
    )

  return (
    <div className="shows">
      {paused.length > 0 && (
        <div className="shows-banner" role="region" aria-label="Paused follows from ruTorrent">
          <p>
            <b>{`${paused.length.toLocaleString()} follows from ruTorrent are paused.`}</b>
          </p>
          <button type="button" className="btn sm" onClick={() => setAsking(true)}>
            Turn all on
          </button>
        </div>
      )}
      <div className="tools">
        <div className="seg" role="group" aria-label="Show">
          {FILTERS.map((f) => (
            <button key={f.id} type="button" aria-pressed={filter === f.id} onClick={(e) => chooseSeg(e.currentTarget, () => setFilter(f.id))}>
              {f.label}
            </button>
          ))}
        </div>
        {shows.length > SEARCH_ABOVE && (
          <div className="search">
            <Icon name="search" />
            <input
              type="search"
              aria-label="Search follows"
              placeholder="Search follows"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
        )}
        <div className="r">
          <Link href="/following/new" className="btn sm ghost">
            <Icon name="plus" />
            Follow something
          </Link>
        </div>
      </div>
      {shown.length === 0 ? (
        <div className="card empty">
          <h2>Nothing here</h2>
          <p className="hint">Nothing you follow matches this view.</p>
          <button
            type="button"
            className="btn sm ghost"
            onClick={() => {
              setFilter('all')
              setQuery('')
            }}
          >
            Show all
          </button>
        </div>
      ) : (
        <div className="shows-grid">
          {shown.map((s) => (
            <ShowCard key={s.id} s={s} onToggle={(x, on) => void toggle(x, on)} />
          ))}
        </div>
      )}
      {asking && (
        <ConfirmDialog
          title={`Turn on ${paused.length.toLocaleString()} follows?`}
          confirm={`Turn ${paused.length.toLocaleString()} on`}
          onConfirm={turnAllOn}
          onClose={() => setAsking(false)}
        >
          <p>Switch off ruTorrent's own RSS filters first. With both on, each would grab its own copy.</p>
        </ConfirmDialog>
      )}
    </div>
  )
}
