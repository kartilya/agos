// Settings: bring the owner's ruTorrent RSS filters over. Two steps: read the
// folder (changes nothing), then choose which filters to bring and go. Every
// filter that can be turned into plain choices is listed with the sentence the
// show would read as; one that can't is listed with the reason and its pattern,
// to set up by hand. Nothing here ever runs a pattern.
import { useId, useState, type FormEvent } from 'react'
import { Link } from 'wouter'
import { ApiError } from '../lib/api'
import { readImport, runImport, type ImportRead } from '../lib/shows'
import { loadShows } from '../lib/useShows'
import { Group, Row } from './SettingsParts'
import { useToast } from './Toasts'

const KEY = 'agos-rutorrent-path'
const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')
const n = (v: number) => v.toLocaleString('en-US')
const count = (v: number, one: string, many = `${one}s`) => `${n(v)} ${v === 1 ? one : many}`

function remembered(): string {
  try {
    return localStorage.getItem(KEY) ?? ''
  } catch {
    return ''
  }
}
function remember(path: string) {
  try {
    localStorage.setItem(KEY, path)
  } catch {
    // private window or blocked storage: the field just starts empty next time
  }
}

export function ImportSettings({ onImported }: { onImported?: () => void }) {
  const toast = useToast()
  const [path, setPath] = useState(remembered)
  const [data, setData] = useState<ImportRead | null>(null)
  const [ticked, setTicked] = useState<ReadonlySet<string>>(new Set())
  const [reading, setReading] = useState(false)
  const [importing, setImporting] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const ids = { path: useId(), hint: useId(), err: useId(), head: useId() }

  const choosable = data?.shows.filter((s) => !s.known) ?? []
  const picked = choosable.filter((s) => ticked.has(s.name))
  // The server corrects a follow only when the run names it in `only`, so these always go along.
  const fixes = data?.shows.filter((s) => s.known && s.willUpdate) ?? []
  const work = picked.length + fixes.length

  async function look(e: FormEvent) {
    e.preventDefault()
    const p = path.trim()
    if (p === '') {
      setProblem('Type the folder where ruTorrent keeps its settings.')
      return
    }
    setProblem(null)
    setDone(false)
    setData(null)
    setReading(true)
    try {
      const r = await readImport(p)
      remember(p)
      setTicked(new Set(r.shows.filter((s) => !s.known).map((s) => s.name)))
      setData(r)
    } catch (err) {
      setProblem(why(err))
    } finally {
      setReading(false)
    }
  }

  async function bring() {
    if (!data || importing) return
    setImporting(true)
    try {
      const r = await runImport(
        path.trim(),
        [...picked, ...fixes].map((s) => s.name),
      )
      const added = r.shows > 0 || !r.updated
      const text = [
        added && `${count(r.shows, 'follow')} added, paused. ${count(r.feeds, 'feed')} and ${count(r.history, 'past download')} came with ${r.shows === 1 ? 'it' : 'them'}.`,
        r.updated ? `${count(r.updated, 'follow')} corrected.` : '',
      ]
        .filter(Boolean)
        .join(' ')
      toast({ text })
      setData(null)
      setDone(true)
      onImported?.()
      void loadShows()
    } catch (err) {
      toast({
        text: `Couldn't bring your filters over. ${why(err)}`,
        tone: 'bad',
      })
    } finally {
      setImporting(false)
    }
  }

  const toggle = (name: string, on: boolean) =>
    setTicked((t) => {
      const next = new Set(t)
      if (on) next.add(name)
      else next.delete(name)
      return next
    })

  return (
    <Group title="Bring your filters over from ruTorrent">
      <Row icon="down" title="Step 1: read ruTorrent's settings" desc={<span id={ids.hint}>Reading changes nothing. Agos only needs to see the folder.</span>} stack>
        <form className="sfield imp-path" onSubmit={look} noValidate>
          <label htmlFor={ids.path} className="sr-only">
            ruTorrent settings folder
          </label>
          <div className="fline">
            <input
              id={ids.path}
              name="rutorrent-folder"
              value={path}
              placeholder="/srv/rutorrent/share/users/<name>/settings"
              autoComplete="off"
              autoCapitalize="none"
              spellCheck={false}
              onChange={(e) => {
                setPath(e.target.value)
                setProblem(null)
                setData(null)
              }}
              aria-invalid={problem ? true : undefined}
              aria-describedby={[ids.hint, problem ? ids.err : ''].filter(Boolean).join(' ')}
            />
            <button type="submit" className={data ? 'btn sm ghost' : 'btn sm'} disabled={reading}>
              {reading ? 'Reading…' : 'Read'}
            </button>
          </div>
          <p id={ids.err} className="error" role={problem ? 'alert' : undefined}>
            {problem ?? ''}
          </p>
        </form>
      </Row>

      {reading && (
        <div className="imp-sks" role="status" aria-label="Reading the folder">
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} className="imp-sk" data-testid="imp-sk" aria-hidden="true">
              <span className="sk-box" />
              <span className="sk-line w40" />
              <span className="sk-line w70" />
            </div>
          ))}
        </div>
      )}

      {data && (
        <div className="imp-result">
          <p className="imp-sum" role="status">
            {`${count(data.feeds.length, 'feed')} · ${count(data.shows.length + data.byHand.length, 'filter')} · ${count(data.history, 'past download')}`}
          </p>
          <div className="imp-bar">
            <b id={ids.head}>Filters to bring over</b>
            <span className="imp-bulk">
              <button type="button" className="btn sm ghost" onClick={() => setTicked(new Set(choosable.map((s) => s.name)))}>
                All
              </button>
              <button type="button" className="btn sm ghost" onClick={() => setTicked(new Set())}>
                None
              </button>
            </span>
          </div>
          <div className="imp-scroll" tabIndex={0} role="region" aria-labelledby={ids.head}>
            <ul className="imp-list">
              {data.shows.map((s, i) => {
                const nameId = `${ids.head}-n${i}`
                const lineId = `${ids.head}-s${i}`
                return (
                  <li key={s.name} className="imp-row" data-known={s.known ? '' : undefined}>
                    <label>
                      <input
                        type="checkbox"
                        name="filter"
                        value={s.name}
                        checked={!s.known && ticked.has(s.name)}
                        disabled={s.known}
                        onChange={(e) => toggle(s.name, e.target.checked)}
                        aria-labelledby={nameId}
                        aria-describedby={lineId}
                      />
                      <span className="imp-text">
                        <b id={nameId}>{s.name}</b>
                        <small id={lineId}>
                          {s.known ? <span className="imp-tag">{s.willUpdate ? 'Already followed, will be corrected' : 'Already followed'}</span> : s.text}
                          {s.known && ` ${s.text}`}
                        </small>
                        {s.note && <small>{s.note}</small>}
                      </span>
                    </label>
                  </li>
                )
              })}
              {data.byHand.length > 0 && (
                <li className="imp-hand-title" aria-hidden="true">
                  Set up by hand
                </li>
              )}
              {data.byHand.map((h) => (
                <li key={h.name} className="imp-row imp-hand">
                  <span className="imp-text">
                    <b>{h.name}</b>
                    <small>{h.why}</small>
                    <code>{h.pattern}</code>
                  </span>
                </li>
              ))}
            </ul>
          </div>
          {fixes.length > 0 && (
            <p className="imp-note" role="status">
              {`${count(fixes.length, 'follow')} you already imported will be corrected to match from the start of the name, as ruTorrent did.`}
            </p>
          )}
          <p className="imp-note">Imported follows start paused. Switch off ruTorrent&apos;s own RSS filters before you turn them on, or each would grab its own copy.</p>
          <p className="imp-note">Past downloads are brought over so nothing you already have is grabbed again.</p>
          {data.problem && (
            <p className="imp-problem" data-tone="warn" role="alert">
              {data.problem}
            </p>
          )}
          <div className="actions">
            <button type="button" className="btn" disabled={work === 0 || !!data.problem || importing} onClick={() => void bring()}>
              {importing ? 'Bringing them over…' : picked.length === 0 && fixes.length > 0 ? `Correct ${count(fixes.length, 'follow')}` : `Bring over ${count(picked.length, 'filter')}`}
            </button>
          </div>
        </div>
      )}

      {done && (
        <p className="imp-done" role="status">
          Imported follows are paused. <Link href="/following">See what you follow</Link> to turn them on.
        </p>
      )}
    </Group>
  )
}
