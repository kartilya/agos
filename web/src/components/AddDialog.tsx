// The Add torrents dialog. One request per submit, for any number of files,
// and a result for every one of them.
//
// useAddDialog() is the host, mounted once inside the shell: it listens for
// the `a` key, for files dragged or links pasted anywhere on the page, and
// opens <AddDialog> with whatever arrived. A drop onto the open dialog adds to
// its list.
import { useCallback, useEffect, useId, useMemo, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { Icon } from '../app/icons'
import { ApiError } from '../lib/api'
import { useClient } from '../lib/client'
import { bytes } from '../lib/format'
import { labelProblem } from '../lib/labels'
import { useTorrents } from '../lib/live'
import type { Torrent } from '../lib/types'
import { useBoxList } from '../lib/windowList'
import {
  buildForm,
  collectDrop,
  countOutcomes,
  fromPicker,
  mergeFiles,
  mergeSkipped,
  nameResults,
  parseLinks,
  reasonText,
  screenBatch,
  sendAdd,
  sizeProblem,
  type AddResult,
  type Batch,
  type NamedResult,
  type Skipped,
} from '../lib/upload'
import { LabelField } from './LabelPicker'
import { Modal, useClose } from './Modal'

const START_KEY = 'agos.add.start'
const CHIPS = 5

const readStart = (): boolean => {
  try {
    return localStorage.getItem(START_KEY) !== 'false'
  } catch {
    return true
  }
}
const saveStart = (on: boolean) => {
  try {
    localStorage.setItem(START_KEY, String(on))
  } catch {
    // private window or blocked storage: the choice lasts until the dialog closes
  }
}

const plural = (n: number, one: string, many: string) => `${n.toLocaleString()} ${n === 1 ? one : many}`
const EMPTY: Batch = { files: [], skipped: [], otherCount: 0, unreadable: 0 }

/** A field takes its own paste, drops and letters. */
function inField(t: EventTarget | null): boolean {
  const el = t as HTMLElement | null
  return !!el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))
}
const hasFiles = (dt: DataTransfer | null) => !!dt && Array.from(dt.types ?? []).includes('Files')
const anotherDialog = () => !!document.querySelector('dialog[open]')

// ---- the host ----

