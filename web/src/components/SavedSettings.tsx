// Saved filters and rules, managed in Settings. A rule never acts by itself: it
// lines its matches up under Waiting for you and the owner clicks. The counts
// here are worked out in the browser from the live list; the server decides
// what a rule really picks.
import { useCallback, useEffect, useId, useMemo, useState } from 'react'
import { ApiError } from '../lib/api'
import { ago, bytes, torrents as torrentsText } from '../lib/format'
import { labelProblem } from '../lib/labels'
import { useTorrents } from '../lib/live'
import { ACTION_TEXT, countMatches, deleteSaved, describeSentence, EMPTY, listSaved, ruleShadow, shadowDay, shadowSentence, updateSaved, type RulePick, type Saved } from '../lib/saved'
import { getSettings, HOLD_KEY, putSettings } from '../lib/settings'
import type { Torrent } from '../lib/types'
import { Modal, useClose } from './Modal'
import { SaveViewDialog } from './SaveViewDialog'
import { Group, Row, SaveField, Switch } from './SettingsParts'
import { useToast } from './Toasts'

const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')

/** "then remove them and delete their files": the action's phrase, lower-cased at its start. */
function thenLine(s: Saved): string | null {
  if (s.action === '') return null
  const t = ACTION_TEXT[s.action]
  return `then ${t.charAt(0).toLowerCase()}${t.slice(1)}`
}

export function SavedSettings() {
  const toast = useToast()
  const torrents = useTorrents()
  const [items, setItems] = useState<Saved[] | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [hold, setHold] = useState<string | null>(null) // the saved hold label; null until loaded
  const [holdFailed, setHoldFailed] = useState(false)
  const [holdDraft, setHoldDraft] = useState<string | null>(null)
  const [editor, setEditor] = useState<null | { editing: Saved | null }>(null)
  const [asking, setAsking] = useState<Saved | null>(null)
  const [tries, setTries] = useState(0)
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  const holdHint = useId()

  useEffect(() => {
    let current = true
    listSaved().then(
      (l) => current && (setFailed(null), setItems(Array.isArray(l) ? l : [])),
      (e: unknown) => current && setFailed(why(e)),
    )
    getSettings().then(
      (b) => current && (setHoldFailed(false), setHold(b.holdLabel ?? '')),
      () => current && setHoldFailed(true),
    )
    return () => {
      current = false
    }
  }, [tries])
  // The ages count from now, so the clock moves on while the page is open.
  useEffect(() => {
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 30_000)
    return () => clearInterval(id)
  }, [])

  const retry = () => {
    setFailed(null)
    setTries((n) => n + 1)
  }

  const toggle = useCallback(
    async (s: Saved, on: boolean) => {
      setItems((l) => l && l.map((x) => (x.id === s.id ? { ...x, enabled: on } : x)))
      try {
        const saved = await updateSaved(s.id, { name: s.name, sentence: s.sentence, action: s.action, enabled: on })
        setItems((l) => l && l.map((x) => (x.id === s.id ? saved : x)))
      } catch (e) {
        setItems((l) => l && l.map((x) => (x.id === s.id ? { ...x, enabled: s.enabled } : x)))
        toast({ text: `Couldn't turn "${s.name}" ${on ? 'on' : 'off'}. ${why(e)}`, tone: 'bad' })
      }
    },
    [toast],
  )

  async function remove(s: Saved) {
    try {
      await deleteSaved(s.id)
      setItems((l) => l && l.filter((x) => x.id !== s.id))
      toast({ text: `Deleted "${s.name}".` })
    } catch (e) {
      toast({ text: `Couldn't delete "${s.name}". ${why(e)}`, tone: 'bad' })
    }
  }

  const heldLabel = hold ?? ''
  return (
    <Group title="Filters and rules" note="A rule never acts by itself. It lines its matches up under Waiting for you, and you click.">
      {failed ? (
        <div className="inline-fail" role="alert">
          <p>{failed}</p>
          <button type="button" className="btn sm" onClick={retry}>
            Try again
          </button>
        </div>
      ) : items === null ? (
        <div className="sk saved-sk" role="status" aria-label="Loading your filters and rules">
          <span className="sk-line w70" />
          <span className="sk-line w40" />
          <span className="sk-line w70" />
          <span className="sk-line w40" />
        </div>
      ) : (
        <>
          {items.length === 0 && <p className="saved-empty">No saved filters yet. Type one the way you&apos;d say it.</p>}
          {items.map((s) => (
            <SavedRow key={s.id} s={s} torrents={torrents} hold={heldLabel} now={now} onToggle={toggle} onEdit={() => setEditor({ editing: s })} onDelete={() => setAsking(s)} />
          ))}
          <div className="saved-new">
            <button type="button" className="btn" onClick={() => setEditor({ editing: null })}>
              New filter or rule
            </button>
          </div>
        </>
      )}
      {hold === null && holdFailed && (
        <Row icon="tag" title="Never touch torrents labelled" stack>
          <div className="inline-fail">
            <p className="error" role="alert">
              Couldn&apos;t load this setting.
            </p>
            <button type="button" className="btn sm" onClick={retry}>
              Retry
            </button>
          </div>
        </Row>
      )}
      {hold !== null && (
        <Row icon="tag" title="Never touch torrents labelled" desc={<span id={holdHint}>No rule will ever pick a torrent with this label.</span>} stack>
          <SaveField
            id="hold-label"
            label="Never touch torrents labelled"
            hidden
            placeholder="Keep"
            value={holdDraft ?? hold}
            saved={hold}
            onChange={setHoldDraft}
            check={(v) => labelProblem(v.trim())}
            describedBy={holdHint}
            save={async (v) => {
              try {
                const b = await putSettings({ [HOLD_KEY]: v.trim() })
                setHold(b.holdLabel ?? v.trim())
                setHoldDraft(null)
                return null
              } catch (e) {
                return why(e)
              }
            }}
          />
        </Row>
      )}
      {editor && (
        <SaveViewDialog
          torrents={torrents}
          editing={editor.editing}
          withAction
          holdLabel={heldLabel}
          initial={
            editor.editing
              ? { name: editor.editing.name, value: { sentence: editor.editing.sentence, action: editor.editing.action } }
              : { name: '', value: { sentence: EMPTY, action: '' } }
          }
          onSaved={(s) => {
            setItems((l) => (l ? (l.some((x) => x.id === s.id) ? l.map((x) => (x.id === s.id ? s : x)) : [...l, s]) : l))
            toast({ text: `Saved "${s.name}".` })
          }}
          onClose={() => setEditor(null)}
        />
      )}
      {asking && (
        <Modal title="Delete filter or rule?" onClose={() => setAsking(null)}>
          <DeleteBody name={asking.name} onConfirm={() => void remove(asking)} />
        </Modal>
      )}
    </Group>
  )
}

