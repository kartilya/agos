import { useMemo, useRef, useState } from 'react'
import { Link } from 'wouter'
import { Icon } from '../app/icons'
import { useFlip } from '../lib/flip'
import { ago, bytes, torrents as torrentsText } from '../lib/format'
import { useClient } from '../lib/client'
import { labelsIn } from '../lib/labels'
import { needsYou, useLabelTone, useLiveValue, useTorrent, useTorrents } from '../lib/live'
import { snoozeRule } from '../lib/saved'
import { dismissGrab } from '../lib/shows'
import { initial } from '../lib/status'
import { TILE_PLAIN } from '../lib/tile'
import { trackerSentence } from '../lib/tracker'
import type { AttentionItem, Torrent } from '../lib/types'
import { useTorrentActions, type TorrentActions } from '../lib/useTorrentActions'
import { LabelDialog } from './LabelDialog'
import { MoveDialog } from './MoveDialog'
import { RemoveDialog } from './RemoveDialog'
import { RemovalRow } from './RemovalRow'
import { RuleDialog } from './RuleDialog'
import { startRemoval } from '../lib/removal'
import { useToast } from './Toasts'

/** Cards shown before "Show all". */
const SHOWN = 5
/** Label buttons on an unfiled card; "More" opens the full picker. */
const LABELS_SHOWN = 3

type Dialog =
  | null
  | { kind: 'label' | 'move'; t: Torrent }
  | { kind: 'remove'; t: Torrent; deleteData: boolean }
  | { kind: 'removeAll'; list: Torrent[]; deleteData: boolean }
  | { kind: 'rule'; item: AttentionItem }

/** What a card says: a title and a plain sentence, whatever the server's wording. */
export function describe(item: AttentionItem, torrent?: Torrent, client = 'rtorrent'): { title: string; line: string } {
  const name = item.name || torrent?.name || 'A torrent'
  switch (item.kind) {
    case 'torrent_error': {
      const raw = (torrent?.message || item.reason.replace(/^Has an error:\s*/, '')).trim()
      const line = raw ? trackerSentence(raw).text : `${client} reports a problem with it.`
      return { title: `${name} has a problem`, line }
    }
    case 'check_stuck':
      return { title: `${name} is stuck at checking`, line: item.reason }
    case 'move_failed':
      return { title: `Couldn't move ${name}`, line: item.reason }
    case 'grab':
      return { title: `Couldn't get ${name}`, line: item.reason }
    case 'unfiled':
      return { title: `${name} has no label yet`, line: 'A label tells Agos which folder to file it in.' }
    case 'rtorrent_unreachable':
      return { title: `${client} isn't answering`, line: item.reason }
    case 'disk_low':
      return { title: 'A disk is nearly full', line: item.reason }
    default:
      return { title: name, line: item.reason }
  }
}

/** One line on an error card: whether the library already holds this episode by another torrent. Nothing for a name that is not one episode. */
function CoverLine({ cover }: { cover: NonNullable<AttentionItem['cover']> }) {
  const { name } = useClient()
  if (cover.kind === 'none') return <span className="cover">No season pack or other copy of this episode in {name}.</span>
  // The same name but for a year: the same show named two ways, or a remake. Never worded as a copy you have.
  if (cover.kind === 'similar')
    return (
      <span className="cover">
        This may be the same episode:{' '}
        <Link href={`/torrents/${cover.hash}`} className="inlink">
          {cover.name}
        </Link>
        {cover.more > 0 && ` and ${cover.more.toLocaleString()} more`}. The names differ by a year, so check it is the same show before you delete files.
      </span>
    )
  return (
    <span className="cover">
      {cover.kind === 'pack' ? 'You have the season pack: ' : 'You have another copy of this episode: '}
      <Link href={`/torrents/${cover.hash}`} className="inlink">
        {cover.name}
      </Link>
      {cover.more > 0 && ` and ${cover.more.toLocaleString()} more`}
    </span>
  )
}

/** The labels to offer on an unfiled card: the most used few. Reads the whole list, so it is mounted only on such a card. */
function UnfiledButtons({ t, actions, onMore, strong, busy }: { t: Torrent; actions: TorrentActions; onMore: () => void; strong: boolean; busy: boolean }) {
  const all = useTorrents()
  const top = useMemo(() => labelsIn(all).slice(0, LABELS_SHOWN), [all])
  return (
    <>
      {top.map(([label], i) => (
        <button key={label} type="button" className={`btn sm ${strong && i === 0 ? '' : 'ghost'}`} disabled={busy} onClick={() => void actions.label(label, [t])}>
          {label}
        </button>
      ))}
      <button type="button" className={`btn sm ${top.length ? 'txt' : strong ? '' : 'ghost'}`} disabled={busy} onClick={onMore}>
        {top.length ? 'More…' : 'Choose a label…'}
      </button>
    </>
  )
}