export function useAddDialog(): { open: () => void; openWith: (links: string) => void; element: ReactNode } {
  const torrents = useTorrents()
  const [shown, setShown] = useState(false)
  const [inbox, setInbox] = useState<Batch[]>([])
  const [reading, setReading] = useState(0)
  const [dragging, setDragging] = useState(false)
  const shownRef = useRef(false)
  useEffect(() => {
    shownRef.current = shown
  }, [shown])

  const open = useCallback(() => setShown(true), [])
  /** Open with links already in the field, as a paste would. */
  const openWith = useCallback((links: string) => {
    setShown(true)
    setInbox((q) => [...q, { ...EMPTY, links }])
  }, [])
  const take = useCallback((n: number) => setInbox((q) => q.slice(n)), [])
  const close = useCallback(() => {
    setShown(false)
    setInbox([])
    setReading(0)
  }, [])

  useEffect(() => {
    let depth = 0
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'a' || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || e.repeat || e.defaultPrevented) return
      if (inField(e.target) || anotherDialog()) return
      e.preventDefault()
      setShown(true)
    }
    const reset = () => {
      depth = 0
      setDragging(false)
    }
    const onEnter = (e: DragEvent) => {
      if (!hasFiles(e.dataTransfer) || anotherDialog()) return // no veil over another dialog
      depth++
      setDragging(true)
    }
    const onOver = (e: DragEvent) => {
      if (!hasFiles(e.dataTransfer)) return reset() // whatever was dragged is no longer files
      e.preventDefault() // lets the drop happen
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy'
    }
    const onLeave = (e: DragEvent) => {
      if (!hasFiles(e.dataTransfer)) return
      depth = Math.max(0, depth - 1)
      if (depth === 0) setDragging(false)
    }
    const onDrop = (e: DragEvent) => {
      if (!hasFiles(e.dataTransfer)) return
      e.preventDefault() // the browser would otherwise open the file
      reset()
      if (!shownRef.current && anotherDialog()) return
      setShown(true)
      setReading((n) => n + 1)
      // collectDrop takes the dropped entries before its first await.
      collectDrop(e.dataTransfer!)
        .then((b) => setInbox((q) => [...q, b]))
        .finally(() => setReading((n) => Math.max(0, n - 1)))
    }
    const onPaste = (e: ClipboardEvent) => {
      if (inField(e.target) || e.defaultPrevented) return
      if (!shownRef.current && anotherDialog()) return
      const text = e.clipboardData?.getData('text') ?? ''
      if (parseLinks(text).links.length === 0) return
      e.preventDefault()
      setShown(true)
      setInbox((q) => [...q, { ...EMPTY, links: text }])
    }
    document.addEventListener('keydown', onKey)
    document.addEventListener('dragenter', onEnter)
    document.addEventListener('dragover', onOver)
    document.addEventListener('dragleave', onLeave)
    document.addEventListener('dragend', reset)
    document.addEventListener('drop', onDrop)
    document.addEventListener('paste', onPaste)
    return () => {
      document.removeEventListener('keydown', onKey)
      document.removeEventListener('dragenter', onEnter)
      document.removeEventListener('dragover', onOver)
      document.removeEventListener('dragleave', onLeave)
      document.removeEventListener('dragend', reset)
    document.removeEventListener('drop', onDrop)
      document.removeEventListener('paste', onPaste)
    }
  }, [])

  const element = (
    <>
      {dragging && !shown && (
        <div className="dropveil" aria-hidden="true">
          <div>
            <Icon name="down" />
            <b>Drop to add torrents</b>
            <span>Files, or folders of them</span>
          </div>
        </div>
      )}
      {shown && <AddDialog all={torrents} inbox={inbox} take={take} reading={reading} dragging={dragging} onClose={close} />}
    </>
  )
  return { open, openWith, element }
}

// ---- the dialog ----

interface Props {
  all: readonly Torrent[]
  /** What was dropped, picked or pasted and not yet taken into the list. */
  inbox: readonly Batch[]
  take: (n: number) => void
  /** Drops still being read (folders take a moment). */
  reading: number
  dragging: boolean
  onClose: () => void
}

export function AddDialog(p: Props) {
  const [sending, setSending] = useState(false)
  const [confirming, setConfirming] = useState(false)
  // The dialog asks before closing while it sends.
  return (
    <Modal
      title="Add torrents"
      className="add"
      onClose={p.onClose}
      holdOpen={sending}
      noEscape={sending && confirming}
      onHeld={() => {
        setConfirming(true)
        setTimeout(() => document.querySelector<HTMLElement>('dialog.add .foot.ask .btn')?.focus(), 0)
      }}
      onCancel={(e) => {
        if (sending) {
          e.preventDefault()
          setConfirming(true)
        }
      }}
    >
      <Body {...p} sending={sending} setSending={setSending} confirming={confirming} setConfirming={setConfirming} />
    </Modal>
  )
}

interface List {
  files: File[]
  skipped: Skipped[]
  other: number
  unreadable: number
  repeats: number
}
const NONE: List = { files: [], skipped: [], other: 0, unreadable: 0, repeats: 0 }
function absorb(list: List, raw: Batch): List {
  const b = screenBatch(raw)
  const m = mergeFiles(list.files, b.files)
  return {
    files: m.list,
    skipped: mergeSkipped(list.skipped, b.skipped),
    other: list.other + b.otherCount,
    unreadable: list.unreadable + b.unreadable,
    repeats: list.repeats + m.repeats,
  }
}

