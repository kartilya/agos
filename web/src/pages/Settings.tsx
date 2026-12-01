import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Icon } from '../app/icons'
import { FeedSettings } from '../components/FeedSettings'
import { ImportSettings } from '../components/ImportSettings'
import { LabelField } from '../components/LabelPicker'
import { LeaveGuard, useReportDirty } from '../components/LeaveGuard'
import { MoverSettings } from '../components/MoverSettings'
import { SavedSettings } from '../components/SavedSettings'
import { Group, Row, SaveField } from '../components/SettingsParts'
import { SpeedSettings } from '../components/SpeedSettings'
import { useToast } from '../components/Toasts'
import { ApiError, signedOut } from '../lib/api'
import { canHandleMagnets, handleMagnets, install, useCanInstall } from '../lib/install'
import { labelProblem } from '../lib/labels'
import { useClient } from '../lib/client'
import { useLive, useTorrents } from '../lib/live'
import {
  changePassword,
  EXCLUDE_KEY,
  getSettings,
  MAX_PASSWORD_BYTES,
  MIN_PASSWORD,
  MINFREE_KEY,
  passwordProblem,
  percentProblem,
  putSettings,
  signOut,
  span,
  type SettingsBody,
} from '../lib/settings'

const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')

export function Settings() {
  const [body, setBody] = useState<SettingsBody | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [tries, setTries] = useState(0)
  const { can } = useClient()
  const [feedsVersion, setFeedsVersion] = useState(0) // the import adds feeds: the Feeds group asks again
  useEffect(() => {
    let current = true
    getSettings().then(
      (b) => current && (setFailed(null), setBody(b)),
      (e: unknown) => current && setFailed(why(e)),
    )
    return () => {
      current = false
    }
  }, [tries])
  const load = () => {
    setFailed(null)
    setTries((n) => n + 1)
  }

  return (
    <LeaveGuard>
      <div className="settings">
        {can.mover && <MoverSettings />}
        <SavedSettings />
        <WaitingGroup body={body} failed={failed} onSaved={setBody} onRetry={load} />
        <FeedSettings reload={feedsVersion} />
        {can.rutorrentImport && <ImportSettings onImported={() => setFeedsVersion((v) => v + 1)} />}
        <SpeedSettings />
        <ConnectionGroup address={body?.clientAddress ?? body?.rtorrent} autoManagement={body?.autoManagement} />
        <DeviceGroup />
        <AccountGroup />
      </div>
    </LeaveGuard>
  )
}

