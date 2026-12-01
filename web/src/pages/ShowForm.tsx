import { Children, useEffect, useId, useMemo, useRef, useState, type FormEvent, type KeyboardEvent, type ReactNode } from 'react'
import { Link, useLocation } from 'wouter'
import { Icon } from '../app/icons'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { ShowGrabs } from '../components/ShowGrabs'
import { useToast } from '../components/Toasts'
import { ApiError } from '../lib/api'
import { useClient } from '../lib/client'
import { labelsIn } from '../lib/labels'
import { useTorrents } from '../lib/live'
import {
  createShow,
  deleteShow,
  listFeeds,
  looksLikeRelease,
  newSpec,
  previewShow,
  readName,
  showTitles,
  updateShow,
  WAITS,
  wordsOf,
  type Feed,
  type MatchMode,
  type Preview,
  type PreviewRow,
  type Show,
  type ShowSpec,
  type TitleHit,
} from '../lib/shows'
import { loadShows, useShows } from '../lib/useShows'

const PREVIEW_DELAY = 300
const TITLES_DELAY = 150
const SIZES = ['2160p', '1080p', '720p'] as const
const COPIES: readonly { value: ShowSpec['copies']; label: string }[] = [
  { value: 'best', label: 'Best copy only' },
  { value: 'first', label: 'First to arrive' },
  { value: 'every', label: 'Every copy' },
]
const STARTS: readonly { value: ShowSpec['from']; label: string }[] = [
  { value: 'next', label: 'New from now on' },
  { value: 'season', label: 'This season' },
  { value: 'everything', label: 'Everything listed' },
]
const LATER: readonly { value: ShowSpec['later']; label: string }[] = [
  { value: 'ignore', label: 'Ignore it' },
  { value: 'also', label: 'Get it too' },
]
const EXTRAS: readonly { key: keyof ShowSpec['extras']; label: string }[] = [
  { key: 'hdr', label: 'Dolby Vision / HDR' },
  { key: 'remux', label: 'Remux' },
  { key: 'surround', label: 'Surround audio' },
]
const MODES: readonly { value: MatchMode; label: string }[] = [
  { value: 'is', label: 'Name is' },
  { value: 'starts', label: 'Name starts with' },
  { value: 'contains', label: 'Name contains' },
]

/** A labelled set of choices as a group of buttons. `multi` ones toggle; the others are exclusive. */
function Choice({ legend, hint, children }: { legend: string; hint?: ReactNode; children: ReactNode }) {
  const hintId = useId()
  return (
    <fieldset className="fld" aria-describedby={hint ? hintId : undefined}>
      <legend>{legend}</legend>
      {hint && (
        <p id={hintId} className="hint">
          {hint}
        </p>
      )}
      <div className="opt" data-stack={Children.count(children) > 4 ? '' : undefined}>
        {children}
      </div>
    </fieldset>
  )
}
function Opt({ on, onClick, children }: { on: boolean; onClick: () => void; children: ReactNode }) {
  return (
    <button type="button" aria-pressed={on} onClick={onClick}>
      {children}
    </button>
  )
}

/** The last `[ … ]` block of a feed title: the release's own name. Else the whole title. */
export function releaseName(title: string): string {
  const blocks = title.match(/\[[^\]]*\]/g)
  const last = blocks?.[blocks.length - 1]
  return last ? last.slice(1, -1).trim() : title
}

/** "1 grabbed · 2 skipped · 3 waiting · 1 already have": every outcome that is present, none that is zero. */
/** The line over the preview rows. A preview that looked at no items (0 days) says so, and no separator trails an empty part. */
export function previewHead(p: Preview): string {
  const span = p.days === 0 ? 'Your feeds have nothing listed to try this on yet' : `Tried on what your feeds have listed in the last ${p.days === 1 ? 'day' : `${p.days.toLocaleString()} days`}`
  return [span, outcomes(p)].filter(Boolean).join(' · ')
}