function Body(
  p: Props & {
    sending: boolean
    setSending: (b: boolean) => void
    confirming: boolean
    setConfirming: (b: boolean) => void
  },
) {
  const close = useClose()
  const { name: clientName } = useClient()
  const ids = { links: useId(), problem: useId() }
  const [list, setList] = useState<List>(NONE)
  const [linksText, setLinksText] = useState('')
  const [label, setLabel] = useState('')
  const [start, setStart] = useState(readStart)
  const [tried, setTried] = useState(false)
  const [results, setResults] = useState<AddResult[] | null>(null)
  const [sent, setSent] = useState<string[]>([])
  const [error, setError] = useState<ApiError | null>(null)
  const [progress, setProgress] = useState<{ loaded: number; total: number; sent: boolean } | null>(null)
  const [onlyProblems, setOnlyProblems] = useState(false)
  const [announce, setAnnounce] = useState('')
  const [note, setNote] = useState('')
  /** Add was pressed with no label: the footer asks before anything is sent. */
  const [askLabel, setAskLabel] = useState(false)
  const { sending, setSending, confirming, setConfirming } = p

  const abort = useRef<AbortController | null>(null)
  const busy = useRef(false)
  const taken = useRef(new WeakSet<Batch>())
  const resultsRef = useRef<AddResult[] | null>(null)
  useEffect(() => {
    resultsRef.current = results
  }, [results])
  const progressBox = useRef<HTMLDivElement>(null)
  const chooseFiles = useRef<HTMLButtonElement>(null)
  const keep = useRef<HTMLButtonElement>(null)
  const pickLabel = useRef<HTMLButtonElement>(null)
  /** The question was answered for this set: a retry after an error doesn't ask it again. */
  const noLabelMeant = useRef(false)
  const opts = useRef<HTMLDivElement>(null)
  const filePick = useRef<HTMLInputElement>(null)
  const folderPick = useRef<HTMLInputElement>(null)

  useEffect(() => () => abort.current?.abort(), [])

  // Take in whatever the host collected. A drop onto a finished dialog starts a new round.
  const absorbBatch = useCallback(
    (b: Batch) => {
      if (busy.current) {
        setNote('Still sending. Drop the rest again when it has finished.')
        return
      }
      setNote('')
      if (resultsRef.current) {
        setResults(null)
        setError(null)
        setOnlyProblems(false)
        setLinksText('')
        setList(absorb(NONE, b))
      } else setList((l) => absorb(l, b))
      if (b.links) setLinksText((t) => (t.trim() ? `${t.replace(/\s+$/, '')}\n${b.links}` : (b.links ?? '')))
    },
    [],
  )
  const { inbox, take } = p
  useEffect(() => {
    const fresh = inbox.filter((b) => !taken.current.has(b))
    if (fresh.length === 0) return
    for (const b of fresh) {
      taken.current.add(b)
      absorbBatch(b)
    }
    take(inbox.length)
  }, [inbox, take, absorbBatch])

  const parsed = useMemo(() => parseLinks(linksText), [linksText])
  const count = list.files.length + parsed.links.length
  const tooBig = useMemo(() => sizeProblem(list.files, parsed.links, bytes), [list.files, parsed.links])
  const labelBad = labelProblem(label.trim())

  useEffect(() => {
    if (sending) progressBox.current?.focus()
  }, [sending])
  useEffect(() => {
    if (confirming) keep.current?.focus()
  }, [confirming])
  const unlabelled = !label.trim()
  // With no label in use anywhere, labels aren't how this client files things: nothing to warn about.
  const labelMissed = unlabelled && p.all.some((t) => t.label.trim() !== '')
  // The question stands only while there is something to add and still no label.
  const asking = askLabel && labelMissed && count > 0 && !sending
  useEffect(() => {
    if (asking) pickLabel.current?.focus()
  }, [asking])

  async function submit(noLabelIsMeant = false) {
    if (busy.current || count === 0 || tooBig) return
    setTried(true)
    if (labelBad) return
    if (labelMissed && !noLabelIsMeant && !noLabelMeant.current) {
      setAskLabel(true)
      return
    }
    noLabelMeant.current = unlabelled
    setAskLabel(false)
    busy.current = true
    setSending(true)
    setConfirming(false)
    setError(null)
    setProgress({ loaded: 0, total: 1, sent: false })
    setSent([...list.files.map((f) => f.name), ...parsed.links])
    setAnnounce(`Sending ${plural(count, 'item', 'items')}.`)
    const ac = new AbortController()
    abort.current = ac
    try {
      const res = await sendAdd(buildForm({ files: list.files, links: parsed.links, label, start }), {
        signal: ac.signal,
        onProgress: (loaded, total) => setProgress({ loaded, total, sent: false }),
        onSent: () => setProgress((g) => (g ? { ...g, loaded: g.total, sent: true } : g)),
      })
      const n = countOutcomes(res)
      setResults(res)
      setOnlyProblems(false)
      setAnnounce(
        `Added ${n.added.toLocaleString()} of ${res.length.toLocaleString()}.` +
          (n.already_here ? ` ${plural(n.already_here, 'was', 'were')} already here.` : '') +
          (n.failed ? ` ${n.failed.toLocaleString()} couldn’t be added.` : ''),
      )
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') return
      const err = e instanceof ApiError ? e : new ApiError(0, "Couldn't reach Agos. Check the connection and try again.")
      setError(err) // the banner is a live alert: announcing it here too would read it twice
      setAnnounce('')
    } finally {
      busy.current = false
      abort.current = null
      setSending(false)
      setProgress(null)
    }
  }

  function addMore() {
    setList(NONE)
    setLinksText('')
    setResults(null)
    setError(null)
    setOnlyProblems(false)
    setTried(false)
    setAskLabel(false)
    noLabelMeant.current = false
    setNote('')
    setAnnounce('')
    queueMicrotask(() => chooseFiles.current?.focus())
  }

  function picked(input: HTMLInputElement, folder: boolean) {
    const b = fromPicker(input.files ?? [], folder)
    input.value = '' // so the same choice can be made again
    absorbBatch(b)
  }

  const setStartSaved = (on: boolean) => {
    setStart(on)
    saveStart(on)
  }
  const requestClose = () => (busy.current ? setConfirming(true) : close())

  const noun = parsed.links.length > 0 ? 'items' : 'files'
  const sendError = error && (
    <div className="banner" role="alert">
      <Icon name="warn" />
      <p>
        {error.message}{' '}
        {error.status === 400 || error.status === 413
          ? 'Nothing was added.'
          : 'Some of them may already have been added. Try again and Agos will show those as already here.'}
      </p>
    </div>
  )

  return (
    <div className="add-root">
      <button type="button" className="round add-x" aria-label="Close" onClick={requestClose}>
        <Icon name="x" />
      </button>
      <div className="sr-only" role="status" aria-live="polite">
        {announce}
      </div>
      {results ? (
        <Results
          results={results}
          sent={sent}
          noun={noun}
          skipped={list.skipped}
          other={list.other}
          unreadable={list.unreadable}
          label={label.trim()}
          start={start}
          onlyProblems={onlyProblems}
          setOnlyProblems={setOnlyProblems}
          onMore={addMore}
        />
      ) : (
        <form
          className="add-form"
          noValidate
          onSubmit={(e: FormEvent) => {
            e.preventDefault()
            void submit()
          }}
        >
          <div className={sending ? 'add-body busy' : 'add-body'}>
            <div className={`drop${p.dragging ? ' over' : ''}`}>
              <b>{p.dragging ? 'Drop them here' : 'Drop files, folders or links here'}</b>
              <span>
                As many as you like at once.{p.reading > 0 ? ' Reading what you dropped…' : ''}
              </span>
              <div className="pick">
                <button type="button" className="btn ghost sm" ref={chooseFiles} data-autofocus disabled={sending} onClick={() => filePick.current?.click()}>
                  <Icon name="plus" />
                  Choose files
                </button>
                <button type="button" className="btn ghost sm" disabled={sending} onClick={() => folderPick.current?.click()}>
                  <Icon name="folder" />
                  Choose a folder
                </button>
              </div>
              <input
                ref={filePick}
                type="file"
                hidden
                multiple
                accept=".torrent,application/x-bittorrent"
                aria-label="Torrent files"
                tabIndex={-1}
                onChange={(e) => picked(e.currentTarget, false)}
              />
              <input
                ref={folderPick}
                type="file"
                hidden
                multiple
                aria-label="A folder of torrent files"
                tabIndex={-1}
                {...({ webkitdirectory: '' } as object)}
                onChange={(e) => picked(e.currentTarget, true)}
              />
            </div>

            <div className="field">
              <label htmlFor={ids.links}>Links and magnets</label>
              <textarea
                id={ids.links}
                rows={2}
                value={linksText}
                disabled={sending}
                onChange={(e) => setLinksText(e.target.value)}
                placeholder="Paste magnet: or https:// links, one per line"
                autoComplete="off"
                spellCheck={false}
                aria-describedby={parsed.ignored > 0 ? `${ids.links}-ignored` : undefined}
              />
              {parsed.ignored > 0 && (
                <p id={`${ids.links}-ignored`} className="hint">
                  {plural(parsed.ignored, 'piece', 'pieces')} of that text {parsed.ignored === 1 ? "isn't" : "aren't"} a magnet or web link and will be ignored.
                </p>
              )}
            </div>

            {(list.other > 0 || list.unreadable > 0 || list.repeats > 0 || note) && (
              <p className="hint add-note">
                {[
                  list.other > 0 && `${plural(list.other, 'other file', 'other files')} in the folders ${list.other === 1 ? 'was' : 'were'} skipped.`,
                  list.unreadable > 0 && `Couldn't read ${plural(list.unreadable, 'item', 'items')}.`,
                  list.repeats > 0 && `${plural(list.repeats, 'file was', 'files were')} already on the list.`,
                  note,
                ]
                  .filter(Boolean)
                  .join(' ')}
              </p>
            )}

            {list.files.length + list.skipped.length > 0 && (
              <Staged disabled={sending} list={list} noun={noun} onRemove={(f) => setList((l) => ({ ...l, files: l.files.filter((x) => x !== f) }))} onClear={() => setList(NONE)} />
            )}

            <div className="opts" ref={opts}>
              <LabelField value={label} onChange={setLabel} all={p.all} limit={CHIPS} tried={tried} title="Label (optional)" disabled={sending} />
              <p className={labelMissed && count > 0 ? 'hint nolabel' : 'hint'}>
                {labelMissed && count > 0 && <Icon name="warn" />}
                {label.trim()
                  ? `They will be labelled “${label.trim()}”.`
                  : `With no label they go to ${clientName}’s usual download folder and wait on Home as “no label yet”.`}
              </p>
              <label className="check">
                <input type="checkbox" checked={start} disabled={sending} onChange={(e) => setStartSaved(e.target.checked)} />
                Start right away
              </label>
              {!start && <p className="hint">They will wait, stopped, until you start them.</p>}
            </div>
          </div>

          {sendError}
          {tooBig && (
            <p className="error" id={ids.problem} role="alert">
              {tooBig}
            </p>
          )}

          {sending && progress && (
            <div className="sendbar" ref={progressBox} tabIndex={-1}>
              <progress
                max={progress.total}
                value={progress.sent ? undefined : progress.loaded}
                aria-label="Sending"
              />
              <span>
                {progress.sent
                  ? 'Sent. Waiting for Agos to read them…'
                  : `Sending ${plural(count, 'item', 'items')} · ${bytes(progress.loaded)} of ${bytes(progress.total)}`}
              </span>
            </div>
          )}

          {confirming ? (
            <div className="foot ask" role="group" aria-label="Stop sending?">
              <p>Stop sending? Anything Agos has already received may still be added.</p>
              <button type="button" className="btn" ref={keep} onClick={() => setConfirming(false)}>
                Keep sending
              </button>
              <button type="button" className="btn ghost" onClick={close}>
                Stop and close
              </button>
            </div>
          ) : asking ? (
            <div className="foot ask warn" role="group" aria-label="Add with no label?">
              <p>
                <Icon name="warn" />
                <span>
                  <b>No label chosen.</b> {count === 1 ? 'It goes' : 'They go'} to {clientName}’s usual download folder, not a label’s.
                </span>
              </p>
              <button
                type="button"
                className="btn"
                ref={pickLabel}
                onClick={() => {
                  setAskLabel(false)
                  opts.current?.querySelector<HTMLInputElement>('.field input')?.focus()
                }}
              >
                Choose a label
              </button>
              <button type="button" className="btn ghost" onClick={() => void submit(true)}>
                Add without a label
              </button>
            </div>
          ) : (
            <div className="foot">
              <button
                type="submit"
                className="btn go"
                aria-disabled={sending || count === 0 || !!tooBig || !!labelBad}
                aria-describedby={tooBig ? ids.problem : undefined}
                onClick={(e) => {
                  if (sending || count === 0 || tooBig || labelBad) e.preventDefault()
                }}
              >
                {sending ? 'Sending…' : error ? 'Try again' : count > 0 ? `Add ${plural(count, 'torrent', 'torrents')}` : 'Add torrents'}
              </button>
            </div>
          )}
        </form>
      )}
    </div>
  )
}

