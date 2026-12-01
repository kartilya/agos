import { useCallback, useEffect, useMemo, useState } from 'react'
import { Redirect, Route, Router, Switch, useLocation, useSearch } from 'wouter'
import { base } from './lib/base'
import { keepAddLink, takeAddLink } from './lib/install'
import { aroundNav } from './lib/transition'
import { Routes } from './app/routes'
import { api, setUnauthorizedHandler } from './lib/api'
import { LiveProvider, LiveStore } from './lib/live'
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
    return (
      <Switch>
        <Route path="/login">
          <Login
            setupNeeded={me.setupNeeded}
            onDone={(user) => {
              setMe({ setupNeeded: false, user })
              navigate(takeAddLink() ?? '/', { replace: true })
            }}
          />
        </Route>
        <Route>
          <ToLogin />
        </Route>
      </Switch>
    )
  }

  return (
    <LiveProvider store={store}>
      <Switch>
        <Route path="/login">
          <Redirect to="/" replace />
        </Route>
        <Route>
          <Routes user={me.user} />
        </Route>
      </Switch>
    </LiveProvider>
  )
}

/** Signed out anywhere but the sign-in page: go there, remembering a magnet link that was on its way in. */
function ToLogin() {
  const [path] = useLocation()
  const search = useSearch()
  keepAddLink(path, search)
  return <Redirect to="/login" replace />
}