export function outcomes(p: Preview): string {
  const waiting = p.rows.filter((r) => r.do === 'wait').length
  const had = p.rows.filter((r) => r.do === 'had').length
  return [
    p.grabbed > 0 && `${p.grabbed.toLocaleString()} grabbed`,
    p.skipped > 0 && `${p.skipped.toLocaleString()} skipped`,
    waiting > 0 && `${waiting.toLocaleString()} waiting`,
    had > 0 && `${had.toLocaleString()} already have`,
  ]
    .filter(Boolean)
    .join(' · ')
}

const DO_TEXT: Record<PreviewRow['do'], string> = {
  grab: 'Grabbed',
  skip: 'Skipped',
  wait: 'Waiting',
  had: 'Already have',
}

function PreviewRows({ rows }: { rows: PreviewRow[] }) {
  return (
    <ul className="pvlist">
      {rows.map((r, i) => (
        <li key={`${i}:${r.title}`} className="pvrow" data-do={r.do}>
          <span className="do">{DO_TEXT[r.do]}</span>
          <p className="what">
            <b>{[r.episode, r.quality].filter(Boolean).join(' · ') || 'A release'}</b>
            <span className="why">{r.reason}</span>
          </p>
          <small className="rel">{releaseName(r.title)}</small>
        </li>
      ))}
    </ul>
  )
}

function PreviewSkeleton() {
  return (
    <div className="pvlist sk" role="status" aria-busy="true" aria-label="Working out what this would have done">
      {Array.from({ length: 5 }, (_, i) => (
        <div key={i} className="pvrow" aria-hidden="true">
          <span className="sk-line" style={{ width: 62, height: 21, borderRadius: 7 }} />
          <span className="sk-line" style={{ width: `${70 - i * 7}%` }} />
          <span className="sk-line w40" style={{ gridColumn: 2, height: 8 }} />
        </div>
      ))}
    </div>
  )
}

/**
 * The Name field: a text box with the titles your feeds list under it. It is an
 * ARIA 1.2 combobox: focus stays in the box, the arrow keys move through the
 * list, Enter picks, Escape closes. Replies that arrive out of order are dropped.
 */