function WaitingGroup({ body, failed, onSaved, onRetry }: { body: SettingsBody | null; failed: string | null; onSaved: (b: SettingsBody) => void; onRetry: () => void }) {
  const torrents = useTorrents()
  const [label, setLabel] = useState<string | null>(null)
  const [pct, setPct] = useState<string | null>(null)
  const [refused, setRefused] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  const { can } = useClient()
  const hint = useId()
  const ids = { label: useId(), pct: useId() }

  const wasLabel = body?.[EXCLUDE_KEY] ?? ''
  const labelValue = label ?? wasLabel
  const labelChanged = body !== null && labelValue.trim() !== wasLabel
  useReportDirty('exclude-label', labelChanged)

  if (!body) {
    return (
      <Group title="Waiting for you">
        {failed ? (
          <div className="inline-fail" role="alert">
            <p>{failed}</p>
            <button type="button" className="btn sm" onClick={onRetry}>
              Try again
            </button>
          </div>
        ) : (
          <div className="sk" role="status" aria-label="Loading these settings">
            <span className="sk-line w70" />
            <span className="sk-line w40" />
          </div>
        )}
      </Group>
    )
  }

  async function saveLabel(e: FormEvent) {
    e.preventDefault()
    if (labelProblem(labelValue.trim())) return
    setRefused(null)
    try {
      onSaved(await putSettings({ [EXCLUDE_KEY]: labelValue.trim() }))
      setLabel(null)
      setSaved(true)
      clearTimeout(timer.current)
      timer.current = setTimeout(() => setSaved(false), 3000)
    } catch (err) {
      setRefused(why(err))
    }
  }

  return (
    <Group title="Waiting for you">
      <Row icon="tag" title="Label to leave out" desc="Finished torrents with this label never appear in Waiting for you. Leave it empty to leave none out." id={ids.label} stack>
        <form className="sfield" onSubmit={saveLabel} noValidate>
          <LabelField value={labelValue} onChange={(v) => { setLabel(v); setSaved(false); setRefused(null) }} all={torrents} limit={8} title="Label to leave out" tried />
          <div className="fline">
            <button type="submit" className="btn sm" disabled={!labelChanged || !!labelProblem(labelValue.trim())}>
              Save
            </button>
            <p className="saved" role="status">
              {saved && !labelChanged ? (
                <>
                  <Icon name="check" />
                  Saved
                </>
              ) : (
                ''
              )}
            </p>
          </div>
          {refused && (
            <p className="error" role="alert">
              {refused}
            </p>
          )}
        </form>
      </Row>
      {can.disks && (
        <Row icon="disk" title="Warn when a disk is nearly full" desc="Waiting for you shows a disk when its free space drops below this. 0 turns the warning off." id={ids.pct} stack>
          <SaveField
            id="min-free"
            label="Free space, in percent"
            hidden
            inputMode="decimal"
            suffix="% free"
            value={pct ?? String(body[MINFREE_KEY])}
            saved={String(body[MINFREE_KEY])}
            onChange={setPct}
            check={percentProblem}
            describedBy={hint}
            save={async (v) => {
              try {
                onSaved(await putSettings({ [MINFREE_KEY]: Number(v) }))
                setPct(null)
                return null
              } catch (e) {
                return why(e)
              }
            }}
          />
          <span id={hint} className="sr-only">
            A number from 0 to 50.
          </span>
        </Row>
      )}
    </Group>
  )
}

/** The ticking part: only this re-renders each second, not the screen around it. */
function Since({ at }: { at: number }) {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => clearInterval(id)
  }, [])
  return <time dateTime={new Date(at * 1000).toISOString()}>{span(Math.max(0, now - at))} ago</time>
}

function ConnectionGroup({ address, autoManagement }: { address?: string; autoManagement?: boolean }) {
  const { name } = useClient()
  const live = useLive()
  const toast = useToast()
  const addr = useId()
  const answering = live.rtOK
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(address ?? '')
      toast({ text: 'Address copied.' })
    } catch {
      toast({ text: "Couldn't copy it. Select the address and copy it by hand.", tone: 'bad' })
    }
  }
  return (
    <Group title="Connection">
      {address && (
        <Row icon="bolt" title={`${name} address`} desc={`Where Agos reaches ${name}. Set when Agos starts, so it can't be changed here.`} id={addr} stack>
          <div className="fline">
            <code className="addr" aria-labelledby={addr}>
              {address}
            </code>
            <button type="button" className="btn sm ghost" onClick={copy}>
              <Icon name="list" />
              Copy
            </button>
          </div>
        </Row>
      )}
      {autoManagement === false && (
        <p className="hint gwhy" role="status">
          Finished downloads stay in {name}&apos;s default folder. To file them by label, turn on Automatic torrent management in {name}&apos;s Downloads settings.
        </p>
      )}
      <Row icon="pulse" title="State" desc={live.reconnecting ? 'Agos lost its link to this page and is reconnecting.' : undefined}>
        {!live.loaded ? (
          <span className="state">Checking…</span>
        ) : (
          <span className="state" data-ok={answering ? '' : undefined} role="status">
            <i className={`dot ${answering ? 'g' : 'w'}`} aria-hidden="true" />
            {answering ? 'Answering' : live.lastOKAt > 0 ? <NotAnswering at={live.lastOKAt} /> : 'Not answering yet'}
          </span>
        )}
      </Row>
      <Row icon="hour" title="Last answer">
        {live.lastOKAt > 0 ? <Since at={live.lastOKAt} /> : <span className="hint">None yet</span>}
      </Row>
    </Group>
  )
}

