import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { LiveProvider, LiveStore } from '../lib/live'
import type { ActivityRow } from '../lib/types'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, snapshot, torrent } from '../test/fakes'
import { Activity } from './Activity'

const fetchMock = vi.fn()
let store: LiveStore
const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const A = 'a'.repeat(40)
const B = 'b'.repeat(40)
const row = (id: number, o: Partial<ActivityRow> = {}): ActivityRow => ({ id, at: Math.floor(Date.now() / 1000) - id * 60, kind: 'finished', hash: A, name: `Show ${id}`, detail: '1073741824', ...o })
const urls = () => fetchMock.mock.calls.map((c) => String(c[0]))

beforeEach(() => {
  // jsdom has no layout: give every row a height, so the list can tell which rows are near the screen
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(60)
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  fetchMock.mockReset()
})

function mount(path = '/activity', torrents = [torrent(A)]) {
  const loc = memoryLocation({ path, record: true })
  const view = render(
    <Router hook={loc.hook} searchHook={loc.searchHook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Activity />
        </ToastProvider>
      </LiveProvider>
    </Router>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot(torrents)))
  return { view, loc }
}

describe('Activity', () => {
  it('lists the newest first, one sentence each, and links to a torrent that is still there', async () => {
    fetchMock.mockResolvedValue(reply({ items: [row(3), row(2, { hash: B, name: 'Gone Show', kind: 'removed', detail: 'files kept' }), row(1, { kind: 'move_failed', detail: 'The folder is full.' })], next: 0 }))
    const { view } = mount()
    await screen.findByText('Show 3')
    expect(urls()[0]).toBe('/api/activity?limit=100')
    expect(screen.getByRole('link', { name: 'Show 3' }).getAttribute('href')).toBe(`/torrents/${A}`)
    // a torrent that is gone is not a link, and says so
    expect(screen.queryByRole('link', { name: 'Gone Show' })).toBeNull()
    const gone = screen.getByText('Gone Show').closest('li')!
    expect(within(gone).getByText('Removed')).toBeTruthy()
    // the raw detail is never the main line; a move's reason is the second line
    const failed = screen.getByText('Show 1').closest('li')!
    expect(failed.textContent).toContain("couldn't be moved")
    expect(within(failed).getByText('The folder is full.')).toBeTruthy()
    expect(screen.getByText(/That is everything Agos has recorded: 3 entries/)).toBeTruthy()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('maps a chip to kinds, puts it in the address, and starts over', async () => {
    fetchMock.mockResolvedValue(reply({ items: [row(1)], next: 0 }))
    const { loc } = mount()
    await screen.findByText('Show 1')
    await userEvent.click(screen.getByRole('button', { name: 'Problems' }))
    await waitFor(() => expect(urls().at(-1)).toBe('/api/activity?limit=100&kinds=move_failed%2Cgrab_failed%2Cerror%2Crtorrent_down%2Crtorrent_up'))
    expect(loc.history?.at(-1)).toBe('/activity?show=problems')
    expect(screen.getByRole('button', { name: 'Problems' }).getAttribute('aria-pressed')).toBe('true')
  })

  it('starts on the filter the address names', async () => {
    fetchMock.mockResolvedValue(reply({ items: [], next: 0 }))
    mount('/activity?show=finished')
    await screen.findByText('Nothing here')
    expect(urls()[0]).toBe('/api/activity?limit=100&kinds=finished')
    expect(screen.getByRole('button', { name: 'Finished' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole('button', { name: 'Show everything' })).toBeTruthy()
  })

  it('says so when the log is empty', async () => {
    fetchMock.mockResolvedValue(reply({ items: null, next: 0 }))
    const { view } = mount()
    await screen.findByText('Nothing has happened yet')
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('offers a retry when the first page fails, and shows the rows after it works', async () => {
    fetchMock.mockResolvedValueOnce(reply({ error: 'Something went wrong.' }, 500))
    const { view } = mount()
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('Something went wrong.')
    expect(await seriousViolations(view.container)).toEqual([])
    fetchMock.mockResolvedValue(reply({ items: [row(1)], next: 0 }))
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    await screen.findByText('Show 1')
  })

  it('loads the next page near the end, keeps what is loaded when that fails, and ends by saying so', async () => {
    const first = Array.from({ length: 25 }, (_, i) => row(500 - i))
    fetchMock.mockResolvedValueOnce(reply({ items: first, next: 476 }))
    fetchMock.mockResolvedValueOnce(reply({ error: 'The disk is busy.' }, 500))
    mount()
    await screen.findByText('Show 500')
    await waitFor(() => expect(urls()).toContain('/api/activity?limit=100&before=476'))
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('The disk is busy. What is loaded is still here.')
    expect(screen.getByText('Show 500')).toBeTruthy()
    // only the rows near the screen are drawn, not all 25
    expect(document.querySelectorAll('.act-row').length).toBeLessThan(25)
    fetchMock.mockResolvedValueOnce(reply({ items: [row(475)], next: 0 }))
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(screen.getByText(/That is everything Agos has recorded: 26 entries/)).toBeTruthy())
  })

  it('keeps new entries waiting once the person has scrolled down, and shows them on request', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [row(5), row(4)], next: 0 }))
      mount()
      await screen.findByText('Show 5')
      // scrolled away from the top: the list is above the screen
      vi.spyOn(HTMLOListElement.prototype, 'getBoundingClientRect').mockReturnValue({ top: -900, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: -900, toJSON() {} })
      fetchMock.mockResolvedValue(reply({ items: [row(7), row(6), row(5), row(4)], next: 0 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      const more = await screen.findByRole('button', { name: /2 new/ })
      expect(screen.queryByText('Show 7')).toBeNull() // the list did not move
      await userEvent.click(more)
      await screen.findByText('Show 7')
      expect(screen.queryByRole('button', { name: /new/ })).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('puts new entries at the top at once when the person is reading the top', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [row(5)], next: 0 }))
      mount()
      await screen.findByText('Show 5')
      fetchMock.mockResolvedValue(reply({ items: [row(6), row(5)], next: 0 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      await screen.findByText('Show 6')
      expect(screen.queryByRole('button', { name: /new/ })).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('an empty log shows a new entry live, without a reload', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [], next: 0 }))
      mount()
      await screen.findByText(/Nothing has happened yet|nothing/i)
      fetchMock.mockResolvedValue(reply({ items: [row(1)], next: 0 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      await screen.findByText('Show 1')
    } finally {
      vi.useRealTimers()
    }
  })

  it('a filter with no rows yet shows its first one live', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [], next: 0 }))
      mount('/activity?show=problems')
      await waitFor(() => expect(urls().length).toBe(1))
      fetchMock.mockResolvedValue(reply({ items: [row(2, { kind: 'rtorrent_up', name: '', detail: '' })], next: 0 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      await screen.findByText(/rtorrent/i)
    } finally {
      vi.useRealTimers()
    }
  })

  it('a whole page of new entries goes to the "N new" bar when scrolled down, not over the list', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [row(500), row(499)], next: 0 }))
      mount()
      await screen.findByText('Show 500')
      vi.spyOn(HTMLOListElement.prototype, 'getBoundingClientRect').mockReturnValue({ top: -900, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: -900, toJSON() {} })
      const page = Array.from({ length: 100 }, (_, k) => row(700 - k)) // ids 700..601: a full page, newer than anything held
      fetchMock.mockResolvedValue(reply({ items: page, next: 600 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      const more = await screen.findByRole('button', { name: /100 new/ })
      expect(screen.getByText('Show 500')).toBeTruthy() // the list did not change under the person
      expect(screen.queryByText('Show 700')).toBeNull()
      vi.mocked(HTMLOListElement.prototype.getBoundingClientRect).mockRestore() // back at the top for the click
      await userEvent.click(more)
      await screen.findByText('Show 700')
    } finally {
      vi.useRealTimers()
    }
  })

  it('"N new" after scrolling back to the top keeps the rows a later poll already merged', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      fetchMock.mockResolvedValueOnce(reply({ items: [row(500), row(499)], next: 0 }))
      mount()
      await screen.findByText('Show 500')
      const rect = vi.spyOn(HTMLOListElement.prototype, 'getBoundingClientRect').mockReturnValue({ top: -900, bottom: 0, left: 0, right: 0, width: 0, height: 0, x: 0, y: -900, toJSON() {} })
      const page = Array.from({ length: 100 }, (_, k) => row(700 - k)) // a whole page newer than anything held: waits
      fetchMock.mockResolvedValue(reply({ items: page, next: 600 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      const more = await screen.findByRole('button', { name: /100 new/ })
      // back at the top; a later poll brings one more entry, which joins the list at once
      rect.mockRestore()
      fetchMock.mockResolvedValue(reply({ items: [row(701), ...page.slice(0, 99)], next: 600 }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(8100)
      })
      await screen.findByText('Show 701')
      await userEvent.click(await screen.findByRole('button', { name: /new/ }))
      await screen.findByText('Show 700')
      expect(screen.getByText('Show 701')).toBeTruthy() // not dropped
      void more
    } finally {
      vi.useRealTimers()
    }
  })
})