function TitleField({
  inputId,
  text,
  release,
  collapse,
  invalid,
  describedBy,
  onType,
  onPick,
  onHits,
}: {
  inputId: string
  text: string
  /** The text is a release's name being read, not a title being searched: no list over it. */
  release: boolean
  /** Counts up each time the field's text was replaced by the form, so an open list closes. */
  collapse: number
  invalid: boolean
  describedBy: string
  onType: (t: string) => void
  onPick: (h: TitleHit) => void
  onHits: (h: TitleHit[]) => void
}) {
  const ids = { list: useId(), status: useId() }
  const [hits, setHits] = useState<TitleHit[]>([])
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(-1)
  const seq = useRef(0)
  const q = text.trim()
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- the form replaced the text: what was open no longer matches
    setOpen(false)
  }, [collapse])
  useEffect(() => {
    const mine = ++seq.current
    if (release) {
      onHits([])
      return
    }
    const ctl = new AbortController()
    const t = setTimeout(() => {
      showTitles(q, ctl.signal)
        .then((h) => {
          if (mine !== seq.current) return
          setHits(h)
          onHits(h)
          setActive(-1)
        })
        .catch(() => {
          // A failed lookup leaves the list as it was; typing still works.
        })
    }, TITLES_DELAY)
    return () => {
      clearTimeout(t)
      ctl.abort()
    }
    // onHits is the parent's setter: stable.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q, release])
  const shown = open && hits.length > 0 && !release
  function key(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setOpen(true)
      setActive((a) => (hits.length ? (a + 1) % hits.length : -1))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setOpen(true)
      setActive((a) => (hits.length ? (a <= 0 ? hits.length - 1 : a - 1) : -1))
    } else if (e.key === 'Enter' && shown && active >= 0) {
      e.preventDefault()
      onPick(hits[active])
      setOpen(false)
    } else if (e.key === 'Escape' && open) {
      e.preventDefault()
      e.stopPropagation()
      setOpen(false)
    }
  }
  return (
    <div className="combo">
      <div className="inp">
        <Icon name="search" />
        <input
          id={inputId}
          name="show"
          type="text"
          role="combobox"
          aria-expanded={shown}
          aria-controls={ids.list}
          aria-autocomplete="list"
          aria-activedescendant={shown && active >= 0 ? `${ids.list}-${active}` : undefined}
          aria-invalid={invalid || undefined}
          aria-describedby={describedBy || undefined}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="none"
          spellCheck={false}
          enterKeyHint="done"
          placeholder="Severance"
          value={text}
          onChange={(e) => {
            onType(e.target.value)
            setOpen(true)
          }}
          onFocus={() => setOpen(true)}
          onBlur={() => setOpen(false)}
          onKeyDown={key}
        />
      </div>
      <ul id={ids.list} role="listbox" aria-label="Titles on your feeds" hidden={!shown} className="titles">
        {hits.map((h, i) => (
          <li
            key={h.key}
            id={`${ids.list}-${i}`}
            role="option"
            aria-selected={i === active}
            data-active={i === active ? '' : undefined}
            // mousedown, not click: the box would lose focus and close the list before a click landed.
            onMouseDown={(e) => {
              e.preventDefault()
              onPick(h)
              setOpen(false)
            }}
          >
            <span className="t">{h.title}</span>
            <small>{`${h.count.toLocaleString()} ${h.count === 1 ? 'release' : 'releases'}${h.usual ? ` · usually ${h.usual}` : ''}`}</small>
          </li>
        ))}
      </ul>
      <p id={ids.status} className="sr-only" role="status">
        {shown ? `${hits.length} ${hits.length === 1 ? 'title' : 'titles'} on your feeds` : ''}
      </p>
    </div>
  )
}

