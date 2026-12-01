import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Feed, FeedItem } from '../lib/shows'
import { seriousViolations } from '../test/axe'
import { FeedBrowse } from './FeedBrowse'
import { Modal } from './Modal'

const fetchMock = vi.fn()
const NOW = Math.floor(Date.now() / 1000)
const feed: Feed = { id: 4, name: 'Main', url: 'https://feed.example/…', label: 'TV', every: 300, enabled: true, checked: NOW, ok: NOW, error: '', items: 3 }
let items: FeedItem[]
let total: number
let listFails = false
const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const asked = () => fetchMock.mock.calls.map((c) => `${c[1]?.method ?? 'GET'} ${c[0]}`)

beforeEach(() => {
  listFails = false
  items = [
    { id: 31, title: 'Severance.S03E07.2160p.WEB-DL-GRP', at: NOW - 120, taken: false },
    { id: 30, title: 'Severance.S03E06.2160p.WEB-DL-GRP', at: NOW - 7200, taken: true },
    { id: 29, title: 'Dead.Link.S01E01.1080p.WEB-GRP', at: NOW - 86400 * 2, taken: false },
  ]
  total = 3
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const m = /^\/api\/feeds\/4\/items(?:\?q=(.*))?$/.exec(url)
    if (m && method === 'GET') {
      if (listFails) return reply({ error: 'Something went wrong.' }, 500)
      const q = decodeURIComponent(m[1] ?? '').toLowerCase()
      const hit = items.filter((i) => i.title.toLowerCase().includes(q))
      return reply({ items: hit, total: q ? hit.length : total })
    }
    if (url === '/api/feed-items/31/grab' && method === 'POST') return reply({ outcome: 'added', hash: 'ABC123', name: 'Severance' })
    if (url === '/api/feed-items/30/grab' && method === 'POST') return reply({ outcome: 'already_here', hash: 'DEF456', name: 'Severance' })
    if (url === '/api/feed-items/29/grab' && method === 'POST') return reply({ error: "Couldn't download the link" }, 422)
    return reply({}, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

const mount = (onClose = () => {}) =>
  render(
    <Modal title={`What "${feed.name}" lists`} className="browse" onClose={onClose}>
      <FeedBrowse feed={feed} />
    </Modal>,
  )
const row = (title: string) => screen.getByText(title).closest('li')!

describe('FeedBrowse', () => {
  it('lists what the feed shows, newest first, and says which were taken before', async () => {
    const { container } = mount()
    expect(screen.getByRole('status', { name: 'Loading what the feed lists' })).toBeTruthy()
    await screen.findByText('Severance.S03E07.2160p.WEB-DL-GRP')
    const rows = screen.getAllByRole('listitem')
    expect(rows.map((r) => r.querySelector('.fb-title')!.textContent)).toEqual(items.map((i) => i.title))
    expect(within(rows[0]).getByText('2 min ago')).toBeTruthy()
    expect(within(rows[0]).getByRole('button', { name: 'Get: Severance.S03E07.2160p.WEB-DL-GRP' })).toBeTruthy()
    expect(within(rows[1]).getByText('Taken before')).toBeTruthy()
    expect(within(rows[1]).getByRole('button', { name: 'Get again: Severance.S03E06.2160p.WEB-DL-GRP' })).toBeTruthy()
    expect(screen.getByText('3 listed, newest first')).toBeTruthy()
    expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Find in this feed' }))
    expect(await seriousViolations(container)).toEqual([])
  })

  it('says how many more the feed holds than it shows', async () => {
    total = 2436
    mount()
    expect(await screen.findByText('The newest 3 of 2,436 listed')).toBeTruthy()
  })

  it('searches after a pause in typing, and offers the whole list back when nothing matches', async () => {
    mount()
    await screen.findByText('Dead.Link.S01E01.1080p.WEB-GRP')
    const box = screen.getByRole('searchbox', { name: 'Find in this feed' })
    await userEvent.type(box, 'severance s03e07')
    await waitFor(() => expect(asked()).toContain('GET /api/feeds/4/items?q=severance%20s03e07'))
    // One request for the finished words, not one per letter.
    expect(asked().filter((c) => c.includes('?q=')).length).toBeLessThan(4)
    await userEvent.clear(box)
    await userEvent.type(box, 'nothing like this')
    expect(await screen.findByText('Nothing this feed lists matches "nothing like this".')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Show everything' }))
    expect(await screen.findByText('Dead.Link.S01E01.1080p.WEB-GRP')).toBeTruthy()
    expect((box as HTMLInputElement).value).toBe('')
  })

  it('gets an item, then links to the torrent', async () => {
    mount()
    await screen.findByText('Severance.S03E07.2160p.WEB-DL-GRP')
    await userEvent.click(screen.getByRole('button', { name: 'Get: Severance.S03E07.2160p.WEB-DL-GRP' }))
    const link = await within(row('Severance.S03E07.2160p.WEB-DL-GRP')).findByRole('link', { name: 'Added. Open it' })
    expect(link.getAttribute('href')).toBe('/torrents/ABC123')
    expect(asked().filter((c) => c === 'POST /api/feed-items/31/grab')).toHaveLength(1)
    expect(screen.getAllByRole('status').some((s) => s.textContent === 'Added: Severance.S03E07.2160p.WEB-DL-GRP')).toBe(true)

    await userEvent.click(screen.getByRole('button', { name: 'Get again: Severance.S03E06.2160p.WEB-DL-GRP' }))
    expect(await within(row('Severance.S03E06.2160p.WEB-DL-GRP')).findByRole('link', { name: 'Already here. Open it' })).toBeTruthy()
  })

  it('says why an item could not be loaded and keeps its button', async () => {
    mount()
    await screen.findByText('Dead.Link.S01E01.1080p.WEB-GRP')
    await userEvent.click(screen.getByRole('button', { name: 'Get: Dead.Link.S01E01.1080p.WEB-GRP' }))
    const r = row('Dead.Link.S01E01.1080p.WEB-GRP')
    expect(await within(r).findByText("Couldn't download the link")).toBeTruthy()
    expect(within(r).getByRole('button', { name: 'Get: Dead.Link.S01E01.1080p.WEB-GRP' })).toBeTruthy()
  })

  it('offers another try when the list cannot be read, and Done closes the dialog', async () => {
    listFails = true
    const onClose = vi.fn()
    mount(onClose)
    expect((await screen.findByRole('alert')).textContent).toContain("Couldn't read this feed's list. Something went wrong.")
    listFails = false
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Severance.S03E07.2160p.WEB-DL-GRP')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(onClose).toHaveBeenCalled()
  })
})
