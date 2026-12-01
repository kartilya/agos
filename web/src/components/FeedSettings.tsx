// Settings: the RSS feeds Agos reads to find new episodes. A feed's address
// carries the owner's passkey, so the server only ever sends it masked and this
// screen never keeps a full one: the field is emptied the moment it is sent.
import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Icon } from '../app/icons'
import { ApiError } from '../lib/api'
import { ago } from '../lib/format'
import { checkFeed, createFeed, deleteFeed, listFeeds, updateFeed, type Feed } from '../lib/shows'
import { loadShows } from '../lib/useShows'
import { useTorrents } from '../lib/live'
import { labelProblem } from '../lib/labels'
import { LabelField } from './LabelPicker'
import { FeedBrowse } from './FeedBrowse'
import { useReportDirty } from './LeaveGuard'
import { Modal, useClose } from './Modal'
import { Group, Row, Switch } from './SettingsParts'
import { useToast } from './Toasts'

const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')

/** "Checked 3 min ago · 212 listed", or the feed's own problem. */
function Status({ f }: { f: Feed }) {
  if (f.error) {
    return (
      <span className="feed-line" data-tone="warn">
        <Icon name="warn" />
        {f.error}
      </span>
    )
  }
  if (!f.checked) return <span className="feed-line">Not checked yet</span>
  return <span className="feed-line">{`Checked ${ago(f.checked)} · ${f.items.toLocaleString('en-US')} listed`}</span>
}

/** A name for a feed nobody named: the site's own, from the address. Never the path or query, which hold the passkey. */
function hostOf(address: string): string {
  try {
    return new URL(address).hostname.slice(0, 60)
  } catch {
    return ''
  }
}

/** `reload` changes when something elsewhere on the screen added feeds (the import). */
export function FeedSettings({ reload = 0 }: { reload?: number }) {
  const toast = useToast()
  const [feeds, setFeeds] = useState<Feed[] | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [tries, setTries] = useState(0)
  const [asking, setAsking] = useState<Feed | null>(null)
  const [browsing, setBrowsing] = useState<Feed | null>(null)
  const [checking, setChecking] = useState<ReadonlySet<number>>(new Set())

  useEffect(() => {
    let current = true
    listFeeds().then(
      (l) => current && (setFailed(null), setFeeds(Array.isArray(l) ? l : [])),
      (e: unknown) => current && setFailed(why(e)),
    )
    return () => {
      current = false
    }
  }, [tries, reload])

  const put = (f: Feed) => setFeeds((l) => l && l.map((x) => (x.id === f.id ? f : x)))

  const toggle = useCallback(
    async (f: Feed, on: boolean) => {
      put({ ...f, enabled: on })
      try {
        put(
          await updateFeed(f.id, {
            name: f.name,
            label: f.label,
            every: f.every,
            enabled: on,
          }),
        )
      } catch (e) {
        put(f)
        toast({
          text: `Couldn't turn "${f.name}" ${on ? 'on' : 'off'}. ${why(e)}`,
          tone: 'bad',
        })
      }
    },
    [toast],
  )

  async function check(f: Feed) {
    setChecking((s) => new Set(s).add(f.id))
    try {
      put(await checkFeed(f.id))
    } catch (e) {
      toast({ text: `Couldn't check "${f.name}". ${why(e)}`, tone: 'bad' })
    } finally {
      setChecking((s) => {
        const n = new Set(s)
        n.delete(f.id)
        return n
      })
    }
  }

  async function remove(f: Feed) {
    try {
      const { paused } = await deleteFeed(f.id)
      setFeeds((l) => l && l.filter((x) => x.id !== f.id))
      toast({
        text: paused > 0 ? `Feed removed. ${paused} ${paused === 1 ? 'follow' : 'follows'} paused.` : `Removed "${f.name}".`,
      })
      void loadShows() // follows that watched only this feed are now paused
    } catch (e) {
      toast({ text: `Couldn't remove "${f.name}". ${why(e)}`, tone: 'bad' })
    }
  }

  return (
    <Group title="Feeds" note="Agos reads these to find new episodes.">
      {failed ? (
        <div className="inline-fail" role="alert">
          <p>{failed}</p>
          <button type="button" className="btn sm" onClick={() => (setFailed(null), setTries((n) => n + 1))}>
            Try again
          </button>
        </div>
      ) : feeds === null ? (
        <div className="sk saved-sk" role="status" aria-label="Loading your feeds">
          <span className="sk-line w70" />
          <span className="sk-line w40" />
        </div>
      ) : (
        <>
          {feeds.length === 0 && <p className="saved-empty">No feeds yet. Add a tracker&apos;s RSS address to follow things.</p>}
          {feeds.map((f) => (
            <FeedRow key={f.id} f={f} busy={checking.has(f.id)} onToggle={toggle} onCheck={() => void check(f)} onBrowse={() => setBrowsing(f)} onRemove={() => setAsking(f)} />
          ))}
          <AddFeed
            onAdded={(f) => {
              setFeeds((l) => (l ? [...l, f] : l))
              toast({
                text: `Added "${f.name}". ${f.items.toLocaleString('en-US')} listed.`,
              })
            }}
          />
        </>
      )}
      {browsing && (
        <Modal title={`What "${browsing.name}" lists`} className="browse" onClose={() => setBrowsing(null)}>
          <FeedBrowse feed={browsing} />
        </Modal>
      )}
      {asking && (
        <Modal title="Remove this feed?" onClose={() => setAsking(null)}>
          <RemoveBody name={asking.name} onConfirm={() => void remove(asking)} />
        </Modal>
      )}
    </Group>
  )
}