/**
 * A scrolling list of rows of which only those in view (and a few around
 * them) are in the page, so any number of rows costs the same.
 */
function Rows<T>({
  items,
  label,
  className,
  keyOf,
  rowClass,
  estimate,
  children,
}: {
  items: readonly T[]
  label: string
  className?: string
  keyOf: (item: T, i: number) => string
  rowClass: (item: T) => string
  estimate: number
  children: (item: T, i: number) => ReactNode
}) {
  const box = useRef<HTMLDivElement>(null)
  const v = useBoxList({ count: items.length, rowHeight: estimate, box, keyOf: (i) => keyOf(items[i], i) })
  return (
    <div className={className ? `res ${className}` : 'res'} role="region" aria-label={label} tabIndex={0} ref={box}>
      <ul style={{ height: v.getTotalSize() }}>
        {v.getVirtualItems().map((vi) => (
          <li
            key={vi.key}
            ref={v.measureElement}
            data-index={vi.index}
            className={rowClass(items[vi.index])}
            style={{ transform: `translateY(${vi.start}px)` }}
            aria-posinset={vi.index + 1}
            aria-setsize={items.length}
          >
            {children(items[vi.index], vi.index)}
          </li>
        ))}
      </ul>
    </div>
  )
}

type StagedRow = { file: File } | { skip: Skipped }