function DeleteBody({ name, onConfirm }: { name: string; onConfirm: () => void }) {
  const close = useClose()
  return (
    <>
      <p>{`Delete "${name}"? Torrents are not touched.`}</p>
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus onClick={close}>
          Cancel
        </button>
        <button
          type="button"
          className="btn danger"
          onClick={() => {
            onConfirm()
            close()
          }}
        >
          Delete
        </button>
      </div>
    </>
  )
}

function SavedRow({ s, torrents, hold, now, onToggle, onEdit, onDelete }: { s: Saved; torrents: readonly Torrent[]; hold: string; now: number; onToggle: (s: Saved, on: boolean) => void; onEdit: () => void; onDelete: () => void }) {
  const id = useId()
  const live = useMemo(() => countMatches(torrents, s.sentence, s.action, hold, now), [s, torrents, hold, now])
  const then = thenLine(s)
  const [opened, setOpened] = useState<null | 'stillHere' | 'missed'>(null)
  return (
    <Row
      icon={s.action === '' ? 'search' : 'bolt'}
      title={<span id={id}>{s.name}</span>}
      stack
      desc={
        <>
          <span className="saved-line">{describeSentence(s.sentence)}</span>
          <span className="saved-line">{live.count === 0 ? 'Nothing matches now' : `${torrentsText(live.count)} ${live.count === 1 ? 'matches' : 'match'} now · ${bytes(live.size)}`}</span>
          {then && <span className="saved-line">{then}</span>}
          {s.shadow && <ShadowLine s={s} now={now} onOpen={setOpened} />}
        </>
      }
    >
      <div className="saved-acts">
        {opened && (
          <Modal title={opened === 'missed' ? 'Removed without being picked' : 'Still here two days after being picked'} onClose={() => setOpened(null)}>
            <PickList id={s.id} which={opened} />
          </Modal>
        )}
        {s.action !== '' && <Switch checked={s.enabled} onChange={(on) => onToggle(s, on)} labelledBy={id} />}
        <button type="button" className="btn sm ghost" onClick={onEdit} aria-label={`Edit ${s.name}`}>
          Edit
        </button>
        <button type="button" className="btn sm ghost danger-text" onClick={onDelete} aria-label={`Delete ${s.name}`}>
          Delete
        </button>
      </div>
    </Row>
  )
}

function ShadowLine({ s, now, onOpen }: { s: Saved; now: number; onOpen: (w: 'stillHere' | 'missed') => void }) {
  const r = s.shadow
  if (!r) return null
  if (!r.ready) {
    return (
      <span className="saved-line saved-shadow" data-testid={`shadow-${s.id}`}>
        {`Being checked against what you remove · day\u00a0${shadowDay(r.since, now)}\u00a0of\u00a07`}
      </span>
    )
  }
  const { clean, parts } = shadowSentence(r)
  return (
    <span className="saved-line saved-shadow" data-testid={`shadow-${s.id}`} data-ok={clean ? '' : undefined}>
      {parts.map((p, i) =>
        p.list ? (
          <button key={i} type="button" className="linkbtn" onClick={() => onOpen(p.list!)}>
            {p.text}
          </button>
        ) : (
          <span key={i}>{p.text}</span>
        ),
      )}
    </span>
  )
}

/** The torrents behind one of the numbers, newest first. */
function PickList({ id, which }: { id: number; which: 'stillHere' | 'missed' }) {
  const [rows, setRows] = useState<RulePick[] | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  useEffect(() => {
    let current = true
    ruleShadow(id).then(
      (b) => current && setRows(b[which] ?? []),
      (e: unknown) => current && setFailed(why(e)),
    )
    return () => {
      current = false
    }
  }, [id, which])
  const close = useClose()
  return (
    <>
      {failed ? (
        <p role="alert">{failed}</p>
      ) : rows === null ? (
        <div className="sk" role="status" aria-label="Loading the list">
          <span className="sk-line w70" />
          <span className="sk-line w40" />
          <span className="sk-line w70" />
        </div>
      ) : (
        <ul className="pick-list">
          {rows.map((p) => (
            <li key={p.hash}>
              <span className="pick-name">{p.name}</span>
              <span className="pick-when">{ago(which === 'missed' ? p.gone : p.picked)}</span>
            </li>
          ))}
        </ul>
      )}
      <div className="actions">
        <button type="button" className="btn" data-autofocus onClick={close}>
          Close
        </button>
      </div>
    </>
  )
}
