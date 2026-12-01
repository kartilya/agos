import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, json, setUnauthorizedHandler } from './lib/api'
import { resetBase } from './lib/base'
import { LiveStore } from './lib/live'
import { sendAdd } from './lib/upload'
import App from './App'
import { FakeEventSource, snapshot, torrent } from './test/fakes'
import { FakeXHR } from './test/xhr'

const fetchMock = vi.fn()

function useBase(v: string | null) {
  document.head.querySelector('meta[name="agos-base"]')?.remove()
  if (v !== null) {
    const m = document.createElement('meta')
    m.name = 'agos-base'
    m.content = v
    document.head.append(m)
  }
  resetBase()
}

beforeEach(() => {
  FakeEventSource.all = []
  FakeXHR.all = []
  vi.stubGlobal('EventSource', FakeEventSource)
  vi.stubGlobal('XMLHttpRequest', FakeXHR)
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockResolvedValue(new Response('{}', { headers: { 'Content-Type': 'application/json' } }))
})
afterEach(() => {
  useBase(null)
  setUnauthorizedHandler(null)
  vi.unstubAllGlobals()
  fetchMock.mockReset()
  window.history.replaceState(null, '', '/')
})

const bases: [string, string][] = [['', ''], ['/agos', '/agos'], ['/apps/agos', '/apps/agos']]

describe.each(bases)('with base %j', (b) => {
  beforeEach(() => useBase(b || null))

  it('api() asks under the base', async () => {
    await api('/api/me')
    await api('/api/actions', json('POST', {}))
    expect(fetchMock.mock.calls.map((c) => c[0])).toEqual([`${b}/api/me`, `${b}/api/actions`])
  })

  it('the event stream and its session probe go under the base', async () => {
    const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource })
    store.connect()
    expect(FakeEventSource.all[0].url).toBe(`${b}/api/events`)
    store.disconnect()
  })

  it('the session probe after a dropped stream asks under the base', async () => {
    fetchMock.mockResolvedValue(new Response('{"user":"tala"}', { headers: { 'Content-Type': 'application/json' } }))
    const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource })
    store.connect()
    FakeEventSource.all[0].fail()
    await waitFor(() => expect(fetchMock).toHaveBeenCalled(), { timeout: 5000 })
    expect(fetchMock.mock.calls[0][0]).toBe(`${b}/api/me`)
    store.disconnect()
  })

  it('the upload goes to the base', () => {
    void sendAdd(new FormData()).catch(() => {})
    expect(FakeXHR.all[0].url).toBe(`${b}/api/torrents`)
    expect(FakeXHR.all[0].method).toBe('POST')
  })

  it('signed out, any page goes to Sign in under the base', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ setupNeeded: false, user: null }), { headers: { 'Content-Type': 'application/json' } }))
    window.history.replaceState(null, '', `${b}/torrents`)
    render(<App />)
    expect(await screen.findByRole('heading', { name: 'Sign in' })).toBeTruthy()
    expect(window.location.pathname).toBe(`${b}/login`)
    expect(fetchMock.mock.calls[0][0]).toBe(`${b}/api/me`)
  })

  it('signed in, the rail links and the stream carry the base', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ setupNeeded: false, user: 'tala' }), { headers: { 'Content-Type': 'application/json' } }))
    window.history.replaceState(null, '', `${b}/`)
    render(<App />)
    await screen.findByRole('heading', { level: 1 })
    // The stream opens in an effect, which can land a tick after the heading.
    await waitFor(() => expect(FakeEventSource.all.length).toBeGreaterThan(0))
    expect(FakeEventSource.all[0].url).toBe(`${b}/api/events`)
    FakeEventSource.all[0].emit('snapshot', snapshot([torrent('aaa')]))
    const hrefs = [...document.querySelectorAll('a.nav')].map((a) => a.getAttribute('href'))
    expect(hrefs).toEqual(expect.arrayContaining([`${b}/torrents`, `${b}/activity`, `${b}/settings`]))
    expect(window.location.pathname).toBe(`${b}/`)
  })

  it('a deep link opens that screen, not Home', async () => {
    fetchMock.mockResolvedValue(new Response(JSON.stringify({ setupNeeded: false, user: 'tala' }), { headers: { 'Content-Type': 'application/json' } }))
    window.history.replaceState(null, '', `${b}/activity`)
    render(<App />)
    expect(await screen.findByRole('heading', { level: 1, name: 'Activity' })).toBeTruthy()
    expect(window.location.pathname).toBe(`${b}/activity`)
  })
})
