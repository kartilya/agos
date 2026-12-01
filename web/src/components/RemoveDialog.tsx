import { useState } from 'react'
import { useClient } from '../lib/client'
import { dataPath } from '../lib/dataPath'
import { bytes } from '../lib/format'
import type { Torrent } from '../lib/types'
import { Modal, useClose } from './Modal'

interface Props {
  /** What will be sent: the selection without the torrents that are being moved. */
  torrents: readonly Torrent[]
  /** How many selected torrents were left out because they are being moved. */
  skipped?: number
  /** Open with "Also delete its data" already ticked: the person chose "Remove and delete files". */
  deleteData?: boolean
  onConfirm: (withData: boolean) => void
  onClose: () => void
}

/**
 * "Remove N torrents?" Deleting their data is a separate choice, unticked every
 * time the dialog opens (it is mounted fresh each time) unless the button that
 * opened it said "delete files". Either way nothing happens until it is confirmed.
 */
export function RemoveDialog({ torrents, skipped = 0, deleteData = false, onConfirm, onClose }: Props) {
  const n = torrents.length
  return (
    <Modal title={`Remove ${n} ${n === 1 ? 'torrent' : 'torrents'}?`} onClose={onClose}>
      <Body torrents={torrents} skipped={skipped} deleteData={deleteData} onConfirm={onConfirm} />
    </Modal>
  )
}

function Body({ torrents, skipped = 0, deleteData = false, onConfirm }: Pick<Props, 'torrents' | 'skipped' | 'deleteData' | 'onConfirm'>) {
  const close = useClose()
  const [withData, setWithData] = useState(deleteData)
  const n = torrents.length
  const noun = n === 1 ? 'torrent' : 'torrents'
  const total = bytes(torrents.reduce((sum, t) => sum + t.size, 0))
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        onConfirm(withData)
        close()
      }}
    >
      <p>{n === 1 ? `It holds ${total}.` : `Together they hold ${total}.`}</p>
      {skipped > 0 && (
        <p className="hint">
          {skipped === 1 ? '1 selected torrent is being moved, so it is left out.' : `${skipped.toLocaleString()} selected torrents are being moved, so they are left out.`}
        </p>
      )}
      <label className="check">
        <input type="checkbox" checked={withData} onChange={(e) => setWithData(e.target.checked)} />
        {n === 1 ? 'Also delete its data' : 'Also delete their data'}
      </label>
      <p className={withData ? 'warn' : 'hint'} role="status">
        {withData
          ? `${n === 1 ? 'Its files' : 'Their files'} will be deleted from the disk. This can't be undone.`
          : `${n === 1 ? 'Its files' : 'Their files'} stay on the disk.`}
      </p>
      {withData && <Paths torrents={torrents} />}
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus onClick={close}>
          Cancel
        </button>
        <button type="submit" className="btn danger">
          {withData ? 'Remove and delete data' : `Remove ${n} ${noun}`}
        </button>
      </div>
    </form>
  )
}

const FIRST = 5 // paths shown before "and N more"

/** The exact paths "delete data" removes: each torrent's own file or folder. */
function Paths({ torrents }: Pick<Props, 'torrents'>) {
  const { name: clientName } = useClient()
  const [all, setAll] = useState(false)
  const shown = all ? torrents : torrents.slice(0, FIRST)
  return (
    <ul className="dest" aria-label="What will be deleted">
      {shown.map((t) => {
        const p = dataPath(t)
        return <li key={t.hash}>{p ? <code>{p}</code> : `${t.name}: ${clientName} doesn't say where its files are, so they won't be deleted.`}</li>
      })}
      {!all && torrents.length > FIRST && (
        <li>
          <button type="button" className="linkbtn" onClick={() => setAll(true)}>
            and {(torrents.length - FIRST).toLocaleString()} more
          </button>
        </li>
      )}
    </ul>
  )
}
