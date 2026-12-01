import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Redirect, Route, Router, Switch, useLocation, useSearch } from 'wouter'
import { base } from './lib/base'
import { keepAddLink, takeAddLink } from './lib/install'
import { aroundNav } from './lib/transition'
import { Routes } from './app/routes'
import { api, setUnauthorizedHandler } from './lib/api'
import { clientFrom, ClientProvider, useRefreshClient } from './lib/client'
import { LiveProvider, LiveStore, useLiveValue } from './lib/live'
import type { Me } from './lib/types'
import { Login } from './pages/Login'
import { ShellSkeleton } from './app/ShellSkeleton'

/** The whole app, with its routes under the base the server put in the page. */
export default function App() {
  return (
    <Router base={base()} aroundNav={aroundNav}>
      <Screens />
    </Router>
  )
}

function Screens() {
  const [me, setMe] = useState<Me | null>(null)
  const [failed, setFailed] = useState(false)
  const [, navigate] = useLocation()

  const signedOut = useCallback(() => setMe((m) => (m ? { ...m, user: null } : m)), [])

  useEffect(() => {
    setUnauthorizedHandler(signedOut)
    return () => setUnauthorizedHandler(null)
  }, [signedOut])

  useEffect(() => {
    let cancelled = false
    api<Me>('/api/me').then(
      (m) => !cancelled && setMe(m),
      () => !cancelled && setFailed(true),
    )
    return () => {
      cancelled = true
    }
  }, [])

  // One store for the signed-in session; it opens the stream when mounted.
  const store = useMemo(() => new LiveStore({ onSignedOut: signedOut }), [signedOut])

  // What the client can do may change once it is connected (qBittorrent was
  // down when Agos started, say), so ask /api/me again and keep only its
  // client block: the signed-in state stays as it is.
  const refreshClient = useCallback(() => {
    api<Me>('/api/me').then(
      (m) => setMe((cur) => (cur ? { ...cur, client: m.client } : cur)),
      () => {},
    )
  }, [])
  const info = useMemo(() => clientFrom(me?.client), [me?.client])
  const wrap = (children: ReactNode) => (
    <ClientProvider info={info} refresh={refreshClient}>
      {children}
    </ClientProvider>
  )

  if (failed) {
    return (
      <div className="auth">
        <div className="card" role="alert">
          <h1>Can&apos;t reach Agos</h1>
          <p className="hint">Check that it is running, then reload this page.</p>
        </div>
      </div>
    )
  }
  if (!me) return <ShellSkeleton />

  if (!me.user) {
    return wrap(
      <Switch>
        <Route path="/login">
          <Login
            setupNeeded={me.setupNeeded}
            onDone={(user) => {
              setMe({ ...me, setupNeeded: false, user })
              navigate(takeAddLink() ?? '/', { replace: true })
            }}
          />
        </Route>
        <Route>
          <ToLogin />
        </Route>
      </Switch>,
    )
  }

  return wrap(
    <LiveProvider store={store}>
      <ClientWatch />
      <Switch>
        <Route path="/login">
          <Redirect to="/" replace />
        </Route>
        <Route>
          <Routes user={me.user} />
        </Route>
      </Switch>
    </LiveProvider>,
  )
}

/**
 * Asks for the client's capabilities again when it starts answering after a silence.
 * The refusal banner's Retry also refetches after it succeeds; both are intended, and the second is harmless.
 */
function ClientWatch() {
  const refresh = useRefreshClient()
  const answering = useLiveValue((l) => l.loaded && l.rtOK)
  const silent = useLiveValue((l) => l.loaded && !l.rtOK)
  const was = useRef(false)
  useEffect(() => {
    if (silent) was.current = true
    else if (answering && was.current) {
      was.current = false
      refresh()
    }
  }, [answering, silent, refresh])
  return null
}

/** Signed out anywhere but the sign-in page: go there, remembering a magnet link that was on its way in. */
function ToLogin() {
  const [path] = useLocation()
  const search = useSearch()
  keepAddLink(path, search)
  return <Redirect to="/login" replace />
}
