import { act, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { FakeEventSource, snapshot } from './test/fakes'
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

const qbit = (torrentFile: boolean) => ({ kind: 'qbittorrent', name: 'qBittorrent', can: { mover: false, unstick: false, rutorrentImport: false, disks: false, trackerToggle: false, torrentFile, comment: false } })

it('names the client the server reports, before and after sign-in', async () => {
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ setupNeeded: false, user: 'tala', client: qbit(false) }), { headers: { 'Content-Type': 'application/json' } }))
  render(<App />)
  await waitFor(() => expect(FakeEventSource.all).toHaveLength(1))
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([], { rtOK: false, lastOKAt: 0 })))
  expect(await screen.findByText("qBittorrent hasn't answered yet.")).toBeTruthy()
})

it('asks /api/me again when the client starts answering after a silence, since what it can do may have changed', async () => {
  let asked = 0
  fetchMock.mockImplementation(async (url: string) => {
    if (url !== '/api/me') return new Response('{}', { status: 404, headers: { 'Content-Type': 'application/json' } })
    asked += 1
    return new Response(JSON.stringify({ setupNeeded: false, user: 'tala', client: qbit(asked > 1) }), { headers: { 'Content-Type': 'application/json' } })
  })
  render(<App />)
  await waitFor(() => expect(FakeEventSource.all).toHaveLength(1))
  const es = FakeEventSource.all[0]
  act(() => es.emit('snapshot', snapshot([], { rtOK: false, lastOKAt: 0 })))
  expect(asked).toBe(1)
  act(() => es.emit('snapshot', snapshot([], { rtOK: true, lastOKAt: 5 })))
  await waitFor(() => expect(asked).toBe(2))
  // Answering all along asks for nothing more.
  act(() => es.emit('snapshot', snapshot([], { rtOK: true, lastOKAt: 6 })))
  expect(asked).toBe(2)
})
