import { useId, useState, type FormEvent } from 'react'
import { api, ApiError, json } from '../lib/api'
import { Icon } from '../app/icons'

/** Sign in, or on a first visit create the one account. onDone gets the user's name. */
export function Login({ setupNeeded, onDone }: { setupNeeded: boolean; onDone: (user: string) => void }) {
  const ids = { name: useId(), password: useId(), error: useId() }
  const [name, setName] = useState('')
  const [password, setPassword] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(e: FormEvent) {
    e.preventDefault()
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const res = await api<{ user: string }>(setupNeeded ? '/api/setup' : '/api/login', json('POST', { name, password }))
      onDone(res.user)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Something went wrong.')
      setBusy(false)
    }
  }

  return (
    <div className="auth">
      <div className="card">
        <div className="logo" aria-hidden="true">
          <Icon name="down" />
        </div>
        <h1>{setupNeeded ? 'Create your account' : 'Sign in'}</h1>
        <p className="hint">
          {setupNeeded
            ? 'This is the first visit, so there is no account yet. Use at least 10 characters for the password.'
            : 'Agos'}
        </p>
        <form onSubmit={submit}>
          <div className="field">
            <label htmlFor={ids.name}>Name</label>
            <input
              id={ids.name}
              name="username"
              autoComplete="username"
              autoCapitalize="none"
              spellCheck={false}
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              aria-invalid={error ? true : undefined}
            />
          </div>
          <div className="field">
            <label htmlFor={ids.password}>Password</label>
            <input
              id={ids.password}
              name={setupNeeded ? 'new-password' : 'password'}
              type="password"
              autoComplete={setupNeeded ? 'new-password' : 'current-password'}
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              aria-invalid={error ? true : undefined}
              aria-describedby={error ? ids.error : undefined}
            />
          </div>
          {error && (
            <p className="error" id={ids.error} role="alert">
              {error}
            </p>
          )}
          <button type="submit" className="btn" disabled={busy}>
            {busy ? (setupNeeded ? 'Creating account…' : 'Signing in…') : setupNeeded ? 'Create account' : 'Sign in'}
          </button>
        </form>
      </div>
    </div>
  )
}
