import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import type { GrabRow } from '../lib/shows'
import { ShowGrabs } from './ShowGrabs'

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const now = Math.floor(Date.now() / 1000)
const grab = (id: number, over: Partial<GrabRow> = {}): GrabRow => ({
  id,
  name: `Severance S01E${String(id).padStart(2, '0')}`,
  title: `Severance.S01E${String(id).padStart(2, '0')}.1080p.WEB.h264-GRP`,
  at: now - id * 3600,
  state: 'grabbed',
  reason: '',
  source: 'agos',
  hash: '',
  ...over,
})
const fetchMock = vi.fn()
let pages: Record<number, unknown>
let fail = false

beforeEach(() => {
  fail = false
  pages = {
    1: { total: 12, page: 1, pages: 2, per: 10, grabs: [grab(1, { hash: 'ABC' }), grab(2, { state: 'failed', reason: "The torrent link didn't answer." })] },
    2: { total: 12, page: 2, pages: 2, per: 10, grabs: [grab(11, { source: 'rutorrent', title: '' })] },
  }
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async (url: string) => (fail ? reply({ error: 'x' }, 500) : reply(pages[Number(new URL(url, 'http://x').searchParams.get('page'))])))
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

const mount = () =>
  render(
    <Router hook={memoryLocation({ path: '/following/4' }).hook}>
      <ShowGrabs id={4} />
    </Router>,
  )

it('lists what the follow grabbed, links a torrent still in rtorrent and says why one failed', async () => {
  mount()
  const list = await screen.findByRole('list', { name: 'What it grabbed' })
  const rows = within(list).getAllByRole('listitem')
  expect(rows).toHaveLength(2)
  expect(within(rows[0]).getByRole('link', { name: 'Severance S01E01' }).getAttribute('href')).toBe('/torrents/ABC')
  expect(within(rows[1]).queryByRole('link')).toBeNull()
  expect(within(rows[1]).getByText('Failed')).toBeTruthy()
  expect(within(rows[1]).getByText("The torrent link didn't answer.")).toBeTruthy()
  expect(screen.getByText('12 in all')).toBeTruthy()
  expect(fetchMock.mock.calls[0][0]).toBe('/api/shows/4/grabs?page=1')
})

it('turns the page, marks imported history and moves focus to the heading', async () => {
  const user = userEvent.setup()
  mount()
  await screen.findByText('Page 1 of 2')
  expect((screen.getByRole('button', { name: 'Newer' }) as HTMLButtonElement).disabled).toBe(true)
  await user.click(screen.getByRole('button', { name: 'Older' }))
  await screen.findByText('Page 2 of 2')
  expect(screen.getByText(/ruTorrent/)).toBeTruthy()
  expect((screen.getByRole('button', { name: 'Older' }) as HTMLButtonElement).disabled).toBe(true)
  expect(document.activeElement).toBe(screen.getByRole('heading', { name: 'What it grabbed' }))
})

it('says so when nothing was grabbed yet, with no pager', async () => {
  pages[1] = { total: 0, page: 1, pages: 1, per: 10, grabs: [] }
  mount()
  expect(await screen.findByText(/Nothing yet/)).toBeTruthy()
  expect(screen.queryByRole('navigation')).toBeNull()
})

it('offers to try again when the list cannot be loaded', async () => {
  const user = userEvent.setup()
  fail = true
  mount()
  expect((await screen.findByRole('alert')).textContent).toContain("Couldn't load what it grabbed.")
  fail = false
  await user.click(screen.getByRole('button', { name: 'Try again' }))
  expect(await screen.findByText('12 in all')).toBeTruthy()
})
