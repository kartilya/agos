// The one switch in Agos that moves people's files, with the folders it moves
// them to. Turning it on is never done by the switch alone: it opens a dialog
// that says how many torrents will move, where, and that it can't be undone.
import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { ApiError } from '../lib/api'
import { useClient } from '../lib/client'
import { bytes } from '../lib/format'
import { folderProblem, labelsIn } from '../lib/labels'
import { useTorrents } from '../lib/live'
import { defaultFolder, getMover, putMover, staleCurrent, torrentsWord, willMove, type MoverBody, type MoverPut } from '../lib/settings'
import { useReportDirty } from './LeaveGuard'
import { Modal, useClose } from './Modal'
import { Group, Row, SaveField, Switch } from './SettingsParts'
import { useToast } from './Toasts'

type Loaded = { state: 'loading' } | { state: 'failed'; message: string } | { state: 'ready'; body: MoverBody }
const SEARCH_FROM = 9 // a longer list of labels gets a search box
/** How long a mover request may go unanswered before the screen says so and lets later ones through. */
export const HUNG_MS = 15000
class Hung extends Error {}
class Moved extends Error {} // the saved folders are no longer the ones the dialog showed
const why = (e: unknown) => (e instanceof ApiError ? e.message : e instanceof Hung ? "Agos hasn't answered." : 'Something went wrong.')
const sameFolders = (a: { base: string; overrides: Record<string, string> | null }, b: { base: string; overrides: Record<string, string> | null }) => {
  const x = a.overrides ?? {}
  const y = b.overrides ?? {}
  const kx = Object.keys(x)
  return a.base === b.base && kx.length === Object.keys(y).length && kx.every((k) => x[k] === y[k])
}
/** What the confirmation showed, and what the enable will send: nothing else. */
type Shown = { count: number; size: number; base: string; overrides: Record<string, string> }
const shownFrom = (b: MoverBody): Shown => ({ count: b.preview.count, size: b.preview.bytes, base: b.base, overrides: b.overrides ?? {} })