/** The words on a rule card's one button. Shorter than ACTION_TEXT (lib/saved.ts), which words the same actions for the settings picker. */
const RULE_BUTTON: Record<string, string> = { removeData: 'Remove them and delete files', remove: 'Remove them', stop: 'Stop them' }

type RuleInfo = NonNullable<AttentionItem['rule']>

/** " · disk goes from 89% to 88% full", or nothing when the server has no figure. */
function diskText(r: RuleInfo): string {
  if (r.diskFrom <= 0) return ''
  return r.diskTo === r.diskFrom ? ` · disk stays at ${r.diskFrom}% full` : ` · disk goes from ${r.diskFrom}% to ${r.diskTo}% full`
}

/** A saved rule's matches as one card: the rule's action is the one filled button, and it is confirmed first. */
function RuleCard({ id, item, rule, open, snooze }: { id: string; item: AttentionItem; rule: RuleInfo; open: (d: Dialog) => void; snooze: (item: AttentionItem, rule: RuleInfo) => void }) {
  const remove = rule.action === 'removeData' || rule.action === 'remove'
  const label = RULE_BUTTON[rule.action] ?? 'Act on them'
  return (
    <li className="wait rule" data-card={id}>
      <div className="t">
        <span className="av" style={{ background: TILE_PLAIN }} aria-hidden="true">
          {initial(item.name || 'R')}
        </span>
        <div>
          <b>{item.name}</b>
          <span>{`${item.reason} · ${bytes(rule.size)}${diskText(rule)}`}</span>
        </div>
      </div>
      <div className="a" role="group" aria-label={`Actions for ${item.name}`}>
        <button type="button" className={`btn sm${remove ? ' ghost danger-text' : ''}`} onClick={() => open({ kind: 'rule', item })}>
          {label}
        </button>
        <Link href={`/torrents?saved=${rule.id}`} className="btn sm ghost">
          Review
        </Link>
        <button type="button" className="btn sm txt" onClick={() => snooze(item, rule)}>
          Not now
        </button>
      </div>
    </li>
  )
}

type GrabInfo = NonNullable<AttentionItem['grab']>

/** A follow's grab that failed for good: open the follow, or let it go. */
function GrabCard({ id, item, grab, dismiss }: { id: string; item: AttentionItem; grab: GrabInfo; dismiss: (item: AttentionItem, grab: GrabInfo) => void }) {
  const { name: clientName } = useClient()
  const { title, line } = describe(item, undefined, clientName)
  return (
    <li className="wait grab" data-card={id}>
      <div className="t">
        <span className="av" style={{ background: TILE_PLAIN }} aria-hidden="true">
          {initial(grab.show || item.name || 'S')}
        </span>
        <div>
          <b>{title}</b>
          <span>{line}</span>
        </div>
        {item.since > 0 && <span className="age">{ago(item.since)}</span>}
      </div>
      <div className="a" role="group" aria-label={`Actions for ${item.name}`}>
        {grab.showId ? (
          <Link href={`/following/${grab.showId}`} className="btn sm">
            Open the follow
          </Link>
        ) : null}
        <button type="button" className="btn sm txt" onClick={() => dismiss(item, grab)}>
          Dismiss
        </button>
      </div>
    </li>
  )
}

