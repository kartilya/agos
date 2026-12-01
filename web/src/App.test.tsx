import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { FakeEventSource } from './test/fakes'
import App from './App'

const fetchMock = vi.fn()
beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('EventSource', FakeEventSource)
  vi.stubGlobal('fetch', fetchMock)
  window.history.replaceState(null, '', '/')
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})
const me = (m: { setupNeeded: boolean; user: string | null }) =>
  fetchMock.mockResolvedValue(new Response(JSON.stringify(m), { headers: { 'Content-Type': 'application/json' } }))

it('first visit shows account creation', async () => {
  me({ setupNeeded: true, user: null })
  render(<App />)
  expect(await screen.findByRole('heading', { name: 'Create your account' })).toBeTruthy()
  expect(window.location.pathname).toBe('/login')
  expect(FakeEventSource.all).toHaveLength(0) // no stream before sign-in
})

it('signed out sends any page to Sign in', async () => {
  me({ setupNeeded: false, user: null })
  window.history.replaceState(null, '', '/torrents')
  render(<App />)
  expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeTruthy()
})

it('signed in shows the shell and opens the live stream', async () => {
  me({ setupNeeded: false, user: 'tala' })
  render(<App />)
  expect(await screen.findByRole('heading', { level: 1, name: /^Good (morning|afternoon|evening), tala$/ })).toBeTruthy()
  // The stream opens in an effect, which can run a tick after the heading is on screen.
  await waitFor(() => expect(FakeEventSource.all).toHaveLength(1))
})

it('a signed-in visit to /login goes home', async () => {
  me({ setupNeeded: false, user: 'tala' })
  window.history.replaceState(null, '', '/login')
  render(<App />)
  expect(await screen.findByRole('heading', { level: 1, name: /^Good (morning|afternoon|evening), tala$/ })).toBeTruthy()
  expect(window.location.pathname).toBe('/')
})

it('shows the shape of the shell, not a blank page, while it finds out who is signed in', async () => {
  fetchMock.mockReturnValue(new Promise(() => {})) // /api/me never answers
  render(<App />)
  expect(screen.getByRole('status', { name: 'Loading Agos' })).toBeTruthy()
  expect(document.querySelector('.rail')).toBeTruthy()
})
