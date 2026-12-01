import { useLayoutEffect, useRef, type ReactNode } from 'react'
import { Redirect, Route, Switch, useLocation, useRoute, useSearch } from 'wouter'
import { clockSeconds } from '../lib/format'
import { dayLine, greeting } from '../lib/home'
import { magnetFrom } from '../lib/install'
import { useMinute } from '../lib/useHome'
import { needsYou, useLive, useTorrent, useTorrents } from '../lib/live'
import { showsLine, useShows } from '../lib/useShows'
import { useAddDialog } from '../components/AddDialog'
import { RemovalToast } from '../components/RemovalToast'
import { ToastProvider } from '../components/Toasts'
import { Activity } from '../pages/Activity'
import { Home } from '../pages/Home'
import { Settings } from '../pages/Settings'
import { ShowForm } from '../pages/ShowForm'
import { Shows } from '../pages/Shows'
import { Torrent } from '../pages/Torrent'
import { Torrents } from '../pages/Torrents'
import { Shell } from './Shell'

// Client routes never end in a segment with a dot: the server treats such a
// path as a file and answers 404 for a file that is not there.
//
// The shell is mounted once, around all of the screens, so the rail keeps
// keyboard focus when you follow a link.

/** The header for the current route: its title and the line under it. */
function useHeader(user?: string): { title: string; subtitle?: ReactNode; pageTitle?: string } {
  const live = useLive()
  const torrents = useTorrents()
  const [onDetail, detail] = useRoute('/torrents/:hash')
  const found = useTorrent(detail?.hash ?? '')
  const now = useMinute() // the greeting and the date follow the clock, and roll over at midnight
  const [onHome] = useRoute('/')
  const [onList] = useRoute('/torrents')
  const [onActivity] = useRoute('/activity')
  const [onShows] = useRoute('/following')
  const [onNewShow] = useRoute('/following/new')
  const [onShow, showParams] = useRoute('/following/:id')
  const { shows } = useShows()
  if (onHome) {
    // The refusal banner says why the client is silent; its own card would say it twice.
    const n = needsYou(live.attention, live.reason).length
    // The time the client last answered. It moves on with every poll, so a time that stands still means something stopped.
    const fresh = live.connected && live.rtOK
    const asOf = live.loaded && live.lastOKAt > 0 ? ` · ${fresh ? 'Live as of' : 'Last update'} ${clockSeconds(live.lastOKAt)}` : ''
    return {
      title: user ? `${greeting(now)}, ${user}` : greeting(now),
      pageTitle: 'Home',
      subtitle: `${dayLine(now)} · ${n ? `${n} waiting for you` : 'Nothing needs you'}${asOf}`,
    }
  }
  if (onList) {
    const t = live.totals
    const n = (k: number) => k.toLocaleString()
    const parts: [number, string][] = [
      [t.count || torrents.length, 'torrents'], [t.downloading, 'arriving'], [t.seeding, 'seeding'], [t.stopped, 'stopped'],
    ]
    return {
      title: 'Torrents',
      subtitle: (
        <span className="counts">
          {parts.map(([k, word], i) => (
            <span key={word}>{i > 0 && ' · '}<b>{n(k)}</b> {word}</span>
          ))}
        </span>
      ),
    }
  }
  if (onDetail) return { title: found?.name ?? 'Torrent', subtitle: found ? undefined : 'Not found' }
  if (onShows) return { title: 'Following', subtitle: shows ? showsLine(shows) : 'What you follow' }
  if (onNewShow) return { title: 'Follow something', pageTitle: 'Follow something', subtitle: 'Name it and see what it would have grabbed' }
  if (onShow) {
    const name = shows?.find((s) => String(s.id) === showParams?.id)?.name
    return { title: name ?? 'Follow', subtitle: 'Change what is followed and see what it would have grabbed' }
  }
  if (onActivity) return { title: 'Activity', subtitle: 'What Agos did lately' }
  return { title: 'Settings', subtitle: 'Where files go, what needs you, and your account' }
}

/**
 * `/add` and `/add?magnet=…`: where the installed app's shortcut and a clicked
 * magnet link arrive. It opens the Add torrents dialog, with the magnet in its
 * field, over the list. Nothing is added until the person presses Add.
 */
function AddLink({ open, openWith }: { open: () => void; openWith: (links: string) => void }) {
  const search = useSearch()
  const [, navigate] = useLocation()
  const done = useRef(false)
  useLayoutEffect(() => {
    if (done.current) return
    done.current = true
    const magnet = magnetFrom(search)
    if (magnet) openWith(magnet)
    else open()
    navigate('/torrents', { replace: true })
  }, [search, navigate, open, openWith])
  return null
}

/** Every screen behind sign-in. */
export function Routes({ user }: { user?: string }) {
  const header = useHeader(user)
  const add = useAddDialog()
  return (
    <ToastProvider>
    <Shell {...header} onAdd={add.open}>
      <Switch>
        <Route path="/" component={Home} />
        <Route path="/torrents" component={Torrents} />
        <Route path="/torrents/:hash">{(p) => <Torrent hash={p.hash} />}</Route>
        <Route path="/following" component={Shows} />
        <Route path="/following/new">{() => <ShowForm id={null} />}</Route>
        <Route path="/following/:id">{(p) => (/^\d+$/.test(p.id) ? <ShowForm id={Number(p.id)} /> : <Redirect to="/following" replace />)}</Route>
        {/* The old addresses: bookmarks and links from before the rename. */}
        <Route path="/shows">
          <Redirect to="/following" replace />
        </Route>
        <Route path="/shows/new">
          <Redirect to="/following/new" replace />
        </Route>
        <Route path="/shows/:id">{(p) => <Redirect to={`/following/${p.id}`} replace />}</Route>
        <Route path="/add">{() => <AddLink open={add.open} openWith={add.openWith} />}</Route>
        <Route path="/activity" component={Activity} />
        <Route path="/settings" component={Settings} />
        <Route>
          <Redirect to="/" replace />
        </Route>
      </Switch>
    </Shell>
    {add.element}
    <RemovalToast />
    </ToastProvider>
  )
}