/** "Not answering for 40 s". The seconds tick; a screen reader hears the sentence once, from the status role. */
function NotAnswering({ at }: { at: number }) {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => clearInterval(id)
  }, [])
  return (
    <>
      <span aria-hidden="true">Not answering for {span(Math.max(0, now - at))}</span>
      <span className="sr-only">Not answering</span>
    </>
  )
}

/**
 * What this browser can do with Agos: install it, and send magnet links to it.
 * Each row shows only where the browser offers it, and the group only when a row does.
 */
function DeviceGroup() {
  const installable = useCanInstall()
  const [magnets] = useState(canHandleMagnets)
  const [busy, setBusy] = useState(false)
  const [said, setSaid] = useState('')
  if (!installable && !magnets) return null
  const onInstall = async () => {
    if (busy) return
    setBusy(true)
    setSaid('')
    // Straight from the click: the browser installs only on a gesture.
    const outcome = await install()
    setBusy(false)
    setSaid(outcome === 'installed' ? 'Agos is installed.' : outcome === 'cancelled' ? 'Not installed. You can do it later.' : "Your browser couldn't install it.")
  }
  const onMagnets = () => setSaid(handleMagnets() ? 'Your browser asks you to confirm. Say yes there.' : "Your browser wouldn't take that.")
  return (
    <Group title="This device">
      {installable && (
        <Row icon="down" title="Install Agos" desc="Its own window and an icon in your dock or on your home screen.">
          {/* aria-disabled, not disabled: the button keeps focus while the browser asks. */}
          <button type="button" className="btn ghost" aria-disabled={busy || undefined} onClick={onInstall}>
            Install
          </button>
        </Row>
      )}
      {magnets && (
        <Row icon="bolt" title="Open magnet links with Agos" desc="A magnet link you click on any site opens Add torrents here, with the link filled in.">
          <button type="button" className="btn ghost" onClick={onMagnets}>
            Set up
          </button>
        </Row>
      )}
      <p className="hint devsaid" role="status">
        {said}
      </p>
    </Group>
  )
}

function AccountGroup() {
  const toast = useToast()
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const panel = useId()
  const signout = async () => {
    setBusy(true)
    try {
      await signOut()
      signedOut()
    } catch (e) {
      setBusy(false)
      toast({ text: `Couldn't sign out. ${why(e)}`, tone: 'bad' })
    }
  }
  return (
    <Group title="Account">
      <button type="button" className="srow rowbtn" aria-expanded={open} aria-controls={panel} onClick={() => setOpen((o) => !o)}>
        <span className="sic" aria-hidden="true">
          <Icon name="refresh" />
        </span>
        <span className="stext">
          <b>Change password</b>
          <small>You need your current password.</small>
        </span>
        <svg className="ic chev" data-open={open ? '' : undefined} viewBox="0 0 24 24" aria-hidden="true">
          <path d="M9 5l7 7-7 7" />
        </svg>
      </button>
      <div id={panel} hidden={!open}>
        {open && <PasswordForm onDone={() => setOpen(false)} />}
      </div>
      <div className="srow">
        <span className="sic" aria-hidden="true">
          <Icon name="back" />
        </span>
        <span className="stext">
          <b>Sign out</b>
          <small>You will need your password to come back.</small>
        </span>
        <div className="sctl">
          <button type="button" className="btn ghost" disabled={busy} onClick={signout}>
            {busy ? 'Signing out…' : 'Sign out'}
          </button>
        </div>
      </div>
    </Group>
  )
}

