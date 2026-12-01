import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { ClientProvider } from '../lib/client'
import { QBIT } from '../test/fakes'
import { newSpec, type Show } from '../lib/shows'
import { resetShows, showsLine } from '../lib/useShows'
import { seriousViolations } from '../test/axe'
import { Shows } from './Shows'

const fetchMock = vi.fn()
const reply = (body: unknown, status = 200) =>
  new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
const NOW = Math.floor(Date.now() / 1000)

const show = (id: number, o: Partial<Show> = {}): Show => ({
  id,
  name: `Show ${id}`,
  spec: { ...newSpec(), match: { mode: 'is', words: [`show`, `${id}`] } },
  enabled: true,
  source: '',
  text: `Get the best copy of every Show ${id} episode.`,
  usual: '',
  last: null,
  waiting: 0,
  grabs: 0,
  problem: '',
  titles: 1,
  ...o,
})
let list: Show[]
const calls = (method: string, url: string) =>
  fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))

beforeEach(() => {
  resetShows()
  vi.stubGlobal('fetch', fetchMock)
  list = [show(1), show(2, { enabled: false }), show(3)]
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    if (url === '/api/shows' && method === 'GET') return reply({ shows: list })
    if (url === '/api/shows/enabled') return reply(null, 204)
    if (/^\/api\/shows\/\d+$/.test(url) && method === 'PUT')
      return reply({
        ...list[0],
        enabled: JSON.parse(init?.body as string).enabled,
      })
    return reply({}, 404)
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(qbit = false) {
  const page = (
    <Router hook={memoryLocation({ path: '/following' }).hook}>
      <ToastProvider>
        <Shows />
      </ToastProvider>
    </Router>
  )
  return render(qbit ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
}
const names = () => screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)

describe('Shows', () => {
  it('shows skeleton cards, not a loading string, until the list arrives', async () => {
    mount()
    expect(screen.getByRole('status', { name: 'Loading what you follow' })).toBeTruthy()
    expect(screen.queryByText(/Loading…/)).toBeNull()
    await screen.findByText('Show 1')
  })

  it('draws each card: name as a link, the sentence, the tags', async () => {
    mount()
    expect((await screen.findByRole('link', { name: 'Show 1' })).getAttribute('href')).toBe('/following/1')
    expect(screen.getAllByText('Get the best copy of every Show 1 episode.')).toHaveLength(1)
    expect(screen.getAllByText('Best copy only').length).toBeGreaterThan(0)
    expect(screen.getAllByText('2160p or 1080p').length).toBeGreaterThan(0)
  })

  it('filters by Paused and Needs you', async () => {
    list = [show(1), show(2, { enabled: false }), show(3, { problem: 'The tracker refused it.' })]
    mount()
    await screen.findByText('Show 1')
    await userEvent.click(screen.getByRole('button', { name: 'Paused' }))
    expect(names()).toEqual(['Show 2'])
    await userEvent.click(screen.getByRole('button', { name: 'Needs you' }))
    expect(names()).toEqual(['Show 3'])
    await userEvent.click(screen.getByRole('button', { name: 'On' }))
    expect(names()).toEqual(['Show 1', 'Show 3'])
    expect(screen.getByRole('button', { name: 'On' }).getAttribute('aria-pressed')).toBe('true')
  })

  it('writes one status line, the first that applies', async () => {
    list = [
      show(1, { problem: 'Tracker said no.', titles: 0, waiting: 2 }),
      show(2, { titles: 0 }),
      show(3, { waiting: 2, last: { title: 'x', at: NOW } }),
      show(4, {
        last: { title: 'Show.4.S03E05.1080p.WEB', at: NOW - 2 * 86400 },
      }),
      show(5),
    ]
    mount()
    await screen.findByText('Tracker said no.')
    expect(screen.getByText(/Nothing on your feeds matches this name yet/)).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Edit' }).getAttribute('href')).toBe('/following/2')
    expect(screen.getByText('Waiting for a better copy of 2 releases')).toBeTruthy()
    expect(screen.getByText('Last: S03E05 · 2 d ago')).toBeTruthy()
    expect(screen.getByText('Nothing yet')).toBeTruthy()
  })

  it('says what a show usually comes in', async () => {
    list = [show(1, { usual: '2160p DV.HDR' })]
    mount()
    expect(await screen.findByText('Usually comes in 2160p DV.HDR')).toBeTruthy()
  })

  it('flips a switch at once and sends only the id and state', async () => {
    mount()
    await screen.findByText('Show 1')
    const sw = screen.getByRole('switch', {
      name: 'Show 1',
    }) as HTMLInputElement
    await userEvent.click(sw)
    expect(sw.checked).toBe(false)
    await waitFor(() => expect(calls('POST', '/api/shows/enabled')).toEqual([{ ids: [1], enabled: false }]))
    expect(calls('PUT', '/api/shows/1')).toHaveLength(0)
  })

  it('rolls the switch back with a toast when the server says no', async () => {
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/shows' && !init?.method) return reply({ shows: list })
      return reply({ error: 'No.' }, 400)
    })
    mount()
    await screen.findByText('Show 1')
    const sw = screen.getByRole('switch', {
      name: 'Show 1',
    }) as HTMLInputElement
    await userEvent.click(sw)
    await waitFor(() => expect(sw.checked).toBe(true))
    expect(screen.getByText(/Couldn't pause Show 1/)).toBeTruthy()
  })

  it('offers Turn all on only for paused ruTorrent follows, and asks first', async () => {
    list = [show(1, { source: 'rutorrent', enabled: false }), show(2, { source: 'rutorrent', enabled: false }), show(3, { enabled: false }), show(4)]
    mount()
    await screen.findByText('2 follows from ruTorrent are paused.')
    await userEvent.click(screen.getByRole('button', { name: 'Turn all on' }))
    const dlg = screen.getByRole('dialog', { name: 'Turn on 2 follows?' })
    expect(within(dlg).getByText("Switch off ruTorrent's own RSS filters first. With both on, each would grab its own copy.")).toBeTruthy()
    expect(calls('POST', '/api/shows/enabled')).toHaveLength(0)
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn 2 on' }))
    await waitFor(() => expect(calls('POST', '/api/shows/enabled')).toEqual([{ ids: [1, 2], enabled: true }]))
    await waitFor(() => expect(screen.queryByText(/from ruTorrent are paused/)).toBeNull())
  })

  it('has no banner when nothing from ruTorrent is paused', async () => {
    mount()
    await screen.findByText('Show 1')
    expect(screen.queryByText(/from ruTorrent are paused/)).toBeNull()
  })

  it('searches once there are more than eight shows', async () => {
    list = Array.from({ length: 9 }, (_, i) => show(i + 1, { name: i === 8 ? 'Slow Horses' : `Show ${i + 1}` }))
    mount()
    await screen.findByText('Show 1')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search follows' }), 'horses')
    expect(names()).toEqual(['Slow Horses'])
  })

  it('has no search for a short list', async () => {
    mount()
    await screen.findByText('Show 1')
    expect(screen.queryByRole('searchbox')).toBeNull()
  })

  it('invites the first follow, and the import', async () => {
    list = []
    mount()
    expect(await screen.findByText("You aren't following anything yet")).toBeTruthy()
    expect(screen.getByRole('link', { name: /Follow something/ }).getAttribute('href')).toBe('/following/new')
    expect(screen.getByRole('link', { name: 'Bring them over from ruTorrent' }).getAttribute('href')).toBe('/settings')
  })

  it('does not offer the ruTorrent import when the client cannot take it', async () => {
    list = []
    mount(true)
    expect(await screen.findByText("You aren't following anything yet")).toBeTruthy()
    expect(screen.queryByRole('link', { name: 'Bring them over from ruTorrent' })).toBeNull()
    expect(screen.getByRole('link', { name: /Follow something/ })).toBeTruthy()
  })

  it('has no serious accessibility violations', async () => {
    const { container } = mount()
    await screen.findByText('Show 1')
    expect(await seriousViolations(container)).toEqual([])
  })
})

describe('the header line', () => {
  it('counts the followed, those grabbed today and those that need you', () => {
    const line = showsLine([show(1, { last: { title: 'a', at: NOW } }), show(2, { problem: 'x' }), show(3, { last: { title: 'a', at: NOW - 3 * 86400 } })], NOW)
    expect(line).toBe('3 followed · 1 grabbed today · 1 needs you')
  })
})