export function MoverSettings() {
  const { name: clientName } = useClient()
  const toast = useToast()
  const torrents = useTorrents()
  const [loaded, setLoaded] = useState<Loaded>({ state: 'loading' })
  const [baseDraft, setBaseDraft] = useState<string | null>(null)
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const [confirm, setConfirm] = useState<null | Shown>(null)
  const [saving, setSaving] = useState(0) // folder saves that have not answered yet
  const [off, setOff] = useState(false) // the switch was just turned off and the server has not answered yet
  const [find, setFind] = useState('')
  const ids = { title: useId(), desc: useId(), why: useId() }

  const [tries, setTries] = useState(0)
  useEffect(() => {
    let current = true
    getMover().then(
      (body) => {
        if (!current) return
        applied.current = ++issued.current
        latest.current = body
        setLoaded({ state: 'ready', body })
      },
      (e: unknown) => current && setLoaded({ state: 'failed', message: why(e) }),
    )
    return () => {
      current = false
    }
  }, [tries])
  const load = useCallback(() => {
    setLoaded({ state: 'loading' })
    setTries((n) => n + 1)
  }, [])

  const body = loaded.state === 'ready' ? loaded.body : null
  const saved = useMemo(() => body?.overrides ?? {}, [body])
  // The drafts live here, so they keep guarding the screen when their row is filtered out of sight.
  const draftsDirty = (baseDraft !== null && baseDraft !== body?.base) || Object.keys(drafts).some((l) => drafts[l] !== (saved[l] ?? ''))
  useReportDirty('mover-drafts', draftsDirty)
  const labels = useMemo(() => {
    const names = new Map<string, number>(labelsIn(torrents))
    for (const l of Object.keys(saved)) if (!names.has(l)) names.set(l, 0)
    return [...names].sort((a, b) => a[0].localeCompare(b[0]))
  }, [torrents, saved])

  // What the server last told us. Every request to the mover goes through one queue, so each is
  // built from, and checked against, the result of the ones ahead of it.
  const latest = useRef<MoverBody | null>(null)
  const chain = useRef<Promise<unknown>>(Promise.resolve())
  const issued = useRef(0)
  const applied = useRef(0)
  const accept = (n: number, b: MoverBody) => {
    if (n < applied.current) return // an older answer never overwrites a newer one
    applied.current = n
    latest.current = b
    setLoaded({ state: 'ready', body: b })
  }
  useEffect(() => {
    if (body && !latest.current) latest.current = body
  }, [body])
  /**
   * One request at a time. A request that never answers lets the next one through HUNG_MS after it
   * went out (not after it was queued). onSend runs as it goes out, so a caller's own wait starts then too.
   */
  const queue = useCallback((job: (cur: MoverBody) => Promise<MoverBody>, onSend?: () => void): Promise<MoverBody> => {
    let released = false
    let free = () => {}
    const next = new Promise<void>((r) => (free = r))
    const run = chain.current.then(async () => {
      const n = ++issued.current
      const t = setTimeout(() => {
        released = true
        free()
      }, HUNG_MS)
      try {
        onSend?.()
        const b = await job(latest.current as MoverBody)
        accept(n, b)
        // It answered after we stopped waiting: read the real state rather than trust the order.
        if (released) void queue(() => getMover()).catch(() => {})
        return b
      } catch (e) {
        // Refused because the settings changed since: what is saved now comes with the refusal. Show
        // it; the caller asks again. Nothing is sent again by itself.
        const cur = staleCurrent(e)
        if (cur) accept(n, cur)
        throw e
      } finally {
        clearTimeout(t)
        free()
      }
    })
    chain.current = next
    return run
  }, [])
  /** Every save carries the revision of the settings it was built from, read as it goes out. */
  const send = (make: (cur: MoverBody) => Omit<MoverPut, 'revision'>, onSend?: () => void) => queue((cur) => putMover({ ...make(cur), revision: cur.revision }), onSend)
  const read = (onSend?: () => void) => queue(() => getMover(), onSend)
  /** Stops waiting for an answer HUNG_MS after the request went out, with a message that says what is unknown. */
  const patient = <T,>(start: (onSend: () => void) => Promise<T>): Promise<T> =>
    new Promise((res, rej) => {
      let t: ReturnType<typeof setTimeout> | undefined
      start(() => (t = setTimeout(() => rej(new Hung()), HUNG_MS))).then(
        (v) => (clearTimeout(t), res(v)),
        (e) => (clearTimeout(t), rej(e)),
      )
    })

  /** Saves the folders. It never says whether the switch is on, so it can't change it. Resolves to the refusal in words, or null. */
  async function saveFolders(edit: (cur: MoverBody) => { base: string; overrides: Record<string, string> }): Promise<string | null> {
    if (!body) return 'Agos has not loaded these settings yet.'
    setSaving((n) => n + 1)
    try {
      await patient((go) => send(edit, go))
      return null
    } catch (e) {
      if (e instanceof Hung) void read().catch(() => {}) // find out what is true
      return e instanceof Hung ? `${why(e)} It may or may not have saved.` : why(e)
    } finally {
      setSaving((n) => n - 1)
    }
  }

  async function askToTurnOn() {
    try {
      // Through the queue, so it sees any save ahead of it: the person is shown the state the enable will use.
      const fresh = await patient((go) => read(go))
      setConfirm(shownFrom(fresh))
    } catch (e) {
      toast({ text: `Couldn't check what would move. ${why(e)}`, tone: 'bad' })
    }
  }

  async function turnOff() {
    if (!body) return
    setOff(true)
    try {
      await patient((go) => send((cur) => ({ enabled: false, base: cur.base, overrides: cur.overrides ?? {} }), go))
      // Agos can't turn it back on without a count the person has seen, so there is no Undo here.
      toast({ text: 'Moving is off. Moves that are already running will finish. Turning it back on will ask again.' })
    } catch (e) {
      toast({ text: `Couldn't turn it off. ${why(e)}${e instanceof Hung ? ' It may or may not be off.' : ''}`, tone: 'bad' })
    } finally {
      setOff(false)
    }
  }

  if (loaded.state !== 'ready' || !body) {
    return (
      <Group title="Files">
        {loaded.state === 'failed' ? (
          <div className="inline-fail" role="alert">
            <p>{loaded.message}</p>
            <button type="button" className="btn sm" onClick={load}>
              Try again
            </button>
          </div>
        ) : (
          <div className="sk" role="status" aria-label="Loading the file settings">
            <span className="sk-line w70" />
            <span className="sk-line w40" />
            <span className="sk-line w70" />
          </div>
        )}
      </Group>
    )
  }

  const on = body.enabled && !off
  const blocked = !body.enabled && (!body.ready || !body.base)
  const waitingOnSave = saving > 0 && !body.enabled // a folder save has not landed: what the dialog would show could change under it
  const base = baseDraft ?? body.base
  const shown = labels.length >= SEARCH_FROM && find.trim() ? labels.filter(([l]) => l.toLowerCase().includes(find.trim().toLowerCase())) : labels
  const own = Object.keys(saved).length
  const moveNote = on ? (
    <>
      Files already moved stay where they are. Moves that are queued but haven&apos;t started, and torrents that finish from now on, will use the new folder.
    </>
  ) : undefined

  return (
    <>
      <Group title="Files" note="Moves your files" tone="risky">
        <Row icon="folder" id={ids.title} title="Move finished downloads by label" desc={`When a torrent finishes, Agos moves its files into a folder named after its label. ${clientName} keeps seeding them from there.`}>
          <Switch checked={on} labelledBy={ids.title} describedBy={blocked || waitingOnSave ? ids.why : ids.desc} disabled={blocked || waitingOnSave} onChange={(next) => (next ? void askToTurnOn() : void turnOff())} />
        </Row>
        <p id={ids.desc} className="gstate" role="status">
          {on ? 'On. Each torrent that finishes moves to its label’s folder.' : 'Off. Nothing moves until you turn this on.'}
        </p>
        {(blocked || waitingOnSave) && (
          <p id={ids.why} className="hint gwhy">
            {waitingOnSave ? 'Saving your folder change. You can turn this on once it is saved.' : !body.ready ? `Agos is still finding out where ${clientName} keeps its downloads. Try again in a moment.` : 'Choose the base folder below first.'}
          </p>
        )}

        <Row icon="folder" title="Base folder" desc="Each label gets a folder inside it: with the base /media, the label Movies goes to /media/Movies." stack>
          <SaveField
            id="mover-base"
            label="Base folder"
            hidden
            value={base}
            saved={body.base}
            placeholder="/media"
            onChange={setBaseDraft}
            check={(v) => folderProblem(v)}
            hint={baseDraft !== null && baseDraft !== body.base ? moveNote : undefined}
            save={async (v) => {
              const err = await saveFolders((cur) => ({ base: v, overrides: cur.overrides ?? {} }))
              if (!err) setBaseDraft(null)
              return err
            }}
          />
        </Row>

        <details className="more-rows">
          <summary>
            <span>Folders for individual labels</span>
            <small>{own ? `${own} ${own === 1 ? 'label has' : 'labels have'} its own folder` : 'Every label uses the base folder'}</small>
            <svg className="ic chev" viewBox="0 0 24 24" aria-hidden="true">
              <path d="M9 5l7 7-7 7" />
            </svg>
          </summary>
          {labels.length === 0 ? (
            <p className="hint">No torrent has a label yet. Labels you give torrents will be listed here.</p>
          ) : (
            <>
              {labels.length >= SEARCH_FROM && (
                <label className="search lsearch">
                  <span className="sr-only">Search labels</span>
                  <input type="search" value={find} onChange={(e) => setFind(e.target.value)} placeholder="Search labels" autoComplete="off" />
                </label>
              )}
              <ul className="lrows">
                {shown.map(([label, n]) => (
                  <li key={label} className="lrow">
                    <div className="lname">
                      <b>{label}</b>
                      <small>{n ? `${n.toLocaleString()} ${n === 1 ? 'torrent' : 'torrents'}` : 'No torrents now'}</small>
                    </div>
                    <SaveField
                      id={`mover-label-${label}`}
                      label={`Folder for the label ${label}`}
                      hidden
                      value={drafts[label] ?? saved[label] ?? ''}
                      saved={saved[label] ?? ''}
                      placeholder={base ? defaultFolder(base, label) : 'Set the base folder first'}
                      onChange={(v) => setDrafts((d) => ({ ...d, [label]: v }))}
                      check={(v) => (v.trim() === '' ? null : folderProblem(v))}
                      hint={drafts[label] !== undefined && drafts[label] !== (saved[label] ?? '') ? moveNote : undefined}
                      save={async (v) => {
                        const err = await saveFolders((cur) => {
                          const next = { ...(cur.overrides ?? {}) }
                          if (v.trim() === '') delete next[label]
                          else next[label] = v.trim()
                          return { base: cur.base, overrides: next }
                        })
                        if (!err)
                          setDrafts((d) => {
                            const { [label]: _gone, ...rest } = d
                            void _gone
                            return rest
                          })
                        return err
                      }}
                    />
                  </li>
                ))}
              </ul>
              {shown.length === 0 && <p className="hint">No label matches that.</p>}
              <p className="hint">Leave a folder empty to use the base folder.</p>
            </>
          )}
        </details>
      </Group>

      {confirm && (
        <ConfirmOn
          unsaved={draftsDirty}
          first={confirm}
          send={send}
          read={read}
          onDone={(moved) => {
            setConfirm(null)
            toast({ text: moved ? `Moving is on. ${torrentsWord(moved)} ${moved === 1 ? 'is' : 'are'} moving now.` : 'Moving is on. Nothing moves now; each torrent that finishes will.' })
          }}
          onClose={(unsure) => {
            setConfirm(null)
            if (unsure) void read().catch(() => {}) // the request never answered: show what is true
          }}
        />
      )}
    </>
  )
}

