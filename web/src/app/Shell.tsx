import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation } from 'wouter'
import { rate } from '../lib/format'
import { api, ApiError } from '../lib/api'
import { useClient, useRefreshClient } from '../lib/client'
import { useLive, useLiveValue, useSilentTrackers } from '../lib/live'
import { silentNotice } from '../lib/tracker'
import { useMode } from '../lib/mode'
import { Speeds } from '../components/Speeds'
import { Icon, type IconName } from './icons'
import { Mark } from './Mark'

interface NavItem {
  href: string
  label: string
  icon: IconName
}
const TOP: NavItem[] = [
  { href: '/', label: 'Home', icon: 'home' },
  { href: '/torrents', label: 'Torrents', icon: 'list' },
  { href: '/following', label: 'Following', icon: 'bolt' },
]
const BOTTOM: NavItem[] = [
  { href: '/activity', label: 'Activity', icon: 'pulse' },
  { href: '/settings', label: 'Settings', icon: 'gear' },
]

function NavLink({ href, label, icon }: NavItem) {
  const [loc] = useLocation()
  const here = href === '/' ? loc === '/' : loc === href || loc.startsWith(href + '/')
  return (
    <Link href={href} className="nav" aria-current={here ? 'page' : undefined}>
      <span className="pill">
        <Icon name={icon} />
      </span>
      {label}
    </Link>
  )
}

/** How long "answering again" stays up. */
const RECOVERED_FOR = 6000

/** "40 s", "3 min 20 s", "2 min". */
function span(secs: number): string {
  if (secs < 60) return `${secs} s`
  const m = Math.floor(secs / 60)
  const s = secs % 60
  return s ? `${m} min ${s} s` : `${m} min`
}

/** The ticking sentence, for the eyes. Screen readers get the steady one in the live region instead. */
function SilentBanner({ lastOKAt, client }: { lastOKAt: number; client: string }) {
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000))
  useEffect(() => {
    const id = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 1000)
    return () => clearInterval(id)
  }, [])
  return (
    <div className="notice" aria-hidden="true">
      {lastOKAt > 0
        ? `${client} hasn't answered for ${span(Math.max(0, now - lastOKAt))}. Showing the last known state.`
        : `${client} hasn't answered yet.`}
    </div>
  )
}

/** How long the button stays off after an accepted retry, if the stream says nothing. */
const SENT_WAIT_MS = 15000

/**
 * The client turned the name or password down, so Agos has stopped asking: it
 * would be banned for asking again on a timer. Only this button asks once more.
 * The live stream clears the banner when the client answers.
 */
