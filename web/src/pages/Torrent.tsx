// One torrent: its header and actions, Health, its story, the transfer, and the
// Files, Peers, Trackers and About tabs. Everything but the Disk row and the tabs comes
// from the live store, so it is on screen the moment the page opens.
import { memo, useEffect, useId, useMemo, useState, type CSSProperties } from 'react'
import { useLocation } from 'wouter'
import { Icon } from '../app/icons'
import type { BulkChoice } from '../components/BulkBar'
import { DetailActions, PAUSED_REASON } from '../components/DetailActions'
import { DetailTabs } from '../components/DetailTabs'
import { Health } from '../components/Health'
import { LabelDialog } from '../components/LabelDialog'
import { Status } from '../components/ListParts'
import { MoveDialog } from '../components/MoveDialog'
import { RemoveDialog } from '../components/RemoveDialog'
import { Story } from '../components/Story'
import { TransferCard } from '../components/TransferCard'
import { api } from '../lib/api'
import { ago, bytes } from '../lib/format'
import { healthRows, type DiskReading } from '../lib/health'
import { useLabelTone, useLiveValue, useTorrent } from '../lib/live'
import { probe } from '../lib/probe'
import { initial } from '../lib/status'
import { TILE_HIGHLIGHT, tileGradient } from '../lib/tile'
import { goTo, requestListFocus, TILE } from '../lib/transition'
import { withBase } from '../lib/base'
import { useClient } from '../lib/client'
import type { DiskView, Torrent as T } from '../lib/types'
import { useTorrentActions } from '../lib/useTorrentActions'

const DISK_EVERY = 60_000

/** Disk readings from /api/home (memory only on the server), now and every minute. */
function useDisks(): DiskReading {
  const { can } = useClient()
  const [reading, setReading] = useState<DiskReading>({ state: 'loading' })
  useEffect(() => {
    if (!can.disks) return
    let current = true
    const read = () =>
      api<{ disks: DiskView[] | null }>('/api/home').then(
        (h) => current && setReading({ state: 'ready', disks: h.disks ?? [] }),
        // keep the last good reading if there was one
        () => current && setReading((r) => (r.state === 'ready' ? r : { state: 'failed' })),
      )
    void read()
    const id = setInterval(read, DISK_EVERY)
    return () => {
      current = false
      clearInterval(id)
    }
  }, [can.disks])
  return can.disks ? reading : OFF
}
const OFF: DiskReading = { state: 'off' }

/** Back to the list, with focus put on the list's tab stop once it is drawn. */
function useLeave() {
  const [, navigate] = useLocation()
  return () => {
    requestListFocus()
    goTo(navigate, '/torrents')
  }
}

function BackLink({ children }: { children: React.ReactNode }) {
  const leave = useLeave()
  return (
    <a
      href={withBase('/torrents')}
      className="back"
      onClick={(e) => {
        if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
        e.preventDefault()
        leave()
      }}
    >
      {children}
    </a>
  )
}

function Gone() {
  return (
    <div className="empty card">
      <h2>This torrent is no longer here</h2>
      <p className="hint">It may have been removed, or never was.</p>
      <BackLink>
        <span className="btn sm">Back to Torrents</span>
      </BackLink>
    </div>
  )
}

function DetailSkeleton() {
  return (
    <div className="detail" aria-busy="true" role="status" aria-label="Loading torrent">
      <div className="grid det" aria-hidden="true">
        <div className="left">
          <span className="sk-block" />
          <span className="sk-block" />
        </div>
        <div className="right">
          <span className="sk-block" />
        </div>
      </div>
    </div>
  )
}