function ConfirmOn({ unsaved, first, send, read, onDone, onClose }: { unsaved: boolean; first: Shown; send: (make: (cur: MoverBody) => Omit<MoverPut, 'revision'>, onSend?: () => void) => Promise<MoverBody>; read: () => Promise<MoverBody>; onDone: (moved: number) => void; onClose: (unsure: boolean) => void }) {
  const [now, setNow] = useState(first) // what is on screen, and so what the enable sends
  const [changed, setChanged] = useState(false) // the count or folders moved while the dialog was open
  const [sending, setSending] = useState(false)
  const [stalled, setStalled] = useState(false) // no answer after HUNG_MS
  const [error, setError] = useState<string | null>(null)
  const busy = useRef(false) // a second click or Enter before the first has answered sends nothing
  return (
    <Modal title="Turn on moving files?" onClose={() => onClose(sending && stalled)} holdOpen={sending && !stalled} className="confirm-move">
      <Body
        now={now}
        unsaved={unsaved}
        changed={changed}
        sending={sending}
        stalled={stalled}
        error={error}
        onConfirm={async () => {
          if (busy.current) return
          busy.current = true
          setSending(true)
          setStalled(false)
          setError(null)
          let t: ReturnType<typeof setTimeout> | undefined
          try {
            // The folders sent are the ones shown. If the saved ones are no longer those, nothing is sent.
            await send(
              (cur) => {
                if (!sameFolders(cur, now)) throw new Moved()
                return { enabled: true, base: now.base, overrides: now.overrides, confirmCount: now.count }
              },
              () => (t = setTimeout(() => setStalled(true), HUNG_MS)), // the wait starts as it goes out
            )
            onDone(now.count)
          } catch (e) {
            const cur = staleCurrent(e)
            if (cur?.enabled) onClose(false) // it was turned on elsewhere: the switch shows it
            else if (cur) {
              // The settings changed since they were shown. Show what is saved now and ask again.
              setNow(shownFrom(cur))
              setChanged(true)
            } else if (e instanceof Moved) {
              try {
                setNow(shownFrom(await read()))
                setChanged(true)
              } catch (e2) {
                setError(why(e2))
              }
            } else {
              const n = e instanceof ApiError && e.status === 409 ? (e.body as { count?: unknown; bytes?: unknown } | null) : null
              if (n && typeof n.count === 'number') {
                // The count changed since it was shown. The 409 gives the count for the very folders it was sent with;
                // show it and ask again. Nothing was moved.
                setNow((w) => ({ ...w, count: n.count as number, size: typeof n.bytes === 'number' ? n.bytes : 0 }))
                setChanged(true)
              } else setError(why(e))
            }
          } finally {
            clearTimeout(t)
            setSending(false)
            setStalled(false)
            busy.current = false
          }
        }}
      />
    </Modal>
  )
}