function Form({ show, feeds }: { show: Show | null; feeds: Feed[] }) {
  const { name: clientName } = useClient()
  const [, navigate] = useLocation()
  const toast = useToast()
  const torrents = useTorrents()
  const ids = {
    error: useId(),
    hint: useId(),
    mode: useId(),
    show: useId(),
    label: useId(),
    readError: useId(),
    readLine: useId(),
  }
  const first = feeds.find((f) => f.label)?.label ?? ''
  const [spec, setSpec] = useState<ShowSpec>(() => (show ? { ...show.spec, kind: show.spec.kind ?? 'episodes' } : newSpec(first)))
  const [name, setName] = useState(show?.name ?? '')
  const [text, setText] = useState(show?.name ?? '')
  const [hits, setHits] = useState<TitleHit[]>([])
  const [picked, setPicked] = useState<TitleHit | null>(null)
  const [modeOpen, setModeOpen] = useState(show ? show.spec.match.mode !== 'is' : false)
  const [touched, setTouched] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [asking, setAsking] = useState(false)
  // Pasting a torrent's name: the route reads it, and Undo goes back to what the form held before.
  type Held = { text: string; name: string; spec: ShowSpec; picked: TitleHit | null; modeOpen: boolean }
  const [read, setRead] = useState<{ line: string; before: Held } | null>(null)
  const [readError, setReadError] = useState('')
  const [collapse, setCollapse] = useState(0)
  const beforePaste = useRef<Held | null>(null)
  const releaseText = !show && looksLikeRelease(text)

  const set = (change: Partial<ShowSpec>) => setSpec((s) => ({ ...s, ...change }))
  const words = spec.match.words
  const problem = touched && words.length === 0 ? "Type a name, or pick one from your feeds." : ''

  function type(t: string) {
    setText(t)
    setPicked(null)
    setRead(null)
    setReadError('')
    if (!show && looksLikeRelease(t)) {
      // A release's name is not a title to match: the form stays as it was until the server has read it.
      beforePaste.current ??= { text, name, spec, picked, modeOpen }
      return
    }
    beforePaste.current = null
    setName(t.trim())
    // Typed words are matched from the start of a name; a mode someone chose on purpose stays.
    setSpec((s) => ({
      ...s,
      match: {
        mode: s.match.mode === 'is' ? 'starts' : s.match.mode,
        words: wordsOf(t),
      },
    }))
  }
  function pick(h: TitleHit) {
    setText(h.title)
    setName(h.title)
    setPicked(h)
    setSpec((s) => ({ ...s, match: { mode: 'is', words: h.key.split(' ') } }))
  }

  // What this usually comes in: from the picked title, else the title the words name, else what the server told the list.
  const usual = picked?.usual ?? hits.find((h) => h.key === words.join(' '))?.usual ?? show?.usual ?? ''
  const labels = useMemo(() => {
    const l = labelsIn(torrents)
      .map(([x]) => x)
      .filter(Boolean)
    return spec.label && !l.includes(spec.label) ? [spec.label, ...l] : l
  }, [torrents, spec.label])

  // A release's name goes to the server to be read, debounced like the preview; a reply that is no longer the latest is dropped.
  const readSeq = useRef(0)
  useEffect(() => {
    const mine = ++readSeq.current
    if (!releaseText) return
    const ctl = new AbortController()
    const t = setTimeout(() => {
      readName(text.trim(), ctl.signal)
        .then((r) => {
          if (mine !== readSeq.current) return
          const before = beforePaste.current ?? { text: '', name, spec, picked, modeOpen }
          const label = before.spec.label
          setSpec({ ...r.spec, kind: r.spec.kind ?? 'episodes', label })
          setName(r.name)
          setText(r.read.title)
          setPicked(null)
          setModeOpen(r.spec.match.mode !== 'is')
          setCollapse((c) => c + 1)
          setRead({ line: `Read from the name: ${[r.read.title, r.read.resolution, r.read.hdr].filter(Boolean).join(' · ')}.`, before })
          beforePaste.current = null
        })
        .catch((err) => {
          if (mine !== readSeq.current || ctl.signal.aborted) return
          setReadError(err instanceof ApiError ? err.message : "Couldn't read that name. Try again.")
        })
    }, PREVIEW_DELAY)
    return () => {
      clearTimeout(t)
      ctl.abort()
    }
    // Only the text decides when to read; the rest is what it replaces.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, releaseText])
  function undoRead() {
    if (!read) return
    const b = read.before
    setText(b.text)
    setName(b.name)
    setSpec(b.spec)
    setPicked(b.picked)
    setModeOpen(b.modeOpen)
    setCollapse((c) => c + 1)
    setRead(null)
  }

  // The preview: asked 300 ms after the last change, one at a time; an answer that is no longer the latest is dropped.
  const askKey = JSON.stringify([name || text, spec])
  const [answer, setAnswer] = useState<{
    key: string
    preview: Preview
  } | null>(null)
  const [failedKey, setFailedKey] = useState('')
  const seq = useRef(0)
  useEffect(() => {
    const mine = ++seq.current
    if (words.length === 0 || releaseText) return
    const ctl = new AbortController()
    const t = setTimeout(() => {
      previewShow({ name: name || text, spec, ...(show ? { id: show.id } : {}) }, ctl.signal)
        .then((p) => {
          if (mine === seq.current) setAnswer({ key: askKey, preview: p })
        })
        .catch(() => {
          if (mine === seq.current && !ctl.signal.aborted) setFailedKey(askKey)
        })
    }, PREVIEW_DELAY)
    return () => {
      clearTimeout(t)
      ctl.abort()
    }
    // askKey stands for name, text and spec together.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [askKey, words.length])
  const preview = answer?.preview ?? null
  const previewing = answer?.key !== askKey && failedKey !== askKey
  const previewError = failedKey === askKey

  async function submit(e: FormEvent) {
    e.preventDefault()
    setTouched(true)
    if (words.length === 0) {
      document.getElementById(ids.show)?.focus()
      return
    }
    setBusy(true)
    setError('')
    const n = name.trim() || text.trim()
    try {
      if (show) await updateShow(show.id, { name: n, enabled: show.enabled, spec })
      else await createShow({ name: n, enabled: true, spec })
      void loadShows()
      toast({ text: show ? 'Saved.' : `Following ${n}.`, tone: 'ok' })
      navigate('/following')
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Couldn't save it. Try again.")
      setBusy(false)
    }
  }

  async function remove(): Promise<string | null> {
    if (!show) return null
    try {
      await deleteShow(show.id)
    } catch (err) {
      return err instanceof ApiError ? err.message : "Couldn't delete it. Try again."
    }
    void loadShows()
    toast({ text: `Stopped following ${show.name}.`, tone: 'ok' })
    navigate('/following')
    return null
  }

  const toggleSize = (s: string) =>
    set({
      quality: spec.quality.includes(s) ? spec.quality.filter((x) => x !== s) : SIZES.filter((x) => x === s || spec.quality.includes(x)),
    })
  const toggleFeed = (id: number) =>
    set({
      feeds: spec.feeds.includes(id) ? spec.feeds.filter((x) => x !== id) : [...spec.feeds, id],
    })
  const label = show ? 'Save' : `Follow ${name.trim() || 'something'}`
  const sentence = preview?.text ?? show?.text

  return (
    <form className="show-form" onSubmit={(e) => void submit(e)} noValidate aria-label={show ? `Edit ${show.name}` : 'Follow something'}>
      <div className="grid follow">
        <div className="card formcard">
          <div className="fld">
            <label htmlFor={ids.show} className="flabel">
              Name
            </label>
            <p id={ids.hint} className="hint">
              Type a name, or paste a torrent's name and Agos fills this in.
            </p>
            <div className="showfield">
              <TitleField
                inputId={ids.show}
                text={text}
                release={releaseText}
                collapse={collapse}
                invalid={!!problem}
                describedBy={[ids.hint, problem ? ids.error : '', readError ? ids.readError : '', read ? ids.readLine : '', spec.match.mode !== 'is' && words.length ? `${ids.mode}-hint` : ''].filter(Boolean).join(' ')}
                onType={type}
                onPick={pick}
                onHits={setHits}
              />
              {modeOpen && (
                <label className="sortctl modesel">
                  <span className="sr-only">How the name matches</span>
                  <select
                    value={spec.match.mode}
                    onChange={(e) =>
                      set({
                        match: {
                          ...spec.match,
                          mode: e.target.value as MatchMode,
                        },
                      })
                    }
                  >
                    {MODES.map((m) => (
                      <option key={m.value} value={m.value}>
                        {m.label}
                      </option>
                    ))}
                  </select>
                </label>
              )}
            </div>
            {readError && (
              <p id={ids.readError} className="error" role="alert">
                {readError}
              </p>
            )}
            {read && (
              <p id={ids.readLine} className="hint readline" role="status">
                {read.line} Change anything below.{' '}
                <button type="button" className="linkbtn" onClick={undoRead}>
                  Undo
                </button>
              </p>
            )}
            {problem && (
              <p id={ids.error} className="error" role="alert">
                {problem}
              </p>
            )}
            {spec.match.mode !== 'is' && words.length > 0 && (
              <p id={`${ids.mode}-hint`} className="hint">
                Whole words only: "moonshiner" won't match Moonshiners.
                {!modeOpen && (
                  <>
                    {' '}
                    <button type="button" className="linkbtn" onClick={() => setModeOpen(true)}>
                      Change how the name matches
                    </button>
                  </>
                )}
              </p>
            )}
          </div>

          <Choice legend="Take" hint={spec.kind === 'any' ? 'Films, apps, packs, extras: every release whose name matches.' : 'Skips films, complete-series packs, extras and soundtracks.'}>
            <Opt on={(spec.kind ?? 'episodes') === 'episodes'} onClick={() => set({ kind: 'episodes' })}>
              Episodes and season packs
            </Opt>
            <Opt on={spec.kind === 'any'} onClick={() => set({ kind: 'any' })}>
              Anything with this name
            </Opt>
          </Choice>

          <Choice legend="Which copies" hint="When several copies of one release appear.">
            {COPIES.map((c) => (
              <Opt key={c.value} on={spec.copies === c.value} onClick={() => set({ copies: c.value })}>
                {c.label}
              </Opt>
            ))}
          </Choice>

          <Choice legend="Quality" hint="Pick every size you would accept. The best one available wins.">
            {SIZES.map((s) => (
              <Opt key={s} on={spec.quality.includes(s)} onClick={() => toggleSize(s)}>
                {s}
              </Opt>
            ))}
            <Opt on={spec.quality.length === 0} onClick={() => set({ quality: [] })}>
              Anything
            </Opt>
          </Choice>

          <Choice legend="Extras worth more" hint="Used to rank copies of the same size, never to skip a release.">
            {EXTRAS.map((x) => (
              <Opt
                key={x.key}
                on={spec.extras[x.key]}
                onClick={() =>
                  set({
                    extras: { ...spec.extras, [x.key]: !spec.extras[x.key] },
                  })
                }
              >
                {x.label}
              </Opt>
            ))}
          </Choice>

          {spec.copies === 'best' && (
            <Choice
              legend="Wait for a better copy"
              hint={
                usual
                  ? `This usually comes in ${usual}. That copy is taken as soon as it's listed.`
                  : 'If a better copy may follow, Agos waits this long before taking the best one listed.'
              }
            >
              {WAITS.map((w) => (
                <Opt key={w.value} on={spec.wait === w.value} onClick={() => set({ wait: w.value })}>
                  {w.label}
                </Opt>
              ))}
            </Choice>
          )}

          <Choice legend="Start from" hint={'"This season" only means something for shows.'}>
            {STARTS.map((s) => (
              <Opt key={s.value} on={(spec.from || 'next') === s.value} onClick={() => set({ from: s.value })}>
                {s.label}
              </Opt>
            ))}
          </Choice>

          <Choice legend="A better copy later" hint="If one is listed after this one was taken.">
            {LATER.map((l) => (
              <Opt key={l.value} on={(spec.later || 'ignore') === l.value} onClick={() => set({ later: l.value })}>
                {l.label}
              </Opt>
            ))}
          </Choice>

          {feeds.length > 1 && (
            <Choice legend="Which feeds" hint="Which of your feeds to watch.">
              <Opt on={spec.feeds.length === 0} onClick={() => set({ feeds: [] })}>
                All feeds
              </Opt>
              {feeds.map((f) => (
                <Opt key={f.id} on={spec.feeds.includes(f.id)} onClick={() => toggleFeed(f.id)}>
                  {f.name}
                </Opt>
              ))}
            </Choice>
          )}

          <div className="fld">
            <label htmlFor={ids.label} className="flabel">
              Where it goes
            </label>
            <p className="hint">The label torrents from this follow get in {clientName}.</p>
            <span className="sortctl">
              <select id={ids.label} name="label" value={spec.label} onChange={(e) => set({ label: e.target.value })}>
                <option value="">No label</option>
                {labels.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
            </span>
          </div>
          <div className="formbar">
            {error && (
              <p className="error" role="alert">
                {error}
              </p>
            )}
            <div className="actions">
              {show && (
                <button type="button" className="btn ghost danger-text delete" onClick={() => setAsking(true)}>
                  <Icon name="trash" />
                  Delete
                </button>
              )}
              <Link href="/following" className="btn ghost">
                Cancel
              </Link>
              <button type="submit" className="btn" disabled={busy} aria-busy={busy || undefined}>
                <Icon name="check" />
                {busy ? 'Saving…' : label}
              </button>
            </div>
          </div>
        </div>

        <div className="pvcol">
          <div className="card">
            <div className="sum" aria-live="polite">
              {sentence ?? (words.length ? <span className="sk-line w70" /> : 'Name something to see what following it does.')}
            </div>
            <div className="hd">
              <h2>What this would have done</h2>
            </div>
            {words.length === 0 ? (
              <p className="hint">Nothing to try yet. Type a name and your feeds' recent listings are tried against it.</p>
            ) : !preview && !previewError ? (
              <PreviewSkeleton />
            ) : previewError && !preview ? (
              <p className="error" role="alert">
                Couldn't try it on your feeds. Change something and it will try again.
              </p>
            ) : preview ? (
              <div className="pvscroll" tabIndex={0} role="group" aria-label="What this would have done" aria-busy={previewing || undefined} data-stale={previewing ? '' : undefined}>
                {previewError && (
                  <p className="error" role="alert">
                    Couldn't try the latest change on your feeds. This is the last answer.
                  </p>
                )}
                <p className="hint pvhead" role="status">
                  {previewHead(preview)}
                </p>
                {preview.rows.length === 0 ? (
                  <p className="pvempty">Nothing on your feeds matches yet. It will start with the next release listed.</p>
                ) : (
                  <PreviewRows rows={preview.rows} />
                )}
              </div>
            ) : null}
          </div>
          {show && <ShowGrabs id={show.id} />}
        </div>
      </div>

      {asking && show && (
        <ConfirmDialog title={`Delete ${show.name}?`} confirm="Delete" danger onConfirm={remove} onClose={() => setAsking(false)}>
          <p>{`Stops following ${show.name}. Torrents already added stay.`}</p>
        </ConfirmDialog>
      )}
    </form>
  )
}

function FormSkeleton() {
  return (
    <div className="grid follow" role="status" aria-busy="true" aria-label="Loading the form">
      <div className="card" aria-hidden="true">
        {Array.from({ length: 5 }, (_, i) => (
          <div key={i} className="fld">
            <span className="sk-line" style={{ width: '30%', height: 12 }} />
            <span
              className="sk-line"
              style={{
                width: `${80 - i * 6}%`,
                height: 32,
                borderRadius: 16,
                marginTop: 10,
              }}
            />
          </div>
        ))}
      </div>
      <div className="card" aria-hidden="true">
        <PreviewSkeleton />
      </div>
    </div>
  )
}

/** /following/new (id null) and /following/:id. */
export function ShowForm({ id }: { id: number | null }) {
  const { shows, failed, reload } = useShows(id !== null)
  const [feeds, setFeeds] = useState<Feed[] | null>(null)
  const [feedsFailed, setFeedsFailed] = useState(false)
  useEffect(() => {
    let alive = true
    listFeeds()
      .then((f) => alive && setFeeds(f))
      .catch(() => alive && (setFeeds([]), setFeedsFailed(true)))
    return () => {
      alive = false
    }
  }, [])
  const show = id === null ? null : (shows?.find((s) => s.id === id) ?? null)

  const back = (
    <Link href="/following" className="backlink">
      <Icon name="back" />
      Following
    </Link>
  )
  if (id !== null && !shows && failed)
    return (
      <div className="card empty">
        <h2>Couldn't load this follow</h2>
        <button type="button" className="btn" onClick={() => void reload()}>
          Try again
        </button>
      </div>
    )
  if (feeds === null || (id !== null && !shows)) return <FormSkeleton />
  if (id !== null && !show)
    return (
      <div className="card empty">
        <h2>That follow is gone</h2>
        <p className="hint">It was deleted, or the address is wrong.</p>
        {back}
      </div>
    )
  return (
    <div className="shows">
      {back}
      {feedsFailed && <p className="hint">Couldn't read your feeds, so the list of them is missing here.</p>}
      <Form key={id ?? 'new'} show={show} feeds={feeds} />
    </div>
  )
}