function RefusedBanner({ client }: { client: string }) {
  const refreshClient = useRefreshClient()
  const live = useLive()
  const [busy, setBusy] = useState(false)
  // The retry was accepted; the stream has not cleared the banner yet.
  const [sent, setSent] = useState(false)
  const [said, setSaid] = useState('')
  // The stream saying it is still refused, or a pause long enough that it should have spoken, brings the button back.
  // The timer posts nothing: it only stops a banner that never clears from being stuck.
  useEffect(() => {
    if (!sent) return
    const t = window.setTimeout(() => setSent(false), SENT_WAIT_MS)
    return () => window.clearTimeout(t)
  }, [sent])
  const seen = useRef(live)
  useEffect(() => {
    if (seen.current !== live && sent) setSent(false)
    seen.current = live
  }, [live, sent])
  async function retry() {
    if (busy || sent) return
    setBusy(true)
    setSaid('')
    try {
      await api<void>('/api/client/retry', { method: 'POST' })
      seen.current = live
      setSent(true)
      // The page's own refetch of the client block; the stream's answering-again refetch is a second, intended one.
      refreshClient()
    } catch (e) {
      setSaid(e instanceof ApiError ? e.message : 'Something went wrong.')
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="notice refused">
      <div className="row" role="alert">
        <p>{client} refused the name or password Agos was given.</p>
        <button type="button" className="btn" disabled={busy || sent} aria-busy={busy || undefined} onClick={() => void retry()}>
          {busy ? 'Trying…' : 'Retry'}
        </button>
      </div>
      {/* Outside the alert, so a result is read once, not with the sentence again. */}
      <p className="why" role="status">
        {sent ? 'Signed in. Waiting for the next update.' : said}
      </p>
    </div>
  )
}

/**
 * The browser tab's title: the screen's name, with the speeds in front while
 * anything is moving, so a glance at the tab bar says whether rtorrent is busy.
 * A component of its own: it redraws on every speed change, and the shell
 * should not.
 */
export function TabTitle({ name }: { name: string }) {
  const down = useLiveValue((l) => l.totals.downRate)
  const up = useLiveValue((l) => l.totals.upRate)
  useEffect(() => {
    document.title = `${tabSpeeds(down, up)}${name} · Agos`
  }, [name, down, up])
  return null
}

/** "↓ 12.3 MB/s ↑ 4.1 MB/s · ", or nothing when both are still. */
export function tabSpeeds(down: number, up: number): string {
  if (down <= 0 && up <= 0) return ''
  return `${down > 0 ? `↓ ${rate(down)} ` : ''}${up > 0 ? `↑ ${rate(up)} ` : ''}· `
}

export function Shell({
  title,
  subtitle,
  pageTitle,
  onAdd,
  children,
}: {
  title: string
  subtitle?: ReactNode
  /** The tab's title when it differs from the heading (Home's heading is a greeting). */
  pageTitle?: string
  onAdd?: () => void
  children: ReactNode
}) {
  const live = useLive()
  const { name: client } = useClient()
  const refused = live.reason === 'signin_refused' && !live.reconnecting
  const [mode, toggleMode] = useMode()


  // One notice at a time: while the stream is down, what rtorrent last said is
  // stale anyway, so "Reconnecting" wins. A screen reader is told once, when a
  // notice appears or goes, by a steady sentence in the live region; the visible
  // banner (with its counting seconds) is hidden from assistive technology so
  // the count is not read out every second.
  const trouble = live.reconnecting
    ? 'Reconnecting. Showing the last known state.'
    : refused
      ? `${client} refused the name or password Agos was given.`
      : live.loaded && !live.rtOK
        ? `${client} hasn't answered. Showing the last known state.`
        : ''
  // A tracker that is down is said only while the client itself answers: its
  // torrents' messages are stale otherwise. The count is left out of what a
  // screen reader is told, so a changing number is not read out again.
  const trackers = silentNotice(useSilentTrackers())
  const waiting = !trouble && live.loaded && trackers ? trackers : null
  // When the trouble ends, say so for a few seconds: silence would leave a
  // screen reader user wondering whether it is over.
  const [seen, setSeen] = useState(trouble)
  const [recovered, setRecovered] = useState(false)
  if (seen !== trouble) {
    setSeen(trouble)
    setRecovered(!trouble)
  }
  useEffect(() => {
    if (!recovered) return
    const id = setTimeout(() => setRecovered(false), RECOVERED_FOR)
    return () => clearTimeout(id)
  }, [recovered])
  // The refusal banner is an alert of its own; saying it twice would be noise.
  const announce = refused ? '' : trouble || (recovered ? `${client} is answering again.` : (waiting?.who ?? ''))
  const notice = refused ? (
    <RefusedBanner client={client} />
  ) : live.reconnecting ? (
    <div className="notice" aria-hidden="true">
      Reconnecting. Showing the last known state.
    </div>
  ) : live.loaded && !live.rtOK ? (
    <SilentBanner lastOKAt={live.lastOKAt} client={client} />
  ) : recovered ? (
    <div className="notice ok" aria-hidden="true">
      {client} is answering again.
    </div>
  ) : waiting ? (
    <div className="notice" aria-hidden="true">
      <strong>{waiting.who}</strong> {waiting.rest}
    </div>
  ) : null

  return (
    <div className="app">
      <TabTitle name={pageTitle ?? title} />
      <a className="skip" href="#main">
        Skip to content
      </a>
      <nav className="rail" aria-label="Main">
        <div className="logo" aria-hidden="true">
          <Mark />
        </div>
        {TOP.map((n) => (
          <NavLink key={n.href} {...n} />
        ))}
        {BOTTOM.slice(0, 1).map((n) => (
          <NavLink key={n.href} {...n} />
        ))}
        <div className="sp" />
        {BOTTOM.slice(1).map((n) => (
          <NavLink key={n.href} {...n} />
        ))}
      </nav>
      <div className="col">
        <div className="sr-only" role="status">
          {announce}
        </div>
        {notice}
        <header className="top">
          <div>
            <h1>{title}</h1>
            {subtitle && <p className="sub">{subtitle}</p>}
          </div>
          <div className="r">
            <Speeds />
            <button type="button" className="round" aria-label="Dark mode" aria-pressed={mode === 'dark'} onClick={toggleMode}>
              <Icon name={mode === 'dark' ? 'moon' : 'sun'} />
            </button>
            <button type="button" className="btn" onClick={onAdd}>
              <Icon name="plus" />
              <span className="label">Add torrents</span>
            </button>
          </div>
        </header>
        <main id="main" tabIndex={-1}>
          {children}
        </main>
      </div>
    </div>
  )
}
