import { useId, useState } from 'react'
import { folderProblem } from '../lib/labels'
import { Modal, useClose } from './Modal'

interface Props {
  count: number
  onConfirm: (dir: string) => void
  onClose: () => void
}

/** Move to a folder typed by the person. The server checks it and says why if it won't do. */
export function MoveDialog({ count, onConfirm, onClose }: Props) {
  return (
    <Modal title={`Move ${count} ${count === 1 ? 'torrent' : 'torrents'}`} onClose={onClose}>
      <Body count={count} onConfirm={onConfirm} />
    </Modal>
  )
}

function Body({ count, onConfirm }: Pick<Props, 'count' | 'onConfirm'>) {
  const close = useClose()
  const [text, setText] = useState('')
  const [tried, setTried] = useState(false)
  const ids = { input: useId(), problem: useId() }
  const problem = folderProblem(text)
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault()
        setTried(true)
        if (problem) return
        onConfirm(text.trim())
        close()
      }}
    >
      <div className="field">
        <label htmlFor={ids.input}>Move to this folder</label>
        <input
          id={ids.input}
          data-autofocus
          value={text}
          onChange={(e) => setText(e.target.value)}
          placeholder="/data/Movies"
          autoComplete="off"
          autoCapitalize="off"
          spellCheck={false}
          aria-invalid={tried && problem ? true : undefined}
          aria-describedby={ids.problem}
        />
        <p id={ids.problem} className="error" role="status">
          {tried && problem ? problem : ''}
        </p>
      </div>
      <p className="hint">Agos moves the files and then points the torrent at the new place. Nothing is overwritten.</p>
      <div className="actions">
        <button type="button" className="btn ghost" onClick={close}>
          Cancel
        </button>
        <button type="submit" className="btn">
          Move {count} {count === 1 ? 'torrent' : 'torrents'}
        </button>
      </div>
    </form>
  )
}