function Card({ id, item, actions, open }: { id: string; item: AttentionItem; actions: TorrentActions; open: (d: Dialog) => void }) {
  const t = useTorrent(item.hash)
  const tone = useLabelTone()
  const { name: clientName, can } = useClient()
  const { title, line } = describe(item, t, clientName)
  const names = item.actions ?? []
  const label = item.name || t?.name || ''
  // Moving, and trying a failed move again, are the mover's: a client without one has neither.
  const has = (a: string) => !!t && names.includes(a) && (can.mover || (a !== 'moveTo' && a !== 'retry'))
  // The one filled button on the card is the first of its actions that is safe to put forward. Removing is
  // never that: a card whose only action is Remove has no filled button.
  const primary = names.find((a) => has(a) && (a === 'recheck' || a === 'retry' || a === 'label' || a === 'moveTo'))
  const busy = !!t && actions.busy.has(t.hash)
  return (
    <li className="wait" data-card={id} aria-busy={busy || undefined}>
      <div className="t">
        <span className="av" style={{ background: tone(t?.label ?? '') }} aria-hidden="true">
          {label ? initial(label) : '!'}
        </span>
        <div>
          {item.hash ? (
            <Link href={`/torrents/${item.hash}`} className="rowlink">
              <b>{title}</b>
            </Link>
          ) : (
            <b>{title}</b>
          )}
          <span>{line}</span>
          {item.kind === 'torrent_error' && item.cover && <CoverLine cover={item.cover} />}
        </div>
        {item.since > 0 && <span className="age">{ago(item.since)}</span>}
      </div>
      <span className="sr-only" role="status">
        {busy ? 'Working on it' : ''}
      </span>
      {item.hash && !t && names.length > 0 && <p className="hint gone">It is no longer in {clientName}.</p>}
      {t && names.length > 0 && (
        <div className="a" role="group" aria-label={`Actions for ${label}`}>
          {has('label') && <UnfiledButtons t={t} actions={actions} onMore={() => open({ kind: 'label', t })} strong={primary === 'label'} busy={busy} />}
          {has('recheck') && (
            <button type="button" className={`btn sm ${primary === 'recheck' ? '' : 'ghost'}`} disabled={busy} onClick={() => void actions.simple('recheck', [t])}>
              Check it again
            </button>
          )}
          {has('retry') && (
            <button type="button" className={`btn sm ${primary === 'retry' ? '' : 'ghost'}`} disabled={busy} onClick={() => void actions.simple('retry', [t])}>
              Try again
            </button>
          )}
          {has('moveTo') && (
            <button type="button" className={`btn sm ${primary === 'moveTo' ? '' : 'ghost'}`} disabled={busy} onClick={() => open({ kind: 'move', t })}>
              Move to…
            </button>
          )}
          {has('remove') && (
            <>
              <button type="button" className="btn sm ghost danger-text" disabled={busy} onClick={() => open({ kind: 'remove', t, deleteData: false })}>
                Remove
              </button>
              <button type="button" className="btn sm ghost danger-text" disabled={busy} onClick={() => open({ kind: 'remove', t, deleteData: true })}>
                Remove and delete files
              </button>
            </>
          )}
        </div>
      )}
    </li>
  )
}

/** Several cards whose only way out is removal (their tracker dropped them): one row to deal with them together. */
function RemoveAll({ hashes, open }: { hashes: ReadonlySet<string>; open: (d: Dialog) => void }) {
  const torrents = useTorrents()
  const list = useMemo(() => torrents.filter((t) => hashes.has(t.hash)), [torrents, hashes])
  if (list.length < 2) return null
  return (
    <div className="wait-all" role="group" aria-label="All torrents their tracker dropped">
      <span>{list.length.toLocaleString()} can only be removed</span>
      <button type="button" className="btn sm ghost" onClick={() => open({ kind: 'removeAll', list, deleteData: false })}>
        Remove all
      </button>
      <button type="button" className="btn sm ghost" onClick={() => open({ kind: 'removeAll', list, deleteData: true })}>
        Remove all and delete files
      </button>
    </div>
  )
}