function FeedRow({
  f,
  busy,
  onToggle,
  onCheck,
  onBrowse,
  onRemove,
}: {
  f: Feed
  busy: boolean
  onToggle: (f: Feed, on: boolean) => void
  onCheck: () => void
  onBrowse: () => void
  onRemove: () => void
}) {
  const id = useId()
  return (
    <Row
      icon="current"
      title={<span id={id}>{f.name}</span>}
      stack
      desc={
        <>
          <span className="feed-line feed-addr">{f.url}</span>
          <Status f={f} />
        </>
      }
    >
      <div className="feed-acts">
        <Switch checked={f.enabled} onChange={(on) => onToggle(f, on)} labelledBy={id} />
        <button type="button" className="btn sm ghost" onClick={onBrowse} aria-label={`Browse ${f.name}`}>
          Browse
        </button>
        <button type="button" className="btn sm ghost" disabled={busy} onClick={onCheck} aria-label={`${busy ? 'Checking…' : 'Check now'}: ${f.name}`}>
          {busy ? 'Checking…' : 'Check now'}
        </button>
        <button type="button" className="btn sm ghost danger-text" onClick={onRemove} aria-label={`Remove ${f.name}`}>
          Remove
        </button>
      </div>
    </Row>
  )
}

function RemoveBody({ name, onConfirm }: { name: string; onConfirm: () => void }) {
  const close = useClose()
  return (
    <>
      <p>
        <b>{name}</b>
      </p>
      <p>Removes this feed. Follows that watch only this feed are paused until you pick another.</p>
      <div className="actions">
        <button type="button" className="btn ghost" data-autofocus onClick={close}>
          Cancel
        </button>
        <button
          type="button"
          className="btn danger"
          onClick={() => {
            onConfirm()
            close()
          }}
        >
          Remove feed
        </button>
      </div>
    </>
  )
}

/** The form under the rows. The address is typed, sent and emptied; it is never put back on screen. */
function AddFeed({ onAdded }: { onAdded: (f: Feed) => void }) {
  const torrents = useTorrents()
  const [address, setAddress] = useState('')
  const [name, setName] = useState('')
  const [label, setLabel] = useState('')
  const [problem, setProblem] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const addressRef = useRef<HTMLInputElement>(null)
  const ids = {
    address: useId(),
    hint: useId(),
    err: useId(),
    name: useId(),
    nameHint: useId(),
  }
  useReportDirty('feed-new', address !== '' || name !== '')

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    const url = address.trim()
    if (url === '') {
      setProblem('Paste the address of the feed.')
      addressRef.current?.focus()
      return
    }
    if (labelProblem(label.trim())) return // the label field already says why
    setBusy(true)
    setProblem(null)
    try {
      const f = await createFeed({
        name: name.trim() || hostOf(url) || 'Feed',
        url,
        label: label.trim(),
        every: 300,
      })
      setAddress('')
      setName('')
      setLabel('')
      onAdded(f)
    } catch (err) {
      setProblem(why(err))
      addressRef.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="feed-new" onSubmit={submit} noValidate aria-label="Add a feed">
      <div className="field">
        <label htmlFor={ids.address}>Feed address</label>
        <span id={ids.hint} className="hint">
          The RSS link from your tracker. It is kept private and is not shown again.
        </span>
        <input
          ref={addressRef}
          id={ids.address}
          name="feed-address"
          type="url"
          inputMode="url"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          enterKeyHint="go"
          value={address}
          onChange={(e) => {
            setAddress(e.target.value)
            setProblem(null)
          }}
          aria-invalid={problem ? true : undefined}
          aria-describedby={[ids.hint, problem ? ids.err : ''].filter(Boolean).join(' ')}
          placeholder="https://"
        />
        <p id={ids.err} className="error" role={problem ? 'alert' : undefined}>
          {problem ?? ''}
        </p>
      </div>
      <div className="feed-pair">
        <div className="field">
          <label htmlFor={ids.name}>Name</label>
          <input
            id={ids.name}
            name="feed-name"
            autoComplete="off"
            maxLength={60}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Optional. Defaults to the site's name"
          />
        </div>
        <div className="feed-label">
          <LabelField value={label} onChange={setLabel} all={torrents} limit={6} tried={false} title="Label for what it adds" />
        </div>
      </div>
      <div className="actions">
        <button type="submit" className="btn" disabled={busy}>
          {busy ? 'Adding…' : 'Add feed'}
        </button>
      </div>
    </form>
  )
}
