// The pieces every settings group is made of: a group with its label, a row
// with an icon, a title and a line of explanation, a switch, and a field that
// saves on its own.
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Icon, type IconName } from '../app/icons'
import { useReportDirty } from './LeaveGuard'

/** A labelled container. The label is the group's name for assistive technology too. */
export function Group({ title, note, tone, children }: { title: string; note?: string; tone?: 'risky'; children: ReactNode }) {
  const id = useId()
  return (
    <section className="sgroup" aria-labelledby={id}>
      <div className="glabel">
        <h2 id={id}>{title}</h2>
        {note && <span className="gnote">{note}</span>}
      </div>
      <div className="card group" data-tone={tone}>
        {children}
      </div>
    </section>
  )
}

/** An icon, a title, a line of explanation, and the control (or the value) on the right. */
export function Row({ icon, title, desc, id, children, stack }: { icon: IconName; title: ReactNode; desc?: ReactNode; id?: string; children?: ReactNode; stack?: boolean }) {
  return (
    <div className="srow" data-stack={stack ? '' : undefined}>
      <span className="sic" aria-hidden="true">
        <Icon name={icon} />
      </span>
      <div className="stext">
        <b id={id}>{title}</b>
        {desc && <small>{desc}</small>}
      </div>
      {children && <div className="sctl">{children}</div>}
    </div>
  )
}

/** On or off, announced with its name. A real checkbox, so Space toggles it. */
export function Switch({ checked, onChange, labelledBy, describedBy, disabled }: { checked: boolean; onChange: (on: boolean) => void; labelledBy: string; describedBy?: string; disabled?: boolean }) {
  return (
    <label className="switch">
      <input
        type="checkbox"
        role="switch"
        checked={checked}
        disabled={disabled}
        aria-labelledby={labelledBy}
        aria-describedby={describedBy}
        onChange={(e) => onChange(e.target.checked)}
      />
      <span className="track" aria-hidden="true">
        <span className="knob" />
      </span>
    </label>
  )
}

type Phase = 'idle' | 'saving' | 'saved'

/**
 * One value with its own Save. It checks the value before sending, shows what
 * the server refused beside the field, and says "Saved" when it worked. Nothing
 * is sent while typing.
 */
export function SaveField({
  id: dirtyId,
  label,
  hidden,
  value,
  saved,
  onChange,
  check,
  save,
  hint,
  placeholder,
  inputMode,
  suffix,
  className,
  describedBy,
}: {
  id: string
  label: string
  /** The label is shown by the row beside it: keep it for assistive technology only. */
  hidden?: boolean
  value: string
  /** What the server has now, to tell whether the field changed. */
  saved: string
  onChange: (v: string) => void
  /** Why the value can't be sent, or null. */
  check: (v: string) => string | null
  /** Sends it. Resolves to the server's refusal in words, or null when it worked. */
  save: (v: string) => Promise<string | null>
  hint?: ReactNode
  placeholder?: string
  inputMode?: 'numeric' | 'decimal' | 'text'
  suffix?: string
  className?: string
  describedBy?: string
}) {
  const ids = { input: useId(), msg: useId(), hint: useId() }
  const [touched, setTouched] = useState(false)
  const [refused, setRefused] = useState<string | null>(null)
  const [phase, setPhase] = useState<Phase>('idle')
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const changed = value !== saved
  useReportDirty(dirtyId, changed)
  useEffect(() => () => clearTimeout(timer.current), [])

  const problem = touched ? check(value) : null
  const message = problem ?? refused
  async function submit() {
    setTouched(true)
    if (check(value)) return
    setRefused(null)
    setPhase('saving')
    const err = await save(value)
    if (err) {
      setRefused(err)
      setPhase('idle')
      return
    }
    setPhase('saved')
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setPhase('idle'), 3000)
  }
  return (
    <form
      className={className ? `sfield ${className}` : 'sfield'}
      noValidate
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <label htmlFor={ids.input} className={hidden ? 'sr-only' : 'flabel'}>
        {label}
      </label>
      {hint && (
        <p id={ids.hint} className="hint">
          {hint}
        </p>
      )}
      <div className="fline">
        <input
          id={ids.input}
          value={value}
          placeholder={placeholder}
          inputMode={inputMode}
          autoComplete="off"
          spellCheck={false}
          aria-invalid={message ? true : undefined}
          aria-describedby={[describedBy, hint ? ids.hint : '', message ? ids.msg : ''].filter(Boolean).join(' ') || undefined}
          onChange={(e) => {
            onChange(e.target.value)
            setRefused(null)
            setPhase('idle')
          }}
          onBlur={() => changed && setTouched(true)}
        />
        {suffix && <span className="suffix">{suffix}</span>}
        <button type="submit" className="btn sm" disabled={!changed || phase === 'saving'}>
          {phase === 'saving' ? 'Saving…' : 'Save'}
        </button>
      </div>
      <p id={ids.msg} className="error" role={message ? 'alert' : undefined}>
        {message ?? ''}
      </p>
      <p className="saved" role="status">
        {phase === 'saved' && !changed ? (
          <>
            <Icon name="check" />
            Saved
          </>
        ) : (
          ''
        )}
      </p>
    </form>
  )
}
