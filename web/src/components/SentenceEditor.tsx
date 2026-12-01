import { useId, useState } from 'react'
import { ApiError } from '../lib/api'
import { bytes } from '../lib/format'
import { ACTION_TEXT, describeSentence, hasCondition, readText, type Age, type Ratio, type RuleAction, type Sentence, type SentenceState } from '../lib/saved'

export interface SentenceValue {
  sentence: Sentence
  action: RuleAction
}

const STATE_TEXT: Record<SentenceState, string> = {
  any: 'are in any state',
  finished: 'have finished',
  seeding: 'are seeding',
  stopped: 'are stopped',
  arriving: 'are arriving',
  problem: 'have a problem',
}
// Real labels are prefixed, so no label a person types can equal these two.
const ANY = 'any'
const NONE = 'none'
const LABEL = 'label:'
const NO_AGE = 'none'
const DEFAULT_AGE: Age = { clock: 'finished', op: 'more', n: 3, unit: 'weeks' }

/** A bracket: a native select with a name only a screen reader sees. */
function Pick({ name, value, onChange, children }: { name: string; value: string; onChange: (v: string) => void; children: React.ReactNode }) {
  return (
    <span className="sortctl">
      <label>
        <span className="sr-only">{name}</span>
        <select value={value} onChange={(e) => onChange(e.target.value)}>
          {children}
        </select>
      </label>
    </span>
  )
}

/** A number that keeps what is being typed until it is one we can use. */
function Num({ name, value, accept, pattern, onValid, inputMode = 'numeric' }: { name: string; value: number; accept: (n: number) => boolean; pattern: RegExp; onValid: (n: number) => void; inputMode?: 'numeric' | 'decimal' }) {
  const [draft, setDraft] = useState(String(value))
  const [seen, setSeen] = useState(value)
  if (value !== seen) {
    setSeen(value)
    if (!(pattern.test(draft) && Number(draft) === value)) setDraft(String(value))
  }
  return (
    <label>
      <span className="sr-only">{name}</span>
      <input
        className="sed-num"
        type="text"
        inputMode={inputMode}
        value={draft}
        onChange={(e) => {
          setDraft(e.target.value)
          const n = Number(e.target.value)
          if (pattern.test(e.target.value) && accept(n)) onValid(n)
        }}
      />
    </label>
  )
}