/** The files chosen so far, before sending. */
function Staged({
  disabled,
  list,
  noun,
  onRemove,
  onClear,
}: {
  disabled: boolean
  list: List
  noun: string
  onRemove: (f: File) => void
  onClear: () => void
}) {
  const total = list.files.length
  const items = useMemo<StagedRow[]>(() => [...list.files.map((file) => ({ file })), ...list.skipped.map((skip) => ({ skip }))], [list.files, list.skipped])
  return (
    <section aria-label="On the list">
      <div className="hd">
        <h2>{plural(total, 'file', 'files')}</h2>
        {list.skipped.length > 0 && <span className="hint">{list.skipped.length.toLocaleString()} skipped</span>}
        <span className="r">
          <button type="button" className="btn txt sm" disabled={disabled} onClick={onClear}>
            Clear the list
          </button>
        </span>
      </div>
      <Rows
        items={items}
        label={`The ${noun} to add`}
        className="staged"
        estimate={37}
        keyOf={(r, i) => ('file' in r ? `${r.file.name}|${r.file.size}|${r.file.lastModified}` : `s${i}`)}
        rowClass={(r) => ('file' in r ? 'pv' : 'pv no')}
      >
        {(r) =>
          'file' in r ? (
            <>
              <i className="dot o" aria-hidden="true" />
              <p>{r.file.name}</p>
              <span className="size">{bytes(r.file.size)}</span>
              <button type="button" className="round rm" disabled={disabled} aria-label={`Take ${r.file.name} off the list`} onClick={() => onRemove(r.file)}>
                <Icon name="x" />
              </button>
            </>
          ) : (
            <>
              <i className="dot b" aria-hidden="true" />
              <p>{r.skip.name}</p>
              <span className="st b">Skipped: {r.skip.reason}</span>
            </>
          )
        }
      </Rows>
    </section>
  )
}

