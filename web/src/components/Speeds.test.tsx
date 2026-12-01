import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, snapshot } from '../test/fakes'
import { LiveProvider, LiveStore } from '../lib/live'
import type { Sample } from '../lib/rates'
import { Speeds } from './Speeds'
import type { Limits } from './SpeedSettings'

const MB = 1024 * 1024
const fetchMock = vi.fn()
const reply = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
let limits: Limits
let samples: Sample[]
let refuse: string | null
let failRead: boolean
let store: LiveStore
let history: string[]
const puts = () => fetchMock.mock.calls.filter((c) => c[1]?.method === 'PUT').map((c) => JSON.parse(c[1].body))
const asked = (path: string) => fetchMock.mock.calls.filter((c) => String(c[0]).endsWith(path)).length

beforeEach(() => {
  limits = { down: 0, up: 0, kept: null }
  samples = [[1000, 2 * MB, MB], [1005, 6 * MB, MB], [1600, 12 * MB, 3 * MB]]
  refuse = null
  failRead = false
  FakeEventSource.all = []
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (String(url).endsWith('/api/rates')) return reply({ samples })
    if (init?.method === 'PUT') {
      if (refuse) return reply({ error: refuse }, 502)
      const b = JSON.parse(init.body as string)
      limits = { down: b.down, up: b.up, kept: { down: b.down, up: b.up } }
    }
    if (failRead) {
      failRead = false
      return reply({ error: "rtorrent hasn't answered. Try again in a moment." }, 503)
    }
    return reply(limits)
  })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
  delete (HTMLElement.prototype as { popover?: unknown }).popover
})

function mount() {
  const loc = memoryLocation({ path: '/', record: true })
  history = loc.history
  const view = render(
    <Router hook={loc.hook}>
      <LiveProvider store={store}>
        <Speeds />
      </LiveProvider>
    </Router>,
  )
  return view
}
const live = (downRate: number, upRate: number) =>
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([], { totals: { ...snapshot([]).totals, downRate, upRate } })))
/** What the browser does when the button is pressed: tell the panel it is about to show or hide. */
const toggle = (newState: 'open' | 'closed') =>
  act(() => {
    fireEvent(screen.getByRole('dialog', { hidden: true }), Object.assign(new Event('beforetoggle'), { newState }))
  })
/** jsdom never opens a popover, so what is inside one counts as hidden. */
const HID = { hidden: true }
const button = () => screen.getByRole('button', { name: /Download/ })

describe('Speeds', () => {
  it('shows both total speeds once the list has arrived', () => {
    mount()
    expect(button().textContent).toBe('Download—Upload—')
    live(12.3 * MB, 512 * 1024)
    expect(button().textContent).toBe('Download12.3 MB/sUpload512.0 KB/s')
  })

  it('asks for nothing until the panel opens', () => {
    mount()
    live(0, 0)
    expect(fetchMock).not.toHaveBeenCalled()
  })

  it('opens to a graph of what the server has kept, with each peak', async () => {
    mount()
    live(12 * MB, 3 * MB)
    toggle('open')
    const graph = await screen.findByRole('img', HID)
    expect(graph.getAttribute('aria-label')).toBe('Speeds over the last 10 minutes. Download peaked at 12.0 MB/s, upload at 3.0 MB/s.')
    expect(graph.querySelector('.line.down')?.getAttribute('d')).toMatch(/^M/)
    expect(screen.getByText('peak 12.0 MB/s')).toBeTruthy()
    expect(screen.getByText('top 20.0 MB/s')).toBeTruthy()
  })

  it('asks for the speeds again every five seconds while open, and stops when closed', async () => {
    vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
    try {
      mount()
      toggle('open')
      await waitFor(() => expect(asked('/api/rates')).toBe(1))
      await act(() => vi.advanceTimersByTimeAsync(5000))
      expect(asked('/api/rates')).toBe(2)
      toggle('closed')
      await act(() => vi.advanceTimersByTimeAsync(15000))
      expect(asked('/api/rates')).toBe(2)
      expect(screen.queryByRole('img', HID)).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('sets a limit from the list, keeping the other one', async () => {
    const user = userEvent.setup()
    limits = { down: 0, up: 5120, kept: { down: 0, up: 5120 } }
    mount()
    toggle('open')
    const down = await screen.findByLabelText('Download limit')
    expect((screen.getByLabelText('Upload limit') as HTMLSelectElement).value).toBe('5120')
    await user.selectOptions(down, '10 MB/s')
    await waitFor(() => expect(puts()).toEqual([{ down: 10240, up: 5120 }]))
    expect((down as HTMLSelectElement).value).toBe('10240')
  })

  it('offers a limit set elsewhere as one more choice', async () => {
    limits = { down: 3000, up: 0, kept: null }
    mount()
    toggle('open')
    const down = await screen.findByLabelText('Download limit')
    expect(within(down).getAllByRole('option', HID).map((o) => o.textContent)).toEqual([
      'No limit', '1 MB/s', '5 MB/s', '10 MB/s', '25 MB/s', '50 MB/s', '2.9 MB/s',
    ])
    expect((down as HTMLSelectElement).value).toBe('3000')
  })

  it('puts the old limit back and says why when rtorrent refuses', async () => {
    const user = userEvent.setup()
    mount()
    toggle('open')
    const up = await screen.findByLabelText('Upload limit')
    refuse = 'rtorrent couldn’t do that.'
    await user.selectOptions(up, '1 MB/s')
    expect((await screen.findByRole('alert', HID)).textContent).toBe('rtorrent couldn’t do that.')
    expect((up as HTMLSelectElement).value).toBe('0')
  })

  it('says so and offers another try when the limits cannot be read', async () => {
    const user = userEvent.setup()
    failRead = true
    mount()
    toggle('open')
    expect(await screen.findByText("rtorrent hasn't answered. Try again in a moment.")).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Try again', ...HID }))
    expect(await screen.findByLabelText('Download limit')).toBeTruthy()
  })

  it('goes to Settings where the browser has no popovers', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(button())
    expect(history).toEqual(['/', '/settings'])
  })

  it('stays on the page where the browser opens the panel itself', async () => {
    const user = userEvent.setup()
    Object.defineProperty(HTMLElement.prototype, 'popover', { configurable: true, value: null })
    mount()
    await user.click(button())
    expect(history).toEqual(['/'])
  })

  it('finds nothing serious open', async () => {
    const { container } = mount()
    live(12 * MB, 3 * MB)
    toggle('open')
    await screen.findByLabelText('Download limit')
    await screen.findByRole('img', HID)
    expect(await seriousViolations(container)).toEqual([])
  })
})