export function SentenceEditor({
  value,
  onChange,
  labels,
  withAction,
  matches,
}: {
  value: SentenceValue
  onChange: (v: SentenceValue) => void
  labels: readonly string[]
  withAction: boolean
  matches: { count: number; size: number } | null
}) {
  const { sentence: s, action } = value
  const errId = useId()
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [readAs, setReadAs] = useState('')
  const [readKey, setReadKey] = useState(0)
  const [adding, setAdding] = useState(false)
  const [lastAge, setLastAge] = useState<Age>(s.age ?? DEFAULT_AGE)
  if (s.age && s.age !== lastAge) setLastAge(s.age)

  const set = (patch: Partial<Sentence>) => {
    setReadAs('')
    onChange({ sentence: { ...s, ...patch }, action })
  }
  const showMore = adding || s.ratio !== null || s.name !== ''

  async function submit() {
    if (busy || text.trim() === '') return
    setBusy(true)
    setError('')
    try {
      const r = await readText(text)
      setReadKey((k) => k + 1)
      if (r.action !== '' && !hasCondition(r.sentence)) {
        // Text that only names an action sets the action and keeps what was picked.
        setReadAs(`${describeSentence(s)}, then ${ACTION_TEXT[r.action].toLowerCase()}`)
        onChange({ sentence: s, action: r.action })
      } else {
        setReadAs(r.text)
        onChange({ sentence: r.sentence, action: r.action })
      }
    } catch (e) {
      setReadAs('')
      setError(e instanceof ApiError ? e.message : 'Something went wrong.')
    } finally {
      setBusy(false)
    }
  }

  const labelValue = s.label === null ? ANY : s.label === '' ? NONE : LABEL + s.label
  const labelList = s.label !== null && s.label !== '' && !labels.includes(s.label) ? [s.label, ...labels] : labels

  return (
    <div className="sed">
      <div className="field sed-read">
        <label htmlFor={`${errId}-t`}>Describe it in your own words</label>
        <div className="sed-row">
          <input
            id={`${errId}-t`}
            type="text"
            autoComplete="off"
            value={text}
            placeholder="TV finished more than 3 weeks ago, remove and delete files"
            aria-invalid={error ? true : undefined}
            aria-describedby={error ? errId : undefined}
            onChange={(e) => setText(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault()
                void submit()
              }
            }}
          />
          <button type="button" className="btn ghost" aria-pressed={busy} disabled={busy} onClick={() => void submit()}>
            Read it
          </button>
        </div>
        {error && (
          <p id={errId} className="sed-err">
            {error}
          </p>
        )}
        {readAs && !error && (
          <p className="sed-ok">
            <span>Read as:</span> <span>{readAs}</span>
          </p>
        )}
      </div>

      <div className="sed-sentence">
        <span>Torrents labelled</span>
        <Pick name="Label" value={labelValue} onChange={(v) => set({ label: v === ANY ? null : v === NONE ? '' : v.slice(LABEL.length) })}>
          <option value={ANY}>any label</option>
          <option value={NONE}>no label</option>
          {labelList.map((l) => (
            <option key={l} value={LABEL + l}>
              {l}
            </option>
          ))}
        </Pick>
        <span>that</span>
        <Pick name="State" value={s.state} onChange={(v) => set({ state: v as SentenceState })}>
          {(Object.keys(STATE_TEXT) as SentenceState[]).map((k) => (
            <option key={k} value={k}>
              {STATE_TEXT[k]}
            </option>
          ))}
        </Pick>
        <Pick
          name="Age counted from"
          value={s.age ? s.age.clock : NO_AGE}
          onChange={(v) => set({ age: v === NO_AGE ? null : { ...lastAge, clock: v as Age['clock'] } })}
        >
          <option value="finished">finished</option>
          <option value="added">added</option>
          <option value={NO_AGE}>at any time</option>
        </Pick>
        {s.age && (
          <>
            <Pick name="More or less than" value={s.age.op} onChange={(v) => set({ age: { ...s.age!, op: v as Age['op'] } })}>
              <option value="more">more than</option>
              <option value="less">less than</option>
            </Pick>
            <Num
              key={`age${readKey}`}
              name="Age number"
              value={s.age.n}
              pattern={/^\d+$/}
              accept={(n) => n > 0}
              onValid={(n) => set({ age: { ...s.age!, n } })}
            />
            <Pick name="Age unit" value={s.age.unit} onChange={(v) => set({ age: { ...s.age!, unit: v as Age['unit'] } })}>
              <option value="days">days</option>
              <option value="weeks">weeks</option>
              <option value="months">months</option>
            </Pick>
            <span>ago</span>
          </>
        )}
      </div>

      {showMore ? (
        <div className="sed-sentence">
          <span>Ratio</span>
          <Pick
            name="Ratio condition"
            value={s.ratio ? s.ratio.op : NO_AGE}
            onChange={(v) => set({ ratio: v === NO_AGE ? null : { op: v as Ratio['op'], value: s.ratio?.value ?? 1 } })}
          >
            <option value={NO_AGE}>any</option>
            <option value="atLeast">of at least</option>
            <option value="under">under</option>
          </Pick>
          {s.ratio && (
            <Num
              key={`ratio${readKey}`}
              name="Ratio number"
              value={s.ratio.value}
              inputMode="decimal"
              pattern={/^\d+(\.\d+)?$/}
              accept={(n) => n >= 0}
              onValid={(n) => set({ ratio: { ...s.ratio!, value: n } })}
            />
          )}
          <label>
            <span>With</span> <span className="sr-only">Name contains</span>
            <input
              className="sed-num sed-name"
              type="text"
              value={s.name}
              placeholder="in the name"
              onChange={(e) => set({ name: e.target.value })}
            />
          </label>
        </div>
      ) : (
        <div>
          <button type="button" className="linkbtn" onClick={() => setAdding(true)}>
            Add a condition
          </button>
        </div>
      )}

      {withAction && (
        <div className="sed-then">
          <span>then</span>
          <Pick name="Then" value={action} onChange={(v) => {
              setReadAs('')
              onChange({ sentence: s, action: v as RuleAction })
            }}>
            <option value="">don&apos;t do anything</option>
            {(Object.keys(ACTION_TEXT) as Exclude<RuleAction, ''>[]).map((k) => (
              <option key={k} value={k}>
                {ACTION_TEXT[k]}
              </option>
            ))}
          </Pick>
        </div>
      )}

      <p className="sed-count" aria-live="polite">
        {matches === null
          ? 'Counting…'
          : matches.count === 0
            ? 'Matches nothing right now'
            : `Matches ${matches.count} ${matches.count === 1 ? 'torrent' : 'torrents'} · ${bytes(matches.size)} now`}
      </p>
    </div>
  )
}
