import { useId, useMemo, useState } from 'react'
import { ApiError } from '../lib/api'
import { labelsIn } from '../lib/labels'
import { countMatches, createSaved, updateSaved, type Saved } from '../lib/saved'
import type { Torrent } from '../lib/types'
import { Modal, useClose } from './Modal'
import { SentenceEditor, type SentenceValue } from './SentenceEditor'

interface Props {
  /** Every torrent, for the label menu and the live count. */
  torrents: readonly Torrent[]
  /** The saved item being edited, or null to save a new one. */
  editing: Saved | null
  initial: { name: string; value: SentenceValue }
  /** Settings: the editor also picks what a rule does. */
  withAction?: boolean
  /** A rule's live count leaves out torrents with this label. */
  holdLabel?: string
  onSaved: (s: Saved) => void
  onClose: () => void
}

/** Name a view and say it in a sentence. Saving a new one posts it; editing keeps the item's action and enabled flag. */
export function SaveViewDialog({ torrents, editing, initial, withAction = false, holdLabel = '', onSaved, onClose }: Props) {
  const kind = withAction ? 'filter or rule' : 'saved filter'
  const title = editing ? `Edit ${kind}` : withAction ? 'New filter or rule' : 'Save this view'
  return (
    <Modal title={title} onClose={onClose}>
      <InDialog torrents={torrents} editing={editing} initial={initial} withAction={withAction} holdLabel={holdLabel} onSaved={onSaved} />
    </Modal>
  )
}

function InDialog(props: Omit<Props, 'onClose'>) {
  const close = useClose()
  return <SaveViewForm {...props} onDone={() => close()} />
}

interface FormProps extends Omit<Props, 'onClose'> {
  /** Runs after a save (true) and on Cancel (false). */
  onDone: (saved: boolean) => void
  /** Every change to the sentence, so a page can show what it matches as it is edited. */
  onChange?: (v: SentenceValue) => void
  /** A line under the sentence, for a page that needs to say something about it. */
  note?: string
}

/** The form itself: a name, the sentence, Cancel and Save. In a dialog here; Torrents shows it in the page. */
export function SaveViewForm({ torrents, editing, initial, withAction = false, holdLabel = '', onSaved, onDone, onChange, note }: FormProps) {
  const close = onDone
  const ids = { name: useId(), error: useId() }
  const [name, setName] = useState(initial.name)
  const [value, setValueState] = useState(initial.value)
  const setValue = (v: SentenceValue) => {
    setValueState(v)
    onChange?.(v)
  }
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const labels = useMemo(() => labelsIn(torrents).map(([l]) => l).filter((l) => l !== ''), [torrents])
  // The clock the ages count from is read when the dialog opens.
  const [now] = useState(() => Math.floor(Date.now() / 1000))
  const matches = useMemo(() => countMatches(torrents, value.sentence, value.action, holdLabel, now), [torrents, value.sentence, value.action, holdLabel, now])

  async function submit() {
    const n = name.trim()
    if (!n) {
      setError('Give it a name.')
      return
    }
    setBusy(true)
    setError('')
    try {
      const saved = editing
        ? await updateSaved(editing.id, { name: n, sentence: value.sentence, action: withAction ? value.action : editing.action, enabled: editing.enabled })
        : await createSaved({ name: n, sentence: value.sentence, action: withAction ? value.action : '' })
      onSaved(saved)
      close(true)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Couldn't save it. Try again.")
      setBusy(false)
    }
  }

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        void submit()
      }}
    >
      <div className="field">
        <label htmlFor={ids.name}>Name</label>
        <input
          id={ids.name}
          data-autofocus
          value={name}
          onChange={(e) => setName(e.target.value)}
          name="saved-name"
          autoComplete="off"
          data-1p-ignore
          data-lpignore="true"
          data-bwignore
          aria-invalid={error ? true : undefined}
          aria-describedby={ids.error}
        />
      </div>
      <SentenceEditor value={value} onChange={setValue} labels={labels} withAction={withAction} matches={matches} />
      {note && <p className="sed-note">{note}</p>}
      {withAction && value.action === 'removeData' && <p className="sed-warn">Files are deleted only after you confirm the card.</p>}
      <p id={ids.error} className="error" role="alert">
        {error}
      </p>
      <div className="actions">
        <button type="button" className="btn ghost" onClick={() => close(false)}>
          Cancel
        </button>
        <button type="submit" className="btn" disabled={busy}>
          Save
        </button>
      </div>
    </form>
  )
}
