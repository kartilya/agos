// The menu on a torrent row: a right-click selects the row and opens the
// selection's actions; a long press by touch selects it and opens nothing.
import { act, fireEvent, render, screen, within } from '@testing-library/react'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { LiveProvider, LiveStore } from '../lib/live'
import type { Torrent } from '../lib/types'
import { FakeEventSource, snapshot, torrent } from '../test/fakes'
import { Torrents } from './Torrents'

const fetchMock = vi.fn()
let store: LiveStore
let location: ReturnType<typeof memoryLocation>
const proto = HTMLElement.prototype as unknown as Record<string, unknown>

/** jsdom has no popovers: enough of one that it opens, and says so when it closes. */
function fakePopovers() {
  Object.defineProperty(proto, 'popover', { configurable: true, writable: true, value: null })
  proto.showPopover = function (this: HTMLElement) {
    this.style.display = 'block' // jsdom hides a popover, and what is hidden takes no focus
  }
  proto.hidePopover = function (this: HTMLElement) {
    this.style.display = ''
    const e = new Event('toggle')
    Object.assign(e, { newState: 'closed' })
    this.dispatchEvent(e)
  }
}
function noPopovers() {
  delete proto.popover
  delete proto.showPopover
  delete proto.hidePopover
}

beforeEach(() => {
  FakeEventSource.all = []
  localStorage.clear()
  sessionStorage.clear()
  fakePopovers()
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ ids: ['1'] }), { status: 200, headers: { 'Content-Type': 'application/json' } }))
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  location = memoryLocation({ path: '/torrents', record: true })
})
afterEach(() => {
  store.disconnect()
  noPopovers()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

const list = (): Torrent[] => [
  torrent('a', { name: 'Alpha', status: 'stopped', active: false, downRate: 0 }),
  torrent('b', { name: 'Bravo', status: 'seeding', active: true }),
  torrent('c', { name: 'Charlie', status: 'seeding', active: true }),
]
function mount() {
  render(
    <Router hook={location.hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Torrents />
        </ToastProvider>
      </LiveProvider>
    </Router>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot(list())))
}
const row = (h: string) => document.querySelector<HTMLElement>(`tr[data-hash="${h}"]`)!
const picked = () => [...document.querySelectorAll<HTMLElement>('tr[data-selected]')].map((r) => r.dataset.hash)
const sent = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/actions').map((c) => JSON.parse(c[1].body))
// jsdom keeps a popover it was never asked to draw hidden, so the queries look past that.
const menu = (name?: string) => screen.getByRole('menu', { hidden: true, name })
const noMenu = () => screen.queryByRole('menu', { hidden: true }) === null
const names = (m: HTMLElement) => within(m).getAllByRole('menuitem', { hidden: true }).map((b) => b.textContent)

describe('the menu on a row', () => {
  it('selects the row and offers what applies to it', () => {
    mount()
    const went = fireEvent.contextMenu(row('a'), { clientX: 0, clientY: 0 })
    expect(went).toBe(false) // the browser's own menu is replaced
    expect(picked()).toEqual(['a'])
    expect(names(menu('Actions for Alpha'))).toEqual(['Start', 'Label', 'Move to…', 'Recheck', 'Remove']) // stopped: Start, no Stop
    expect(document.activeElement?.textContent).toBe('Start')
  })

  it('sends the chosen action for that torrent and closes', async () => {
    mount()
    fireEvent.contextMenu(row('b'))
    fireEvent.click(within(menu()).getByRole('menuitem', { hidden: true, name: 'Recheck' }))
    await vi.waitFor(() => expect(sent().length).toBe(1))
    expect(sent()[0]).toMatchObject({ kind: 'recheck', hashes: ['b'] })
    expect(noMenu()).toBe(true)
  })

  it('acts on the whole selection when the row is part of one', () => {
    mount()
    fireEvent.click(row('a').querySelector('.c-tick input, .c-tick label')!)
    fireEvent.click(row('b').querySelector('.c-tick input, .c-tick label')!)
    expect(picked()).toEqual(['a', 'b'])
    fireEvent.contextMenu(row('b'))
    expect(picked()).toEqual(['a', 'b'])
    expect(names(menu('Actions for 2 selected torrents')).slice(0, 2)).toEqual(['Start', 'Stop']) // one stopped, one running: both
    expect(screen.getAllByText('2 selected').length).toBeGreaterThan(0)
  })

  it('replaces the selection when the row is outside it', () => {
    mount()
    fireEvent.click(row('a').querySelector('.c-tick input, .c-tick label')!)
    fireEvent.contextMenu(row('c'))
    expect(picked()).toEqual(['c'])
  })

  it('moves between items with the arrow keys and closes on a choice of nothing', () => {
    mount()
    fireEvent.contextMenu(row('b'))
    const pop = menu().parentElement as HTMLElement
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' })
    expect(document.activeElement?.textContent).toBe('Label')
    fireEvent.keyDown(document.activeElement!, { key: 'End' })
    expect(document.activeElement?.textContent).toBe('Remove')
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' })
    expect(document.activeElement?.textContent).toBe('Stop') // wraps
    act(() => pop.hidePopover())
    expect(noMenu()).toBe(true)
    expect(sent()).toEqual([])
  })

  it("leaves the browser's own menu where there are no popovers", () => {
    noPopovers()
    mount()
    expect(fireEvent.contextMenu(row('a'))).toBe(true)
    expect(noMenu()).toBe(true)
    expect(picked()).toEqual([])
  })
})

describe('a long press by touch', () => {
  it('selects the row, opens no menu, and is not a tap', () => {
    vi.useFakeTimers()
    mount()
    fireEvent.pointerDown(row('b'), { pointerType: 'touch', clientX: 50, clientY: 50 })
    act(() => void vi.advanceTimersByTime(520))
    expect(picked()).toEqual(['b'])
    expect(noMenu()).toBe(true)
    fireEvent.pointerUp(row('b'), { pointerType: 'touch' })
    fireEvent.click(row('b'))
    expect(location.history).toEqual(['/torrents']) // the click that ends the press opens nothing
    // A second long press adds to the selection.
    fireEvent.pointerDown(row('c'), { pointerType: 'touch', clientX: 50, clientY: 90 })
    act(() => void vi.advanceTimersByTime(520))
    expect(picked()).toEqual(['b', 'c'])
  })

  it('is called off by a scroll', () => {
    vi.useFakeTimers()
    mount()
    fireEvent.pointerDown(row('b'), { pointerType: 'touch', clientX: 50, clientY: 50 })
    fireEvent.pointerMove(row('b'), { pointerType: 'touch', clientX: 50, clientY: 90 })
    act(() => void vi.advanceTimersByTime(520))
    expect(picked()).toEqual([])
  })
})