function Detail({ t }: { t: T }) {
  const tone = useLabelTone()
  probe.detail?.(t.hash)
  const [, navigate] = useLocation()
  const actions = useTorrentActions()
  const attention = useLiveValue((l) => l.attention)
  const connected = useLiveValue((l) => l.connected)
  const disks = useDisks()
  const [dialog, setDialog] = useState<null | 'label' | 'move' | 'remove'>(null)
  const reasonId = useId()
  const moving = t.status === 'moving'
  const rows = useMemo(() => healthRows(t, disks, attention), [t, disks, attention])
  const busy = actions.busy.has(t.hash)

  function choose(c: BulkChoice) {
    if (c === 'label' || c === 'move' || c === 'remove') setDialog(c)
    else void actions.simple(c, [t])
  }

  return (
    <div className="detail" aria-busy={busy || undefined}>
      <div className="crumb">
        <BackLink>
          <span className="round">
            <Icon name="back" />
          </span>
          <span className="m">
            <span className="sr-only">Back to</span>{' '}Torrents
          </span>
        </BackLink>
        <span className="live">
          <i className={`dot ${connected ? 'g' : 'w'}`} aria-hidden="true" />
          {connected ? 'Live' : 'Reconnecting'}
        </span>
        <DetailActions t={t} paused={moving} reasonId={reasonId} onChoose={choose} />
      </div>
      {moving && (
        <p id={reasonId} className="hint pausenote" role="status">
          {PAUSED_REASON}
        </p>
      )}

      <div className="grid det">
        <div className="left">
          <section className="card hero" aria-label="Overview">
            <div className="tile" style={{ viewTransitionName: TILE, background: tileGradient(tone(t.label)), '--tile-highlight': TILE_HIGHLIGHT } as CSSProperties} aria-hidden="true">
              <span className="initial">{initial(t.name)}</span>
              <span className="tname">{t.name}</span>
            </div>
            <div className="meta">
              <div className="statusline">
                <Status t={t} busy={busy} />
              </div>
              <dl className="facts">
                <dt>Size</dt>
                <dd>{bytes(t.size)}</dd>
                <dt>Label</dt>
                <dd>{t.label || 'None'}</dd>
                <dt>Saved to</dt>
                <dd>{t.dir}</dd>
                <dt>Added</dt>
                <dd>{ago(t.added)}</dd>
              </dl>
            </div>
          </section>
          <div className="card two">
            <Health rows={rows} />
            <Story t={t} />
          </div>
          <DetailTabs hash={t.hash} />
        </div>
        <div className="right">
          <TransferCard t={t} />
        </div>
      </div>

      {dialog === 'label' && <LabelDialog count={1} onConfirm={(l) => void actions.label(l, [t])} onClose={() => setDialog(null)} />}
      {dialog === 'move' && <MoveDialog count={1} onConfirm={(d) => void actions.move(d, [t])} onClose={() => setDialog(null)} />}
      {dialog === 'remove' && (
        <RemoveDialog
          torrents={[t]}
          onConfirm={(withData) => {
            // Leave only once the server has taken the request; a refusal stays here with its toast.
            void actions.remove(withData, [t]).then((accepted) => {
              if (!accepted) return
              requestListFocus()
              goTo(navigate, '/torrents')
            })
          }}
          onClose={() => setDialog(null)}
        />
      )}
    </div>
  )
}

/** Escape goes back, unless it is only closing a dialog or leaving a field. */
function useEscapeBack() {
  const leave = useLeave()
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return
      const el = e.target as HTMLElement | null
      if (el?.closest('dialog') || document.querySelector('dialog[open]')) return
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName))) return
      leave()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  })
}

export const Torrent = memo(function Torrent({ hash }: { hash: string }) {
  const t = useTorrent(hash)
  const loaded = useLiveValue((l) => l.loaded)
  useEscapeBack()
  // Arriving from the list, the row that had focus is gone: put focus on the page, not nowhere.
  useEffect(() => {
    const a = document.activeElement
    if (!a || a === document.body || !a.isConnected) document.getElementById('main')?.focus({ preventScroll: true })
  }, [hash])
  if (!t) return loaded ? <Gone /> : <DetailSkeleton />
  return <Detail key={hash} t={t} />
})
