import { render, screen, waitFor } from '@testing-library/react'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LiveProvider, LiveStore } from '../lib/live'
import { resetShows } from '../lib/useShows'
import { FakeEventSource } from '../test/fakes'
import { Routes } from './routes'

const fetchMock = vi.fn()
let store: LiveStore

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

beforeEach(() => {
  FakeEventSource.all = []
  resetShows()
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async (url: string) => {
    if (url === '/api/shows') return reply({ shows: [] })
    if (url === '/api/feeds') return reply({ feeds: [] })
    if (url.startsWith('/api/shows/titles')) return reply({ titles: [] })
    return reply({})
  })
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(path: string) {
  const location = memoryLocation({ path, record: true })
  render(
    <Router hook={location.hook} searchHook={location.searchHook}>
      <LiveProvider store={store}>
        <Routes />
      </LiveProvider>
    </Router>,
  )
  return location
}

describe('the old Shows addresses', () => {
  // Replaced, not pushed: Back from the new address must not land on the old one and bounce forward again.
  it.each([
    ['/shows', '/following'],
    ['/shows/new', '/following/new'],
    ['/shows/7', '/following/7'],
  ])('%s goes to %s, replacing the entry', async (from, to) => {
    const location = mount(from)
    await waitFor(() => expect(location.history).toEqual([to]))
  })

  it('/following shows the section, headed Following', async () => {
    mount('/following')
    expect(await screen.findByRole('heading', { level: 1, name: 'Following' })).toBeTruthy()
    expect(await screen.findByText("You aren't following anything yet")).toBeTruthy()
  })
})

describe('/add', () => {
  const magnet = 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=A+name'

  it('opens Add torrents with the magnet in its field, over the list', async () => {
    const location = mount(`/add?magnet=${encodeURIComponent(magnet)}`)
    const field = (await screen.findByLabelText('Links and magnets')) as HTMLTextAreaElement
    expect(field.value).toBe(magnet)
    // Replaced: Back must not land on /add and open the dialog a second time.
    expect(location.history).toEqual(['/torrents'])
    // Nothing was sent: the person still has to press Add.
    expect(fetchMock.mock.calls.some(([, init]) => (init as RequestInit | undefined)?.method === 'POST')).toBe(false)
  })

  it('opens an empty dialog when the address carries no magnet', async () => {
    mount('/add?magnet=https%3A%2F%2Fexample.org%2Fx')
    const field = (await screen.findByLabelText('Links and magnets')) as HTMLTextAreaElement
    expect(field.value).toBe('')
  })
})
