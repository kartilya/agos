import { useState } from 'react'
import { ApiError } from '../lib/api'
import { bytes, torrents } from '../lib/format'
import { runRule } from '../lib/saved'
import { Modal, useClose } from './Modal'

type Rule = NonNullable<import('../lib/types').AttentionItem['rule']>

/** What the server answered, and the rule the answer was for (the card's, or the one a refresh swapped in). */
export interface RuleDone {
  ids: string[]
  count: number
  skipped: number
  rule: Rule
}

interface Props {
  rule: Rule
  /** The rule's sentence in words. */
  sentence: string
  /** Runs after the server acted: what it answered. */
  onDone: (reply: RuleDone) => void
  /** Runs when the server refused because the list changed (409) and sent nothing to show instead: its sentence. */
  onStale: (message: string) => void
  onClose: () => void
}

/** The 409 body of a stale run: `current` is the rule's card now, or null when nothing matches. Undefined from an older server. */
function currentOf(e: ApiError): Rule | null | undefined {
  const b = e.body as { stale?: unknown; current?: unknown } | null
  if (!b || b.stale !== true || !('current' in b)) return undefined
  if (b.current === null) return null
  const c = b.current as Partial<Rule> | undefined
  if (!c || typeof c.count !== 'number' || typeof c.fingerprint !== 'string') return undefined
  return c.count <= 0 ? null : (c as Rule)
}

/**
 * "Remove 12 torrents?" for a rule's card. Nothing happens until Confirm, and
 * the server acts only if the rule still offers what the card was built from.
 * If not (409), the dialog stays open and shows the list as it is now, so the
 * next Confirm acts on what the person has just read. Only an older server,
 * which sends no current list, makes it close and hand the sentence to onStale.
 */
export function RuleDialog({ rule: first, sentence, onDone, onStale, onClose }: Props) {
  const [rule, setRule] = useState<Rule | null>(first)
  const [changed, setChanged] = useState(false)
  const stop = (rule ?? first).action === 'stop'
  const title = rule ? `${stop ? 'Stop' : 'Remove'} ${torrents(rule.count)}?` : `Nothing to ${stop ? 'stop' : 'remove'}`
  return (
    <Modal title={title} onClose={onClose}>
      <Body
        rule={rule}
        stop={stop}
        changed={changed}
        sentence={sentence}
        onDone={onDone}
        onStale={onStale}
        onRefresh={(r) => {
          setRule(r)
          setChanged(true)
        }}
      />
    </Modal>
  )
}

function Body({
  rule,
  stop,
  changed,
  sentence,
  onDone,
  onStale,
  onRefresh,
}: Pick<Props, 'sentence' | 'onDone' | 'onStale'> & { rule: Rule | null; stop: boolean; changed: boolean; onRefresh: (r: Rule | null) => void }) {
  const close = useClose()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  if (!rule)
    return (
      <div>
        <p className="warn" role="status">
          Nothing matches this rule any more.
        </p>
        <div className="actions">
          <button type="button" className="btn" data-autofocus onClick={close}>
            Close
          </button>
        </div>
      </div>
    )
  const n = rule.count
  async function confirm() {
    if (!rule) return
    setBusy(true)
    setError('')
    try {
      const r = await runRule(rule.id, rule.fingerprint)
      onDone({ ...r, rule })
      close()
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        const cur = currentOf(e)
        if (cur !== undefined) {
          onRefresh(cur && { ...rule, ...cur })
          setBusy(false)
          return
        }
        onStale(e.message)
        close()
        return
      }
      setError(e instanceof ApiError ? e.message : "Couldn't do that. Try again.")
      setBusy(false)
    }
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        if (!busy) void confirm()
      }}
    >
      {changed && (
        <p className="warn" role="status">
          {`The list changed while this was open. It is now ${torrents(n)}.`}
        </p>
      )}
      <p>{sentence}</p>
      <p>{n === 1 ? `It holds ${bytes(rule.size)}.` : `Together they hold ${bytes(rule.size)}.`}</p>
      {rule.action === 'removeData' && <p className="warn">{`${n === 1 ? 'Its files' : 'Their files'} will be deleted from the disk. This can't be undone.`}</p>}
      {rule.action === 'remove' && <p className="hint">{n === 1 ? 'Its files stay on the disk.' : 'Their files stay on the disk.'}</p>}
      {error && (
        <p className="warn" role="alert">
          {error}
        </p>
      )}
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus onClick={close}>
          Cancel
        </button>
        <button type="submit" className={stop ? 'btn' : 'btn danger'} disabled={busy}>
          {stop ? `Stop ${torrents(n)}` : `Remove ${torrents(n)}`}
        </button>
      </div>
    </form>
  )
}