function PasswordForm({ onDone }: { onDone: () => void }) {
  const toast = useToast()
  const [cur, setCur] = useState('')
  const [pw, setPw] = useState('')
  const [again, setAgain] = useState('')
  const [tried, setTried] = useState(false)
  const [errs, setErrs] = useState<{ cur?: string; pw?: string; form?: string }>({})
  const [busy, setBusy] = useState(false)
  const ids = { cur: useId(), pw: useId(), again: useId(), rules: useId(), ce: useId(), pe: useId(), ae: useId(), fe: useId() }
  const dirty = cur !== '' || pw !== '' || again !== ''
  useReportDirty('password', dirty)

  const mine = {
    cur: tried && cur === '' ? 'Type your current password.' : errs.cur,
    pw: tried ? passwordProblem(pw) ?? errs.pw : errs.pw,
    again: tried && pw !== again ? 'These two don’t match.' : undefined,
  }

  async function submit(e: FormEvent) {
    e.preventDefault()
    setTried(true)
    setErrs({})
    if (cur === '' || passwordProblem(pw) || pw !== again) return
    setBusy(true)
    try {
      await changePassword(cur, pw)
      setCur('')
      setPw('')
      setAgain('')
      // The server ends the user's other sessions and keeps this one.
      toast({ text: 'Password changed. You stay signed in here; other places are signed out.' })
      onDone()
    } catch (err) {
      const m = why(err)
      if (err instanceof ApiError && err.status === 403) setErrs({ cur: m })
      else if (err instanceof ApiError && err.status === 400) setErrs({ pw: m })
      else setErrs({ form: m })
    } finally {
      setBusy(false)
    }
  }
  const bad = (m?: string | null) => (m ? true : undefined)
  return (
    <form className="pwform" onSubmit={submit} noValidate>
      <p id={ids.rules} className="hint">
        Use at least {MIN_PASSWORD} characters, and at most {MAX_PASSWORD_BYTES} bytes (about {MAX_PASSWORD_BYTES} letters; accents and emoji take more). Type the new one twice.
      </p>
      <div className="field">
        <label htmlFor={ids.cur}>Current password</label>
        <input id={ids.cur} type="password" autoComplete="current-password" value={cur} onChange={(e) => setCur(e.target.value)} aria-invalid={bad(mine.cur)} aria-describedby={mine.cur ? ids.ce : undefined} />
        <p id={ids.ce} className="error" role={mine.cur ? 'alert' : undefined}>
          {mine.cur ?? ''}
        </p>
      </div>
      <div className="field">
        <label htmlFor={ids.pw}>New password</label>
        <input id={ids.pw} type="password" autoComplete="new-password" value={pw} onChange={(e) => setPw(e.target.value)} aria-invalid={bad(mine.pw)} aria-describedby={[ids.rules, mine.pw ? ids.pe : ''].filter(Boolean).join(' ')} />
        <p id={ids.pe} className="error" role={mine.pw ? 'alert' : undefined}>
          {mine.pw ?? ''}
        </p>
      </div>
      <div className="field">
        <label htmlFor={ids.again}>New password again</label>
        <input id={ids.again} type="password" autoComplete="new-password" value={again} onChange={(e) => setAgain(e.target.value)} aria-invalid={bad(mine.again)} aria-describedby={mine.again ? ids.ae : undefined} />
        <p id={ids.ae} className="error" role={mine.again ? 'alert' : undefined}>
          {mine.again ?? ''}
        </p>
      </div>
      {errs.form && (
        <p className="error" role="alert">
          {errs.form}
        </p>
      )}
      <div className="actions">
        <button type="button" className="btn ghost" onClick={() => { setCur(''); setPw(''); setAgain(''); setErrs({}); setTried(false); onDone() }}>
          Cancel
        </button>
        <button type="submit" className="btn" disabled={busy}>
          {busy ? 'Changing…' : 'Change password'}
        </button>
      </div>
    </form>
  )
}
