// The About tab: what identifies a torrent and when things happened to it,
// with the two things people take away from it: its hash and its .torrent file.
import { useState } from 'react'
import { ApiError } from '../lib/api'
import { useClient } from '../lib/client'
import { fileName, saveFile } from '../lib/download'
import { ago, bytes, dateTime } from '../lib/format'
import { useTorrent } from '../lib/live'
import type { TorrentInfo } from '../lib/types'
import { CopyButton } from './CopyButton'
import { useToast } from './Toasts'

const LINK = /^https?:\/\/\S+$/

export function About({ hash, info }: { hash: string; info: TorrentInfo }) {
  const t = useTorrent(hash)
  const { can } = useClient()
  const toast = useToast()
  const [saving, setSaving] = useState(false)
  if (!t) return null
  const moving = t.upRate > 0 || t.downRate > 0

  async function save() {
    if (saving || !t) return
    setSaving(true)
    try {
      await saveFile(`/api/torrents/${encodeURIComponent(hash)}/file`, fileName(t.name, '.torrent'))
    } catch (err) {
      toast({ text: err instanceof ApiError ? err.message : "Couldn't save the file.", tone: 'bad' })
    } finally {
      setSaving(false)
    }
  }

  return (
    <>
      <dl className="about">
        <dt>Info hash</dt>
        <dd className="hashline">
          <code>{hash}</code>
          <CopyButton text={hash} label="Copy info hash" />
        </dd>
        <dt>Added</dt>
        <dd>{dateTime(t.added)}</dd>
        <dt>Finished</dt>
        <dd>{t.finished > 0 ? dateTime(t.finished) : 'Not yet'}</dd>
        <dt>Last active</dt>
        <dd>{moving ? 'Now' : t.lastActive > 0 ? ago(t.lastActive) : 'Not since Agos began keeping track'}</dd>
        <dt>Downloaded</dt>
        <dd>{bytes(info.downloaded)}</dd>
        <dt>Uploaded</dt>
        <dd>{bytes(t.upTotal)}</dd>
        <dt>Torrent made</dt>
        <dd>{dateTime(info.created)}</dd>
        <dt>Private</dt>
        <dd>{info.private ? 'Yes: peers come only from its tracker' : 'No'}</dd>
        {can.comment && info.comment && (
          <>
            <dt>Comment</dt>
            <dd>
              {LINK.test(info.comment) ? (
                <a href={info.comment} target="_blank" rel="noreferrer noopener">
                  {info.comment}
                </a>
              ) : (
                info.comment
              )}
            </dd>
          </>
        )}
      </dl>
      <div className="aboutacts">
        {can.torrentFile && (
          <button type="button" className="btn sm" onClick={() => void save()} aria-busy={saving || undefined}>
            Download .torrent
          </button>
        )}
        {!info.private && (
          <CopyButton text={`magnet:?xt=urn:btih:${hash}&dn=${encodeURIComponent(t.name)}`} label="Copy magnet link">
            Copy magnet link
          </CopyButton>
        )}
      </div>
    </>
  )
}
