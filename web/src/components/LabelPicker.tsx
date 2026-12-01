import { useId, useMemo, useState } from 'react'
import { labelProblem, labelsIn } from '../lib/labels'
import type { Torrent } from '../lib/types'
import { Modal, useClose } from './Modal'

const MOST_USED = 12

interface Props {
  /** How many torrents will be labelled. */
  count: number
  /** Every torrent, to list the labels in use. */
  all: readonly Torrent[]
  onConfirm: (label: string) => void
  onClose: () => void
}

/** Pick a label already in use or type a new one. An empty label clears it. */
export function LabelPicker({ count, all, onConfirm, onClose }: Props) {
  return (
    <Modal title={`Label ${count} ${count === 1 ? 'torrent' : 'torrents'}`} onClose={onClose}>
      <Body all={all} onConfirm={onConfirm} />
    </Modal>
  )
}

/** The label input with the labels already in use as chips. Shared with the Add dialog. */
export function LabelField({
  value,
  onChange,
  all,
  limit = MOST_USED,
  tried = true,
  autoFocus,
  disabled,
  title = 'Label',
}: {
  value: string
  onChange: (text: string) => void
  all: readonly Torrent[]
  limit?: number
  tried?: boolean
  autoFocus?: boolean
  disabled?: boolean
  title?: string
}) {
  const ids = { input: useId(), problem: useId() }
  const labels = useMemo(() => labelsIn(all).slice(0, limit), [all, limit])
  const label = value.trim()
  const problem = labelProblem(label)
  return (
    <>
      <div className="field">
        <label htmlFor={ids.input}>{title}</label>
        <input
          id={ids.input}
          data-autofocus={autoFocus ? '' : undefined}
          value={value}
          disabled={disabled}
          onChange={(e) => onChange(e.target.value)}
          autoComplete="off"
          aria-invalid={problem ? true : undefined}
          aria-describedby={ids.problem}
        />
        <p id={ids.problem} className="error" role="status">
          {problem && (tried || value) ? problem : ''}
        </p>
      </div>
      {labels.length > 0 && (
        <div className="chips" role="group" aria-label="Labels in use">
          {labels.map(([l, n]) => (
            <button key={l} type="button" className="chip" aria-pressed={l === label} disabled={disabled} onClick={() => onChange(l === label ? '' : l)}>
              {l}
              <small>{n}</small>
            </button>
          ))}
        </div>
      )}
    </>
  )
}

function Body({ all, onConfirm }: Pick<Props, 'all' | 'onConfirm'>) {
  const close = useClose()
  const [text, setText] = useState('')
  const [tried, setTried] = useState(false)
  const label = text.trim()
  const problem = labelProblem(label)
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (problem) return
        onConfirm(label)
        close()
      }}
    >
      <LabelField value={text} onChange={setText} all={all} tried={tried} autoFocus />
      <div className="actions">
        <button type="button" className="btn ghost" onClick={close}>
          Cancel
        </button>
        <button type="submit" className="btn">
          {label ? 'Set label' : 'Clear label'}
        </button>
      </div>
    </form>
  )
}
