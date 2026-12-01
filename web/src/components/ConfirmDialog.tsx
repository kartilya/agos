import { useState, type ReactNode } from 'react'
import { Modal, useClose } from './Modal'

interface Props {
  title: string
  children: ReactNode
  /** The button that goes ahead, in words that say what it does. */
  confirm: string
  /** Red, for something that removes. The safe button (Cancel) has focus either way. */
  danger?: boolean
  /** Does it. Resolves to what went wrong in words (the dialog stays open and says it), or null when it worked. */
  onConfirm: () => Promise<string | null>
  onClose: () => void
}

/** A question with Cancel and one button that does the thing. The button is busy at once, so it can't be pressed twice. */
export function ConfirmDialog({ title, children, confirm, danger, onConfirm, onClose }: Props) {
  return (
    <Modal title={title} onClose={onClose}>
      <Body confirm={confirm} danger={danger} onConfirm={onConfirm}>
        {children}
      </Body>
    </Modal>
  )
}

function Body({ children, confirm, danger, onConfirm }: Pick<Props, 'children' | 'confirm' | 'danger' | 'onConfirm'>) {
  const close = useClose()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function go() {
    setBusy(true)
    setError('')
    const err = await onConfirm()
    if (err) {
      setError(err)
      setBusy(false)
      return
    }
    close()
  }
  return (
    <div>
      {children}
      <p className="error" role="alert">
        {error}
      </p>
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus onClick={close}>
          Cancel
        </button>
        <button type="button" className={danger ? 'btn danger' : 'btn'} disabled={busy} aria-busy={busy || undefined} onClick={() => void go()}>
          {confirm}
        </button>
      </div>
    </div>
  )
}