const TONE = { added: 'g', already_here: 'w', failed: 'b' } as const

function Results(p: {
  results: AddResult[]
  sent: string[]
  noun: string
  skipped: Skipped[]
  other: number
  unreadable: number
  label: string
  start: boolean
  onlyProblems: boolean
  setOnlyProblems: (v: boolean) => void
  onMore: () => void
}) {
  const close = useClose()
  const summary = useRef<HTMLHeadingElement>(null)
  // Focus follows the screen: the results are announced from their heading.
  useEffect(() => summary.current?.focus(), [])
  const n = useMemo(() => countOutcomes(p.results), [p.results])
  const problems = n.already_here + n.failed
  const named = useMemo(() => nameResults(p.sent, p.results), [p.sent, p.results])
  const shown = useMemo(() => (p.onlyProblems ? named.rows.filter((r) => r.result.outcome !== 'added') : named.rows), [named.rows, p.onlyProblems])
  const bits = [
    n.added > 0 && `${n.added.toLocaleString()} added`,
    n.already_here > 0 && `${n.already_here.toLocaleString()} already here`,
    n.failed > 0 && `${n.failed.toLocaleString()} couldn’t be added`,
  ].filter(Boolean)
  return (
    <div className="add-form">
      <div className="add-body results">
        <div className="hd">
          <h2 tabIndex={-1} ref={summary}>
            {plural(p.results.length, p.noun === 'files' ? 'file' : 'item', p.noun)}
          </h2>
          <span className="hint">{bits.join(' · ')}</span>
        </div>
        <p className="hint add-note">
          {p.label ? `Labelled “${p.label}”` : 'No label yet'} · {p.start ? 'started right away' : 'left stopped'}
        </p>
        {!named.matched && (
          <p className="hint add-note" role="note">
            You sent {plural(p.sent.length, 'item', 'items')} and Agos answered for {p.results.length.toLocaleString()}, so these are the names Agos gave, not matched to what you sent.
          </p>
        )}
        {p.skipped.length + p.other + p.unreadable > 0 && (
          <p className="hint add-note">
            {p.skipped.length > 0 && `Not sent: ${plural(p.skipped.length, 'file', 'files')} (not torrents, or too big). `}
            {p.other > 0 && `${plural(p.other, 'other file', 'other files')} in the folders ${p.other === 1 ? 'was' : 'were'} skipped. `}
            {p.unreadable > 0 && `Couldn't read ${plural(p.unreadable, 'item', 'items')}.`}
          </p>
        )}
        <Rows<NamedResult>
          items={shown}
          label={p.onlyProblems ? 'The ones that weren’t added' : 'Results'}
          className="fill"
          estimate={37}
          keyOf={(r, i) => `${i}|${r.main}`}
          rowClass={(r) => `pv ${r.result.outcome === 'added' ? 'yes' : 'no'}`}
        >
          {(r) => (
            <>
              <i className={`dot ${TONE[r.result.outcome] ?? 'b'}`} aria-hidden="true" />
              <div className="pn">
                <p>{r.main}</p>
                {r.detail && <small>{r.detail}</small>}
              </div>
              <span className={`st ${TONE[r.result.outcome] ?? 'b'}`}>{reasonText(r.result)}</span>
            </>
          )}
        </Rows>
      </div>
      <div className="foot">
        {problems > 0 && (
          <button type="button" className="btn ghost mr" onClick={() => p.setOnlyProblems(!p.onlyProblems)}>
            {p.onlyProblems ? `Show all ${p.results.length.toLocaleString()}` : `Show the ${problems.toLocaleString()} that weren’t added`}
          </button>
        )}
        <button type="button" className="btn ghost" onClick={p.onMore}>
          Add more
        </button>
        <button type="button" className="btn" onClick={close}>
          Done
        </button>
      </div>
    </div>
  )
}