/** One card per thing that needs the person, each with its own actions. */
export function Waiting() {
  const loaded = useLiveValue((l) => l.loaded)
  const attention = useLiveValue((l) => l.attention)
  const reason = useLiveValue((l) => l.reason)
  const actions = useTorrentActions()
  const [dialog, setDialog] = useState<Dialog>(null)
  const [all, setAll] = useState(false)
  const toast = useToast()
  // Rule cards hidden by "Not now" before the server has answered, keyed by rule and fingerprint.
  const [snoozed, setSnoozed] = useState<ReadonlySet<string>>(new Set())
  const snoozeKey = (r: RuleInfo) => `${r.id}:${r.fingerprint}`
  const unhide = (k: string) => setSnoozed((s) => new Set([...s].filter((x) => x !== k)))
  function snooze(item: AttentionItem, r: RuleInfo) {
    const k = snoozeKey(r)
    setSnoozed((s) => new Set(s).add(k))
    snoozeRule(r.id, r.fingerprint).catch(() => {
      unhide(k)
      toast({ text: `Couldn't put ${item.name} off. It is back in the list.`, tone: 'bad' })
    })
  }
  // Failed grabs dismissed before the server has answered.
  const [dismissed, setDismissed] = useState<ReadonlySet<number>>(new Set())
  function dismiss(item: AttentionItem, g: GrabInfo) {
    setDismissed((d) => new Set(d).add(g.id))
    dismissGrab(g.id).catch(() => {
      setDismissed((d) => new Set([...d].filter((x) => x !== g.id)))
      toast({ text: `Couldn't dismiss ${item.name}. It is back in the list.`, tone: 'bad' })
    })
  }
  // A rule item with no rule has nothing to draw; it is never shown as a torrent card. Nor is a grab item with no grab.
  const visible = useMemo(
    () =>
      needsYou(attention, reason).filter((a) =>
        a.kind === 'rule' ? !!a.rule && !snoozed.has(snoozeKey(a.rule)) : a.kind === 'grab' ? !!a.grab && !dismissed.has(a.grab.id) : true,
      ),
    [attention, snoozed, dismissed, reason],
  )
  const shown = all ? visible : visible.slice(0, SHOWN)
  const close = () => setDialog(null)
  // A card that leaves fades where it was, and the cards under it slide up.
  const box = useRef<HTMLElement>(null)
  useFlip(box, { attr: 'card', leave: true })
  const removeOnly = useMemo(
    () => new Set(attention.filter((a) => a.hash && a.actions?.length === 1 && a.actions[0] === 'remove').map((a) => a.hash)),
    [attention],
  )
  return (
    <section ref={box} className="card waiting" aria-labelledby="wait-h">
      <div className="hd">
        <h2 id="wait-h">Waiting for you</h2>
        <span className="r">{loaded ? `${visible.length.toLocaleString()} open` : ''}</span>
      </div>
      <RemovalRow />
      {!loaded ? (
        <div className="sk" aria-hidden="true">
          <span className="sk-line w70" />
          <span className="sk-line w70" />
        </div>
      ) : visible.length === 0 ? (
        <p className="nothing">
          <span className="ok-ic" aria-hidden="true">
            <Icon name="check" />
          </span>
          Nothing needs you.
        </p>
      ) : (
        <>
          {removeOnly.size > 1 && <RemoveAll hashes={removeOnly} open={setDialog} />}
          <ul className="wait-list">
            {shown.map((a) => {
              const id = a.kind === 'rule' && a.rule ? `rule:${a.rule.id}` : a.kind === 'grab' && a.grab ? `grab:${a.grab.id}` : `${a.kind}:${a.hash}`
              return a.kind === 'rule' && a.rule ? (
                <RuleCard key={id} id={id} item={a} rule={a.rule} open={setDialog} snooze={snooze} />
              ) : a.kind === 'grab' && a.grab ? (
                <GrabCard key={id} id={id} item={a} grab={a.grab} dismiss={dismiss} />
              ) : (
                <Card key={id} id={id} item={a} actions={actions} open={setDialog} />
              )
            })}
          </ul>
          {visible.length > SHOWN && (
            <button type="button" className="btn sm ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
              {all ? 'Show fewer' : `Show all ${visible.length.toLocaleString()}`}
            </button>
          )}
        </>
      )}
      {dialog?.kind === 'rule' && dialog.item.rule && (
        <RuleDialog
          rule={dialog.item.rule}
          sentence={dialog.item.reason}
          onDone={({ count, skipped, ids, rule }) => {
            // Hide the card now, so a second Confirm can't queue the same removals before the list refreshes.
            // The rule is the one the dialog last showed: after a refresh its fingerprint is not the card's.
            setSnoozed((s) => new Set(s).add(snoozeKey(rule)).add(snoozeKey(dialog.item.rule!)))
            startRemoval(ids, rule.action === 'stop' ? 'stop' : 'remove')
            const verb = rule.action === 'stop' ? 'Stopping' : 'Removing'
            toast({ text: count === 0 ? 'Nothing matched any more.' : `${verb} ${torrentsText(count)}.${skipped > 0 ? ` ${skipped.toLocaleString()} skipped.` : ''}`, tone: 'ok' })
          }}
          onStale={(message) => toast({ text: message, tone: 'bad' })}
          onClose={close}
        />
      )}
      {dialog?.kind === 'label' && <LabelDialog count={1} onConfirm={(l) => void actions.label(l, [dialog.t])} onClose={close} />}
      {dialog?.kind === 'move' && <MoveDialog count={1} onConfirm={(d) => void actions.move(d, [dialog.t])} onClose={close} />}
      {dialog?.kind === 'removeAll' && (
        <RemoveDialog torrents={dialog.list} deleteData={dialog.deleteData} onConfirm={(w) => void actions.remove(w, dialog.list)} onClose={close} />
      )}
      {dialog?.kind === 'remove' && <RemoveDialog torrents={[dialog.t]} deleteData={dialog.deleteData} onConfirm={(w) => void actions.remove(w, [dialog.t])} onClose={close} />}
    </section>
  )
}