function Body({ now, unsaved, changed, sending, stalled, error, onConfirm }: { now: Shown; unsaved: boolean; changed: boolean; sending: boolean; stalled: boolean; error: string | null; onConfirm: () => void }) {
  const close = useClose()
  const { name: clientName } = useClient()
  const [all, setAll] = useState(false)
  const own = Object.entries(now.overrides)
  return (
    <>
      {changed && (
        <p className="error" role="alert">
          Something changed while you were reading. It is now {now.count.toLocaleString()}. Check it, then confirm again.
        </p>
      )}
      <p className="big-line" aria-live="polite">
        <b>{now.count > 0 ? `${willMove(now.count, now.size)}.` : 'Nothing is waiting to move right now.'}</b>
      </p>
      <p>
        {now.count > 0 ? 'Each goes to ' : 'From then on, each torrent that finishes will go to '}
        a folder named after its label, inside <code>{now.base}</code>
        {own.length > 0 && ', except these labels:'}
        {own.length === 0 && '.'}
      </p>
      {own.length > 0 && (
        <ul className="dest">
          {(all ? own : own.slice(0, 5)).map(([l, d]) => (
            <li key={l}>
              <b>{l}</b> <span aria-hidden="true">→</span> <code>{d}</code>
            </li>
          ))}
          {own.length > 5 && !all && (
            <li>
              <button type="button" className="linkbtn" onClick={() => setAll(true)}>
                and {own.length - 5} more
              </button>
            </li>
          )}
        </ul>
      )}
      <p>The files move on the disk. {clientName} keeps seeding them from the new place.</p>
      {now.count > 0 && <p className="hint">That is {bytes(now.size)} to copy or move. It runs in the background and can take a while.</p>}
      {unsaved && <p className="hint">You have folder changes you haven&apos;t saved. They are not used until you save them.</p>}
      <p className="warn">Agos never overwrites a file, but it can&apos;t put moved files back by itself. To undo it, move the torrents back by hand.</p>
      {error && (
        <p className="error" role="alert">
          {error}
        </p>
      )}
      {sending && !stalled && (
        <p className="hint" role="status">
          It is being turned on. That can&apos;t be called back now.
        </p>
      )}
      {stalled && (
        <p className="error" role="alert">
          Still waiting. Agos hasn&apos;t answered. It may or may not have turned on. You can close this; the switch will show what is true.
        </p>
      )}
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus disabled={sending && !stalled} onClick={close}>
          {stalled ? 'Close' : 'Cancel'}
        </button>
        <button type="button" className="btn danger" disabled={sending} onClick={onConfirm}>
          {sending ? 'Turning on…' : now.count > 0 ? `Turn on and move ${now.count.toLocaleString()}` : 'Turn on'}
        </button>
      </div>
    </>
  )
}
