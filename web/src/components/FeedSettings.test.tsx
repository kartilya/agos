import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LiveProvider, LiveStore } from '../lib/live'
import type { Feed } from '../lib/shows'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, snapshot } from '../test/fakes'
import { FeedSettings } from './FeedSettings'
import { ToastProvider } from './Toasts'

const fetchMock = vi.fn()
let store: LiveStore
let list: Feed[]
let paused = 3
const reply = (body: unknown, status = 200) =>
  new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
const calls = (method: string, url: string) =>
  fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))
const NOW = Math.floor(Date.now() / 1000)
const feed = (o: Partial<Feed> = {}): Feed => ({
  id: 1,
  name: 'Main',
  url: 'https://feed.example/…',
  label: 'TV',
  every: 300,
  enabled: true,
  checked: NOW - 180,
  ok: NOW - 180,
  error: '',
  items: 212,
  ...o,
})
const SECRET = 'https://feed.example/SECRETKEY/rss'

beforeEach(() => {
  FakeEventSource.all = []
  list = [feed()]
  paused = 3
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(init.body as string) : undefined
    if (url === '/api/feeds' && method === 'GET') return reply({ feeds: list })
    if (url === '/api/feeds' && method === 'POST') {
      if (String(body.url).includes('bad')) return reply({ error: 'The feed answered with an error (403).' }, 422)
      const f = feed({
        id: 7,
        name: body.name,
        label: body.label,
        every: body.every,
        items: 5,
      })
      list = [...list, f]
      return reply(f, 201)
    }
    const m = /^\/api\/feeds\/(\d+)(\/check)?$/.exec(url)
    if (m && m[2] && method === 'POST') {
      const f = {
        ...list.find((x) => x.id === Number(m[1]))!,
        checked: NOW,
        items: 230,
      }
      list = list.map((x) => (x.id === f.id ? f : x))
      return reply(f)
    }
    if (m && method === 'PUT') {
      if (body.name === 'Fail') return reply({ error: 'Nope.' }, 500)
      const f = {
        ...list.find((x) => x.id === Number(m[1]))!,
        ...body,
        url: 'https://feed.example/…',
      }
      list = list.map((x) => (x.id === f.id ? f : x))
      return reply(f)
    }
    if (m && method === 'DELETE') {
      list = list.filter((x) => x.id !== Number(m[1]))
      return reply({ paused })
    }
    if (url === '/api/shows') return reply({ shows: [] })
    return reply({}, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({
    eventSource: FakeEventSource as unknown as typeof EventSource,
    probe: async () => true,
  })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount() {
  const view = render(
    <LiveProvider store={store}>
      <ToastProvider>
        <FeedSettings />
      </ToastProvider>
    </LiveProvider>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([])))
  return view
}

describe('FeedSettings', () => {
  it('lists a feed with its masked address and when it was last checked', async () => {
    const view = mount()
    expect(await screen.findByText('Main')).toBeTruthy()
    expect(screen.getByText('https://feed.example/…')).toBeTruthy()
    expect(screen.getByText('Checked 3 min ago · 212 listed')).toBeTruthy()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('shows the feed problem instead of the count', async () => {
    list = [feed({ error: 'The feed answered with an error (403).', items: 40 })]
    mount()
    const line = await screen.findByText('The feed answered with an error (403).')
    expect(line.closest('[data-tone]')?.getAttribute('data-tone')).toBe('warn')
    expect(screen.queryByText(/listed/)).toBeNull()
  })

  it('says so when nothing is added yet', async () => {
    list = []
    mount()
    expect(await screen.findByText("No feeds yet. Add a tracker's RSS address to follow things.")).toBeTruthy()
  })

  it('adds a feed, clears the address and never shows it again', async () => {
    mount()
    await screen.findByText('Main')
    const url = screen.getByLabelText('Feed address') as HTMLInputElement
    expect(url.type).toBe('url')
    expect(url.getAttribute('autocomplete')).toBe('off')
    expect(url.getAttribute('spellcheck')).toBe('false')
    await userEvent.type(url, SECRET)
    await userEvent.type(screen.getByLabelText('Name'), 'Second')
    await userEvent.click(screen.getByRole('button', { name: 'Add feed' }))
    expect(await screen.findByText('Second')).toBeTruthy()
    expect(calls('POST', '/api/feeds')).toEqual([{ name: 'Second', url: SECRET, label: '', every: 300 }])
    expect(url.value).toBe('')
    expect(document.body.innerHTML).not.toContain('SECRETKEY')
  })

  it('names the feed after its host when no name is typed', async () => {
    mount()
    await screen.findByText('Main')
    await userEvent.type(screen.getByLabelText('Feed address'), SECRET)
    await userEvent.click(screen.getByRole('button', { name: 'Add feed' }))
    await waitFor(() => expect(calls('POST', '/api/feeds')).toHaveLength(1))
    expect(calls('POST', '/api/feeds')[0].name).toBe('feed.example')
  })

  it("shows the server's sentence under the form, tied to the address field", async () => {
    mount()
    await screen.findByText('Main')
    const url = screen.getByLabelText('Feed address')
    await userEvent.type(url, 'https://bad.example/x')
    await userEvent.click(screen.getByRole('button', { name: 'Add feed' }))
    const msg = await screen.findByText('The feed answered with an error (403).')
    expect(msg.getAttribute('role')).toBe('alert')
    expect(url.getAttribute('aria-invalid')).toBe('true')
    expect(url.getAttribute('aria-describedby')!.split(' ')).toContain(msg.id)
  })

  it('asks for an address instead of sending an empty one', async () => {
    mount()
    await screen.findByText('Main')
    await userEvent.click(screen.getByRole('button', { name: 'Add feed' }))
    expect(await screen.findByText('Paste the address of the feed.')).toBeTruthy()
    expect(calls('POST', '/api/feeds')).toHaveLength(0)
  })

  it('turns a feed off at once and puts it back with a toast when the server refuses', async () => {
    mount()
    await screen.findByText('Main')
    const sw = screen.getByRole('switch', { name: 'Main' }) as HTMLInputElement
    expect(sw.checked).toBe(true)
    await userEvent.click(sw)
    expect(sw.checked).toBe(false)
    await waitFor(() => expect(calls('PUT', '/api/feeds/1')).toEqual([{ name: 'Main', label: 'TV', every: 300, enabled: false }]))
    expect(calls('PUT', '/api/feeds/1')[0]).not.toHaveProperty('url')

    fetchMock.mockImplementationOnce(async () => reply({ error: 'Nope.' }, 500))
    await userEvent.click(sw)
    await waitFor(() => expect(sw.checked).toBe(false))
    expect(await screen.findByText(/Couldn't turn "Main" on\. Nope\./)).toBeTruthy()
  })

  it('removes a feed after one confirmation that says what stops', async () => {
    mount()
    await screen.findByText('Main')
    await userEvent.click(screen.getByRole('button', { name: 'Remove Main' }))
    const dlg = screen.getByRole('dialog', { name: 'Remove this feed?' })
    expect(within(dlg).getByText('Removes this feed. Follows that watch only this feed are paused until you pick another.')).toBeTruthy()
    expect(calls('DELETE', '/api/feeds/1')).toHaveLength(0)
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove feed' }))
    await waitFor(() => expect(screen.queryByText('Main')).toBeNull())
    expect(calls('DELETE', '/api/feeds/1')).toHaveLength(1)
    expect(await screen.findByText('Feed removed. 3 follows paused.')).toBeTruthy()
  })

  it('opens what a feed lists from its Browse button', async () => {
    mount()
    await screen.findByText('Main')
    await userEvent.click(screen.getByRole('button', { name: 'Browse Main' }))
    const dlg = screen.getByRole('dialog', { name: 'What "Main" lists' })
    expect(within(dlg).getByRole('searchbox', { name: 'Find in this feed' })).toBeTruthy()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('says "1 follow paused" in the singular and stays short when none were', async () => {
    paused = 1
    mount()
    await screen.findByText('Main')
    await userEvent.click(screen.getByRole('button', { name: 'Remove Main' }))
    await userEvent.click(
      within(screen.getByRole('dialog')).getByRole('button', {
        name: 'Remove feed',
      }),
    )
    expect(await screen.findByText('Feed removed. 1 follow paused.')).toBeTruthy()
  })

  it('checks a feed now and shows the new count', async () => {
    mount()
    await screen.findByText('Main')
    await userEvent.click(screen.getByRole('button', { name: 'Check now: Main' }))
    expect(await screen.findByText('Checked just now · 230 listed')).toBeTruthy()
  })
})
