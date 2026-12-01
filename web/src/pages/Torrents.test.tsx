import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { DEFAULT_VIEW, keepView, recallView, VIEW_KEY } from '../lib/view'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { ClientProvider } from '../lib/client'
import { LAYOUT_KEY } from '../lib/layout'
import { LiveProvider, LiveStore } from '../lib/live'
import { probe } from '../lib/probe'
import type { Torrent } from '../lib/types'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, patch, QBIT, snapshot, torrent } from '../test/fakes'
import { Torrents } from './Torrents'

const fetchMock = vi.fn()
let store: LiveStore
let es: FakeEventSource
let location: ReturnType<typeof memoryLocation>

/** `n` torrents, h0 the newest. */
const many = (n: number, o: (i: number) => Partial<Torrent> = () => ({})) =>
  Array.from({ length: n }, (_, i) => torrent(`h${i}`, { name: `Show ${i}`, added: 100000 - i, status: 'seeding', complete: true, size: 1024 ** 2, done: 1024 ** 2, downRate: 0, ...o(i) }))

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async () => reply({ ids: ['1'] }))
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  location = memoryLocation({ path: '/torrents', record: true })
})
afterEach(() => {
  store.disconnect()
  probe.row = undefined
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

const reply = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

function mount(list?: Torrent[], extra: Parameters<typeof snapshot>[1] = {}, qbit = false) {
  const page = (
    <Router hook={location.hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Torrents />
        </ToastProvider>
      </LiveProvider>
    </Router>
  )
  const view = render(qbit ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
  es = FakeEventSource.all[0]
  if (list) send(snapshot(list, extra))
  return view
}
const send = (m: ReturnType<typeof snapshot>) => act(() => es.emit('snapshot', m))
const rows = () => [...document.querySelectorAll<HTMLElement>('tbody tr[data-hash]')]
const cards = () => [...document.querySelectorAll<HTMLElement>('[role=listitem][data-hash]')]
const row = (h: string) => document.querySelector<HTMLElement>(`[data-hash="${h}"]`)!
const bodies = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/actions').map((c) => JSON.parse(c[1].body))
const bulk = () => screen.getByRole('group', { name: 'Actions for the selected torrents' })

describe('loading', () => {
  it('shows the shape of rows, never "Loading…", until the first snapshot', () => {
    mount()
    expect(screen.getByRole('status', { name: 'Loading torrents' })).toBeTruthy()
    expect(screen.queryByText(/Loading…/)).toBeNull()
    expect(rows()).toHaveLength(0)
    send(snapshot(many(3)))
    expect(screen.queryByRole('status', { name: 'Loading torrents' })).toBeNull()
    expect(rows()).toHaveLength(3)
  })
  it('says so when there are no torrents, and when nothing matches', async () => {
    mount([])
    expect(screen.getByText('No torrents yet')).toBeTruthy()
    send(snapshot(many(2), { rev: 2 }))
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search torrents' }), 'zzz')
    expect(await screen.findByText('No torrents match')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Show everything' }))
    expect(await screen.findAllByRole('row')).not.toHaveLength(0)
  })
})

describe('speed with 6,000 torrents', () => {
  it('renders fewer than 80 rows in the table', () => {
    mount(many(6000))
    expect(rows().length).toBeGreaterThan(5)
    expect(rows().length).toBeLessThan(80)
    expect(screen.getByRole('table', { name: 'Torrents' }).getAttribute('aria-rowcount')).toBe('6001')
  })
  it('renders fewer than 80 cards', async () => {
    localStorage.setItem(LAYOUT_KEY, 'cards')
    mount(many(6000))
    expect(cards().length).toBeGreaterThan(0)
    expect(cards().length).toBeLessThan(80)
  })
  it('a patch of 50 re-renders only the changed rows that are on screen', () => {
    mount(many(6000))
    const shown = new Set(rows().map((r) => r.dataset.hash!))
    const visible = [...shown].slice(0, 10)
    const hidden = Array.from({ length: 40 }, (_, i) => `h${3000 + i}`)
    const renders: string[] = []
    probe.row = (h) => renders.push(h)
    const changed = [...visible, ...hidden].map((h) => ({ ...store.getTorrent(h)!, downRate: 99 }))
    act(() => es.emit('patch', patch(2, { upsert: changed })))
    expect(changed).toHaveLength(50)
    expect(renders.sort()).toEqual([...visible].sort())
  })
  it('a patch that changes nothing on screen re-renders no row', () => {
    mount(many(6000))
    const renders: string[] = []
    probe.row = (h) => renders.push(h)
    act(() => es.emit('patch', patch(2, { upsert: [{ ...store.getTorrent('h5000')!, downRate: 5 }] })))
    expect(renders).toEqual([])
  })
})

describe('filters, search, sort, layout', () => {
  const mixed = () => [
    torrent('a', { name: 'Slow Horses', label: 'TV', status: 'seeding', added: 5, complete: true }),
    torrent('b', { name: 'Severance', label: 'TV', status: 'downloading', added: 4 }),
    torrent('c', { name: 'The Matrix', label: 'Movies', status: 'stopped', added: 3 }),
    torrent('d', { name: 'Fallout', status: 'checking', added: 2 }),
  ]
  const names = () => rows().map((r) => r.querySelector('a')!.textContent)

  it('filters by Arriving, Seeding, Stopped and Needs you', async () => {
    mount(mixed())
    expect(names()).toEqual(['Slow Horses', 'Severance', 'The Matrix', 'Fallout'])
    await userEvent.click(screen.getByRole('button', { name: 'Arriving' }))
    expect(names()).toEqual(['Severance', 'Fallout'])
    await userEvent.click(screen.getByRole('button', { name: 'Seeding' }))
    expect(names()).toEqual(['Slow Horses'])
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    expect(names()).toEqual(['The Matrix'])
    await userEvent.click(screen.getByRole('button', { name: 'Needs you' }))
    expect(screen.getByText('Nothing needs you right now.')).toBeTruthy()
    act(() => es.emit('attention', [{ kind: 'x', hash: 'd', name: 'Fallout', reason: 'r', since: 1, actions: null }]))
    expect(names()).toEqual(['Fallout'])
    expect(screen.getByText('Needs you', { selector: 'b' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Needs you' }).getAttribute('aria-pressed')).toBe('true')
  })
  it('narrows by label together with the state, and counts within the state', async () => {
    mount(mixed())
    const menu = screen.getByRole('combobox', { name: 'Show label' })
    expect([...menu.querySelectorAll('option')].map((o) => o.textContent!.split(' · ').slice(0, 2).join(' · '))).toEqual(['Any label', 'No label · 1', 'TV · 2', 'Movies · 1'])
    await userEvent.selectOptions(menu, '=TV')
    expect(names()).toEqual(['Slow Horses', 'Severance'])
    await userEvent.click(screen.getByRole('button', { name: 'Seeding' }))
    expect(names()).toEqual(['Slow Horses'])
    // The counts now cover seeding torrents only; the chosen label stays in the menu.
    expect([...menu.querySelectorAll('option')].map((o) => o.textContent!.split(' · ').slice(0, 2).join(' · '))).toEqual(['Any label', 'TV · 1'])
    await userEvent.click(screen.getByRole('button', { name: 'All' }))
    await userEvent.selectOptions(menu, '=')
    expect(names()).toEqual(['Fallout'])
    await userEvent.selectOptions(menu, '*')
    expect(names()).toHaveLength(4)
  })
  it('offers the tracker menu only when the torrents are on more than one tracker', () => {
    mount(mixed().map((t) => ({ ...t, tracker: 'one.example' })))
    expect(screen.queryByRole('combobox', { name: 'Show tracker' })).toBeNull()
  })
  it('narrows by tracker together with the state and the label, and counts within the state', async () => {
    const on = { a: 'one.example', b: 'two.example', c: 'one.example', d: '' } as Record<string, string>
    mount(mixed().map((t) => ({ ...t, tracker: on[t.hash] })))
    const menu = screen.getByRole('combobox', { name: 'Show tracker' })
    const options = () => [...menu.querySelectorAll('option')].map((o) => o.textContent!.split(' · ').slice(0, 2).join(' · '))
    expect(options()).toEqual(['Any tracker', 'one.example · 2', 'two.example · 1', 'No tracker · 1'])
    await userEvent.selectOptions(menu, '=one.example')
    expect(names()).toEqual(['Slow Horses', 'The Matrix'])
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Show label' }), '=TV')
    expect(names()).toEqual(['Slow Horses'])
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Show label' }), '*')
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    expect(names()).toEqual(['The Matrix'])
    expect(options()).toEqual(['Any tracker', 'one.example · 1'])
    await userEvent.click(screen.getByRole('button', { name: 'All' }))
    await userEvent.selectOptions(menu, '=')
    expect(names()).toEqual(['Fallout'])
    await userEvent.selectOptions(menu, '*')
    expect(names()).toHaveLength(4)
  })
  it('shows the chosen columns, and sorts by one from its header', async () => {
    localStorage.setItem('agos-columns', JSON.stringify(['up', 'tracker', 'folder']))
    mount([
      torrent('a', { name: 'Slow Horses', upRate: 2048, tracker: 'two.example', dir: '/data/TV/Slow Horses', multi: true }),
      torrent('b', { name: 'Severance', upRate: 4096, tracker: 'one.example', dir: '/data/Movies' }),
    ])
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toEqual(['Select all', 'Name', 'Status', 'Progress', 'Up', 'Tracker', 'Folder'])
    const cells = (hash: string) => [...document.querySelectorAll(`tr[data-hash="${hash}"] td`)].slice(-3).map((c) => c.textContent)
    expect(cells('a')).toEqual(['2.0 KB/s', 'two.example', '/data/TV'])
    expect(cells('b')).toEqual(['4.0 KB/s', 'one.example', '/data/Movies'])
    await userEvent.click(screen.getByRole('button', { name: 'Tracker' }))
    expect(names()).toEqual(['Severance', 'Slow Horses'])
    await userEvent.click(screen.getByRole('button', { name: 'Up' }))
    expect(names()).toEqual(['Severance', 'Slow Horses'])
    await userEvent.click(screen.getByRole('button', { name: 'Up' }))
    expect(names()).toEqual(['Slow Horses', 'Severance'])
    localStorage.removeItem('agos-columns')
  })
  it('says when each torrent last moved data, and sorts by it', async () => {
    localStorage.setItem('agos-columns', JSON.stringify(['lastActive']))
    const now = Math.floor(Date.now() / 1000)
    mount([
      torrent('a', { name: 'Idle', upRate: 0, downRate: 0, lastActive: now - 3 * 86400 }),
      torrent('b', { name: 'Never', upRate: 0, downRate: 0 }),
      torrent('c', { name: 'Busy', upRate: 10, lastActive: now - 2 }),
    ])
    const said = (hash: string) => document.querySelector(`tr[data-hash="${hash}"] td.c-lastActive`)?.textContent
    expect([said('a'), said('b'), said('c')]).toEqual(['3 d ago', '—', 'now'])
    await userEvent.click(screen.getByRole('button', { name: 'Last active' }))
    expect(names()).toEqual(['Busy', 'Idle', 'Never'])
    localStorage.removeItem('agos-columns')
  })
  it('select all with a label chosen takes only that label', async () => {
    mount(mixed())
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Show label' }), '=TV')
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
    expect(rows().filter((r) => r.hasAttribute('data-selected')).map((r) => r.dataset.hash)).toEqual(['a', 'b'])
  })
  it('searches name and label, every word', async () => {
    mount(mixed())
    const box = screen.getByRole('searchbox', { name: 'Search torrents' })
    await userEvent.type(box, 'tv sev')
    await waitFor(() => expect(names()).toEqual(['Severance']))
  })
  it('sorts from a column header and says so with aria-sort', async () => {
    mount(mixed())
    const nameHead = screen.getByRole('columnheader', { name: 'Name' })
    expect(screen.getByRole('columnheader', { name: 'Added' }).getAttribute('aria-sort')).toBe('descending')
    await userEvent.click(within(nameHead).getByRole('button'))
    expect(nameHead.getAttribute('aria-sort')).toBe('ascending')
    expect(names()).toEqual(['Fallout', 'Severance', 'Slow Horses', 'The Matrix'])
    await userEvent.click(within(nameHead).getByRole('button'))
    expect(nameHead.getAttribute('aria-sort')).toBe('descending')
    expect(names()[0]).toBe('The Matrix')
    expect(screen.getByRole('columnheader', { name: 'Added' }).getAttribute('aria-sort')).toBeNull()
  })
  it('cards sort from a menu; the table has its headers instead', async () => {
    mount(mixed())
    expect(screen.queryByRole('combobox', { name: 'Sort by' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Cards' }))
    const first = () => cards()[0].dataset.hash
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Sort by' }), 'name')
    expect(first()).toBe('d')
    await userEvent.click(screen.getByRole('button', { name: /Sort order: Z to A|Sort order: A to Z/ }))
    expect(first()).toBe('c')
  })
  it('select all sits in the header row of the table, above the boxes it ticks', async () => {
    mount(mixed())
    const box = screen.getByRole('checkbox', { name: 'Select all' })
    expect(box.closest('thead')).toBeTruthy()
    await userEvent.click(box)
    expect(rows().every((r) => r.hasAttribute('data-selected'))).toBe(true)
  })
  it('switches between table and cards and remembers it', async () => {
    const { unmount } = mount(mixed())
    expect(screen.getByRole('table')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Cards' }))
    expect(screen.queryByRole('table')).toBeNull()
    expect(cards()).toHaveLength(4)
    expect(localStorage.getItem(LAYOUT_KEY)).toBe('cards')
    unmount()
    FakeEventSource.all = []
    store.disconnect()
    store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
    mount(mixed())
    expect(cards()).toHaveLength(4)
  })
  it('starts as cards on a phone when nothing was chosen', () => {
    vi.spyOn(window, 'matchMedia').mockImplementation((q) => ({ matches: q.includes('700px'), media: q, addEventListener() {}, removeEventListener() {} }) as unknown as MediaQueryList)
    mount(mixed())
    expect(cards()).toHaveLength(4)
    vi.restoreAllMocks()
  })
  it('shows a moving torrent as Moving', () => {
    mount([torrent('m', { name: 'Being moved', status: 'moving' })])
    expect(within(row('m')).getByText('Moving')).toBeTruthy()
  })
})

describe('selection and the bulk bar', () => {
  it('ticks, ranges with Shift, and selects all in the filter', async () => {
    mount(many(12))
    expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
    const user = userEvent.setup() // one instance, so the held Shift key carries over
    await user.click(within(row('h1')).getByRole('checkbox'))
    expect(within(bulk()).getByText('1 selected')).toBeTruthy()
    await user.keyboard('{Shift>}')
    await user.click(within(row('h4')).getByRole('checkbox'))
    await user.keyboard('{/Shift}')
    expect(within(bulk()).getByText('4 selected')).toBeTruthy()
    await user.click(within(bulk()).getByRole('button', { name: 'Select all 12' }))
    expect(within(bulk()).getByText('12 selected')).toBeTruthy()
    expect(within(bulk()).queryByRole('button', { name: /Select all/ })).toBeNull()
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Clear selection' }))
    expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
  })
  it('select all follows the filter', async () => {
    mount([torrent('a', { status: 'seeding' }), torrent('b', { status: 'stopped' }), torrent('c', { status: 'stopped' })])
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
    expect(within(bulk()).getByText('2 selected')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'All' }))
    expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
  })
  it('opens a torrent on a click and on Enter', async () => {
    mount(many(3))
    await userEvent.click(within(row('h1')).getByText('Show 1').closest('td, th')!.nextElementSibling!)
    expect(location.history?.at(-1)).toBe('/torrents/h1')
    row('h2').focus()
    await userEvent.keyboard('{Enter}')
    expect(location.history?.at(-1)).toBe('/torrents/h2')
  })
  it('selects with Space and extends with Shift+Arrow, all from the keyboard', async () => {
    mount(many(10))
    act(() => row('h2').focus())
    await userEvent.keyboard(' ')
    expect(within(bulk()).getByText('1 selected')).toBeTruthy()
    await userEvent.keyboard('{ArrowDown}')
    expect(document.activeElement).toBe(row('h3'))
    expect(within(bulk()).getByText('1 selected')).toBeTruthy()
    await userEvent.keyboard('{Shift>}{ArrowDown}{ArrowDown}{/Shift}')
    expect(document.activeElement).toBe(row('h5'))
    expect(within(bulk()).getByText('4 selected')).toBeTruthy()
    await userEvent.keyboard('{Shift>}{ArrowUp}{/Shift}')
    expect(within(bulk()).getByText('3 selected')).toBeTruthy()
    await userEvent.keyboard('{Control>}a{/Control}')
    expect(within(bulk()).getByText('10 selected')).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
  })
  it('has one tab stop in the list, and Shift+Space selects a range', async () => {
    mount(many(10))
    expect(rows().filter((r) => r.tabIndex === 0)).toHaveLength(1)
    act(() => row('h1').focus())
    expect(rows().filter((r) => r.tabIndex === 0).map((r) => r.dataset.hash)).toEqual(['h1'])
    await userEvent.keyboard(' ')
    act(() => row('h4').focus())
    await userEvent.keyboard('{Shift>} {/Shift}')
    expect(within(bulk()).getByText('4 selected')).toBeTruthy()
  })
  it('a torrent that is not in the view is never counted as selected', async () => {
    mount(many(3))
    await userEvent.click(within(row('h0')).getByRole('checkbox'))
    act(() => es.emit('patch', patch(2, { remove: ['h0'] })))
    expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
  })
})

describe('actions', () => {
  async function pick(...hashes: string[]) {
    for (const h of hashes) await userEvent.click(within(row(h)).getByRole('checkbox'))
  }

  it('Start sends the kind and the hashes, with the spinner up before the server answers', async () => {
    let finish!: (r: Response) => void
    fetchMock.mockImplementationOnce(() => new Promise((r) => (finish = r)))
    mount(many(4, () => ({ status: 'stopped' })))
    await pick('h0', 'h2')
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Start' }))
    expect(bodies()).toEqual([{ kind: 'start', hashes: ['h0', 'h2'] }])
    expect(within(row('h0')).getByText('Working')).toBeTruthy()
    expect(within(row('h2')).getByText('Working')).toBeTruthy()
    expect(within(row('h1')).queryByText('Working')).toBeNull()
    await act(async () => finish(reply({ ids: ['1', '2'] }, 202)))
    // it stays up until the list shows the torrent in another state, however long rtorrent's next answer takes
    expect(within(row('h0')).getByText('Working')).toBeTruthy()
    await new Promise((r) => setTimeout(r, 1700))
    expect(within(row('h0')).getByText('Working')).toBeTruthy()
    send(snapshot(many(4, (i) => ({ status: i === 0 ? 'downloading' : 'stopped' }))))
    expect(within(row('h0')).queryByText('Working')).toBeNull()
    expect(within(row('h2')).getByText('Working')).toBeTruthy()
  })
  it('Start on a torrent that is already running lets the spinner go after a moment', async () => {
    mount(many(2, () => ({ status: 'seeding' })))
    await pick('h0')
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(within(row('h0')).queryByText('Working')).toBeNull(), { timeout: 2500 })
  })
  it('shows the spinner for an action the server reports as pending', () => {
    mount(many(3), { pending: [{ id: 'x', kind: 'stop', hash: 'h1', label: 'Stop', state: 'running', error: '', attempts: 0, at: 1 }] })
    expect(within(row('h1')).getByText('Working')).toBeTruthy()
    expect(within(row('h0')).queryByText('Working')).toBeNull()
  })
  it.each([['Stop', 'stop'], ['Recheck', 'recheck']])('%s sends %s', async (button, kind) => {
    mount(many(3))
    await pick('h1')
    await userEvent.click(within(bulk()).getByRole('button', { name: button }))
    expect(bodies()).toEqual([{ kind, hashes: ['h1'] }])
  })
  it('puts the reason in a toast when the server refuses, including a torrent that is being moved', async () => {
    // The page also asks for /api/saved when it opens, so only the action is refused.
    fetchMock.mockImplementation(async (url: string) =>
      url === '/api/actions' ? reply({ error: 'That torrent is being moved. Wait for it to finish.' }, 409) : reply({ saved: [] }),
    )
    mount(many(3))
    await pick('h1')
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
    const region = screen.getByRole('region', { name: 'Notifications' })
    expect(await within(region).findByText("Couldn't stop 1 torrent. That torrent is being moved. Wait for it to finish.")).toBeTruthy()
    await waitFor(() => expect(within(row('h1')).queryByText('Working')).toBeNull())
  })
  it('splits a very large selection into requests of 5,000', async () => {
    mount(many(6000))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
    expect(bodies().map((b) => b.hashes.length)).toEqual([5000, 1000])
  })

  describe('label', () => {
    it('sets a label, offers Undo with the token, and Undo sends the undo action', async () => {
      fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
        if (url === '/api/mover') return reply({ enabled: true, base: '/data', overrides: null, ready: true })
        const b = JSON.parse(String(init?.body))
        return b.kind === 'label' ? reply({ ids: ['1'], undoTokens: { h1: 'tok-1' }, undoToken: 'tok-1' }, 202) : reply({ ids: ['2'] }, 202)
      })
      mount(many(3))
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      const dlg = screen.getByRole('dialog', { name: 'Label 1 torrent' })
      await userEvent.type(within(dlg).getByLabelText('Label'), 'TV')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Set label' }))
      expect(bodies()[0]).toEqual({ kind: 'label', hashes: ['h1'], label: 'TV' })
      const region = screen.getByRole('region', { name: 'Notifications' })
      expect(await within(region).findByText('Labelled TV. Moving to /data/TV')).toBeTruthy()
      await userEvent.click(within(region).getByRole('button', { name: 'Undo' }))
      await waitFor(() => expect(bodies().at(-1)).toEqual({ kind: 'undo', token: 'tok-1' }))
      expect(await within(region).findByText('Undid the label change.')).toBeTruthy()
    })
    it('offers no Undo when no token came back', async () => {
      fetchMock.mockImplementation(async (url: string) => (url === '/api/mover' ? reply({ enabled: false, base: '', overrides: null, ready: true }) : reply({ ids: ['1'] }, 202)))
      mount(many(2))
      await pick('h0')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      await userEvent.type(screen.getByLabelText('Label'), 'TV')
      await userEvent.click(screen.getByRole('button', { name: 'Set label' }))
      expect(await screen.findByText('Labelled TV.')).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'Undo' })).toBeNull()
    })
    it('lists the labels in use and clears a label when the box is empty', async () => {
      mount([torrent('a', { label: 'TV' }), torrent('b', { label: 'TV' }), torrent('c', { label: 'Movies' }), torrent('d')])
      await pick('d')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      expect(within(screen.getByRole('group', { name: 'Labels in use' })).getAllByRole('button').map((b) => b.textContent)).toEqual(['TV2', 'Movies1'])
      expect(screen.getByRole('button', { name: 'Clear label' })).toBeTruthy()
      await userEvent.click(screen.getByRole('button', { name: /^Movies/ }))
      expect((screen.getByLabelText('Label') as HTMLInputElement).value).toBe('Movies')
    })
    it.each([['a,b', 'comma'], ['a;b', 'semicolon'], ['a"b', 'quote mark'], ['a\\b', 'backslash'], ['a{{b', 'curly bracket'], ['a$b', 'dollar sign']])(
      'refuses %s before sending, with a plain message',
      async (text, word) => {
        mount(many(2))
        await pick('h0')
        await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
        await userEvent.type(screen.getByLabelText('Label'), text, { skipAutoClose: true })
        expect(screen.getByLabelText('Label').getAttribute('aria-invalid')).toBe('true')
        expect(screen.getByText(new RegExp(`can't contain a ${word}`))).toBeTruthy()
        await userEvent.click(screen.getByRole('button', { name: 'Set label' }))
        expect(bodies()).toEqual([])
        expect(screen.getByRole('dialog')).toBeTruthy()
      },
    )
    it('returns focus to the Label button on Escape', async () => {
      mount(many(2))
      await pick('h0')
      const opener = within(bulk()).getByRole('button', { name: 'Label' })
      await userEvent.click(opener)
      expect(document.activeElement).toBe(screen.getByLabelText('Label'))
      await userEvent.keyboard('{Escape}')
      expect(screen.queryByRole('dialog')).toBeNull()
      expect(document.activeElement).toBe(opener)
    })
  })

  describe('move', () => {
    it('sends the folder that was typed', async () => {
      mount(many(2))
      await pick('h0', 'h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Move to…' }))
      await userEvent.type(screen.getByLabelText('Move to this folder'), 'relative/path')
      await userEvent.click(screen.getByRole('button', { name: 'Move 2 torrents' }))
      expect(bodies()).toEqual([])
      expect(screen.getByText('Type the full path, starting with /.')).toBeTruthy()
      await userEvent.clear(screen.getByLabelText('Move to this folder'))
      await userEvent.type(screen.getByLabelText('Move to this folder'), '/data/Movies')
      await userEvent.click(screen.getByRole('button', { name: 'Move 2 torrents' }))
      expect(bodies()).toEqual([{ kind: 'moveTo', hashes: ['h0', 'h1'], dir: '/data/Movies' }])
      expect(await screen.findByText('Moving 2 torrents to /data/Movies.')).toBeTruthy()
    })
  })

  describe('remove', () => {
    it('keeps the data by default, and clears the selection', async () => {
      mount(many(3))
      await pick('h0', 'h1')
      const opener = within(bulk()).getByRole('button', { name: 'Remove' })
      await userEvent.click(opener)
      expect(screen.getByRole('dialog', { name: 'Remove 2 torrents?' })).toBeTruthy()
      expect(screen.getByText(/Together they hold 2\.0 MB/)).toBeTruthy()
      await userEvent.click(screen.getByRole('button', { name: 'Remove 2 torrents' }))
      expect(bodies()).toEqual([{ kind: 'remove', hashes: ['h0', 'h1'], withData: false }])
      expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull()
    })
    it('deletes data only when ticked, and is unticked on every opening', async () => {
      mount(many(3))
      await pick('h0')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete its data' }))
      await userEvent.keyboard('{Escape}')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      expect((screen.getByRole('checkbox', { name: 'Also delete its data' }) as HTMLInputElement).checked).toBe(false)
      await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete its data' }))
      await userEvent.click(screen.getByRole('button', { name: 'Remove and delete data' }))
      expect(bodies()).toEqual([{ kind: 'remove', hashes: ['h0'], withData: true }])
    })
    it('returns focus to Remove when cancelled', async () => {
      mount(many(3))
      await pick('h0')
      const opener = within(bulk()).getByRole('button', { name: 'Remove' })
      await userEvent.click(opener)
      await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
      expect(document.activeElement).toBe(opener)
      expect(bodies()).toEqual([])
    })
  })
})

describe('accessibility', () => {
  const modes = ['light', 'dark'] as const
  describe.each(modes)('%s', (mode) => {
    beforeEach(() => document.documentElement.setAttribute('data-mode', mode))

    it('table with a selection and the bulk bar', async () => {
      const { container } = mount(many(30, (i) => ({ label: i % 2 ? 'TV' : '' })))
      await userEvent.click(within(row('h1')).getByRole('checkbox'))
      expect(await seriousViolations(container)).toEqual([])
    })
    it('cards with a selection and the bulk bar', async () => {
      localStorage.setItem(LAYOUT_KEY, 'cards')
      const { container } = mount(many(30, (i) => ({ label: i % 2 ? 'TV' : '' })))
      await userEvent.click(within(cards()[1]).getByRole('checkbox'))
      expect(within(bulk()).getByText('1 selected')).toBeTruthy()
      expect(await seriousViolations(container)).toEqual([])
    })
    it('the label picker open', async () => {
      const { container } = mount(many(5, () => ({ label: 'TV' })))
      await userEvent.click(within(row('h1')).getByRole('checkbox'))
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      expect(await seriousViolations(container)).toEqual([])
    })
    it('the remove dialog open', async () => {
      const { container } = mount(many(5))
      await userEvent.click(within(row('h1')).getByRole('checkbox'))
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      expect(await seriousViolations(container)).toEqual([])
    })
    it('the loading skeleton and a toast', async () => {
      fetchMock.mockImplementation(async () => reply({ error: 'No.' }, 400))
      const { container } = mount()
      expect(await seriousViolations(container)).toEqual([])
      send(snapshot(many(3)))
      await userEvent.click(within(row('h1')).getByRole('checkbox'))
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Start' }))
      expect(await screen.findByText("Couldn't start 1 torrent. No.")).toBeTruthy()
      expect(await seriousViolations(container)).toEqual([])
    })
  })
})

describe('fix round 1: honest results, moving torrents, focus, Undo shortcut', () => {
  const pick = async (...hashes: string[]) => {
    for (const h of hashes) await userEvent.click(within(row(h)).getByRole('checkbox'))
  }
  const region = () => screen.getByRole('region', { name: 'Notifications' })
  const undoBodies = () => bodies().filter((b) => b.kind === 'undo')
  /** Accept the first request of a kind, refuse the rest. */
  const refuseAfterFirst = (kind: string, first: object) => {
    let n = 0
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/mover') return reply({ enabled: false, base: '', overrides: null, ready: true })
      const b = JSON.parse(String(init?.body))
      if (b.kind !== kind) return reply({ ids: ['u'] }, 202)
      return n++ === 0 ? reply(first, 202) : reply({ error: 'That torrent is being moved.' }, 409)
    })
  }

  describe('a request refused after another was queued', () => {
    it('says how far Remove got, not that all of it failed', async () => {
      refuseAfterFirst('remove', { ids: ['1'] })
      mount(many(6000))
      await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      await userEvent.click(screen.getByRole('button', { name: /^Remove 6000 torrents$/ }))
      expect(await within(region()).findByText('Removing 5,000 of 6,000. The rest failed: That torrent is being moved.')).toBeTruthy()
      expect(bodies().map((b) => b.hashes.length)).toEqual([5000, 1000]) // the second was still tried
    })
    it('keeps the undo tokens of the label requests that worked', async () => {
      refuseAfterFirst('label', { ids: ['1'], undoTokens: { h0: 't0', h1: 't1' } })
      mount(many(6000))
      await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      const dlg = await screen.findByRole('dialog', { name: /^Label/ })
      await userEvent.type(within(dlg).getByLabelText('Label'), 'TV')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Set label' }))
      expect(await within(region()).findByText(/^Labelled 5,000 of 6,000\. The rest failed: /)).toBeTruthy()
      await userEvent.click(within(region()).getByRole('button', { name: 'Undo' }))
      await waitFor(() => expect(undoBodies().map((b) => b.token).sort()).toEqual(['t0', 't1']))
    })
    it('still reports a plain failure when every request is refused', async () => {
      fetchMock.mockImplementation(async () => reply({ error: 'No.' }, 409))
      mount(many(3))
      await pick('h0')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
      expect(await within(region()).findByText("Couldn't stop 1 torrent. No.")).toBeTruthy()
    })
  })

  describe('Undo over several tokens', () => {
    const labelThree = async (undoReply: (token: string) => Response) => {
      fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
        if (url === '/api/mover') return reply({ enabled: false, base: '', overrides: null, ready: true })
        const b = JSON.parse(String(init?.body))
        return b.kind === 'label' ? reply({ ids: ['1'], undoTokens: { h0: 't0', h1: 't1', h2: 't2' } }, 202) : undoReply(b.token)
      })
      mount(many(3))
      await pick('h0', 'h1', 'h2')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      const dlg = screen.getByRole('dialog')
      await userEvent.type(within(dlg).getByLabelText('Label'), 'TV')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Set label' }))
      await userEvent.click(await within(region()).findByRole('button', { name: 'Undo' }))
    }
    it('sends every token', async () => {
      await labelThree(() => reply({ ids: ['x'] }, 202))
      expect(await within(region()).findByText('Undid the label change.')).toBeTruthy()
      expect(undoBodies().map((b) => b.token).sort()).toEqual(['t0', 't1', 't2'])
    })
    it('says how many were undone when one is refused, and tries the rest', async () => {
      await labelThree((t) => (t === 't1' ? reply({ error: 'Too late.' }, 409) : reply({ ids: ['x'] }, 202)))
      expect(await within(region()).findByText('Undid 2 of 3. The rest failed: Too late.')).toBeTruthy()
      expect(undoBodies()).toHaveLength(3)
    })
  })

  describe('torrents that are being moved', () => {
    const list = () => many(4, (i) => (i === 1 ? { status: 'moving' } : {}))
    it('are left out of the request, and the toast says so', async () => {
      mount(list())
      await pick('h0', 'h1', 'h2')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
      expect(bodies()).toEqual([{ kind: 'stop', hashes: ['h0', 'h2'] }])
      expect(await within(region()).findByText('Stopped 2 torrents. Skipped 1 that is being moved.')).toBeTruthy()
    })
    it('keep the "Skipped" note when every request is refused', async () => {
      fetchMock.mockImplementation(async () => reply({ error: 'No.' }, 409))
      mount(list())
      await pick('h0', 'h1', 'h2')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
      expect(await within(region()).findByText("Couldn't stop 2 torrents. No. Skipped 1 that is being moved.")).toBeTruthy()
    })
    it('send nothing when every selected torrent is moving', async () => {
      mount(list())
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Stop' }))
      expect(bodies()).toEqual([])
      expect(await within(region()).findByText('Nothing was sent. The selected torrent is being moved.')).toBeTruthy()
    })
    it('are left out of the Remove dialog count and size, which says so', async () => {
      mount(many(4, (i) => ({ size: (i + 1) * 1024 ** 2, status: i === 1 ? 'moving' : 'seeding' })))
      await pick('h0', 'h1', 'h2')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      const dlg = screen.getByRole('dialog', { name: 'Remove 2 torrents?' })
      expect(within(dlg).getByText(/Together they hold 4\.0 MB/)).toBeTruthy() // 1 MiB + 3 MiB, not the moving 2 MiB
      expect(within(dlg).getByText('1 selected torrent is being moved, so it is left out.')).toBeTruthy()
      await userEvent.click(within(dlg).getByRole('button', { name: 'Remove 2 torrents' }))
      expect(bodies()).toEqual([{ kind: 'remove', hashes: ['h0', 'h2'], withData: false }])
    })
  })

  describe('focus after a selection is cleared', () => {
    it('goes to the list after a confirmed Remove', async () => {
      mount(many(3))
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      await userEvent.click(screen.getByRole('button', { name: 'Remove 1 torrent' }))
      await waitFor(() => expect(screen.queryByRole('group', { name: /Actions for/ })).toBeNull())
      expect(document.activeElement).not.toBe(document.body)
      expect(document.activeElement?.matches('[data-hash][tabindex="0"]')).toBe(true)
    })
    it('goes to the list after Clear selection', async () => {
      mount(many(3))
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Clear selection' }))
      expect(document.activeElement?.matches('[data-hash][tabindex="0"]')).toBe(true)
    })
    it('goes to the search box when the list is empty', async () => {
      mount(many(2))
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
      send(snapshot([], { rev: 5 })) // the torrents vanish while the dialog is open
      await userEvent.click(screen.getByRole('button', { name: 'Remove 1 torrent' }))
      expect(document.activeElement).toBe(screen.getByRole('searchbox', { name: 'Search torrents' }))
    })
  })

  describe('the Undo shortcut', () => {
    const labelOne = async () => {
      fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
        if (url === '/api/mover') return reply({ enabled: false, base: '', overrides: null, ready: true })
        const b = JSON.parse(String(init?.body))
        return b.kind === 'label' ? reply({ ids: ['1'], undoTokens: { h1: 'tok' } }, 202) : reply({ ids: ['2'] }, 202)
      })
      mount(many(3))
      await pick('h1')
      await userEvent.click(within(bulk()).getByRole('button', { name: 'Label' }))
      const dlg = screen.getByRole('dialog')
      await userEvent.type(within(dlg).getByLabelText('Label'), 'TV')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Set label' }))
      await within(region()).findByRole('button', { name: 'Undo' })
    }
    it('shows its hint on the toast and runs Undo on Ctrl+Z', async () => {
      await labelOne()
      expect(region().textContent).toMatch(/Ctrl\+Z|⌘Z/)
      await userEvent.keyboard('{Control>}z{/Control}')
      await waitFor(() => expect(undoBodies()).toEqual([{ kind: 'undo', token: 'tok' }]))
    })
    it('does not fire while typing in the search box', async () => {
      await labelOne()
      await userEvent.click(screen.getByRole('searchbox', { name: 'Search torrents' }))
      await userEvent.keyboard('{Control>}z{/Control}')
      expect(undoBodies()).toEqual([])
      expect(within(region()).getByRole('button', { name: 'Undo' })).toBeTruthy()
    })
  })

  it('shows the right count and size for all 6,000, with the data box ticked', async () => {
    mount(many(6000)) // 1 MiB each
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Remove' }))
    const dlg = screen.getByRole('dialog', { name: 'Remove 6000 torrents?' })
    await userEvent.click(within(dlg).getByRole('checkbox', { name: 'Also delete their data' }))
    expect(within(dlg).getByText(/Together they hold 5\.9 GB/)).toBeTruthy()
    expect(within(dlg).getByText(/Their files will be deleted from the disk\. This can't be undone\./)).toBeTruthy()
    expect(within(dlg).getByRole('button', { name: 'Remove and delete data' })).toBeTruthy()
  })

  it('keeps the spinner until the server lists an action for the row, then hands over without a gap', async () => {
    mount(many(3, () => ({ status: 'stopped' })))
    await pick('h0')
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(bodies()).toHaveLength(1))
    await act(async () => {})
    expect(within(row('h0')).getByText('Working')).toBeTruthy() // answered, still marked
    act(() => es.emit('action', { id: 'q', kind: 'start', hash: 'h0', label: 'Start', state: 'running', error: '', attempts: 0, at: 1 }))
    expect(within(row('h0')).getByText('Working')).toBeTruthy()
    act(() => es.emit('action', { id: 'q', kind: 'start', hash: 'h0', label: 'Start', state: 'done', error: '', attempts: 0, at: 2 }))
    expect(within(row('h0')).getByText('Working')).toBeTruthy() // done on the server, but the row still says Stopped
    send(snapshot(many(3, (i) => ({ status: i === 0 ? 'downloading' : 'stopped' }))))
    expect(within(row('h0')).queryByText('Working')).toBeNull() // gone with the new state
  })
  it('lets the spinner go when the start fails on the server', async () => {
    mount(many(3, () => ({ status: 'stopped' }))) // the action is queued as id '1' (beforeEach)
    await pick('h0')
    await userEvent.click(within(bulk()).getByRole('button', { name: 'Start' }))
    await waitFor(() => expect(bodies()).toHaveLength(1))
    await act(async () => {})
    act(() => es.emit('action', { id: '1', kind: 'start', hash: 'h0', label: 'Start', state: 'failed', error: 'no', attempts: 1, at: 2 }))
    expect(within(row('h0')).queryByText('Working')).toBeNull()
  })
})

describe('with qBittorrent', () => {
  it('has no Move to… on the bulk bar, and keeps the rest', async () => {
    mount(many(2), {}, true)
    await userEvent.click(within(row('h0')).getByRole('checkbox'))
    expect(within(bulk()).queryByRole('button', { name: 'Move to…' })).toBeNull()
    expect(within(bulk()).getByRole('button', { name: 'Recheck' })).toBeTruthy()
    expect(within(bulk()).getByRole('button', { name: 'Label' })).toBeTruthy()
  })
})

describe('the view is kept for the way back', () => {
  const mixed = () => [
    torrent('a', { name: 'Slow Horses', label: 'TV', status: 'seeding', added: 5, complete: true }),
    torrent('c', { name: 'The Matrix', label: 'Movies', status: 'stopped', added: 3 }),
    torrent('e', { name: 'Alien', label: 'Movies', status: 'stopped', added: 1 }),
  ]
  const names = () => rows().map((r) => r.querySelector('a')!.textContent)

  it('comes back to the state, search and sort it was showing', async () => {
    const first = mount(mixed())
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    await userEvent.type(screen.getByRole('searchbox'), 'al')
    await waitFor(() => expect(names()).toEqual(['Alien']))
    first.unmount()
    store.disconnect()
    FakeEventSource.all = []
    store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
    mount(mixed())
    expect(screen.getByRole('button', { name: 'Stopped' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByRole<HTMLInputElement>('searchbox').value).toBe('al')
    await waitFor(() => expect(names()).toEqual(['Alien']))
  })

  it('lets an address that names a view win over what was kept', () => {
    keepView({ ...DEFAULT_VIEW, filter: 'stopped' })
    window.history.pushState({}, '', '/torrents?filter=seeding')
    try {
      mount(mixed())
      expect(names()).toEqual(['Slow Horses'])
    } finally {
      window.history.pushState({}, '', '/')
    }
  })

  it('starts from everything when what was kept cannot be read', () => {
    sessionStorage.setItem(VIEW_KEY, '{"filter":"nope","sort":{"key":"x"},"saved":-2')
    mount(mixed())
    expect(names()).toEqual(['Slow Horses', 'The Matrix', 'Alien'])
    sessionStorage.setItem(VIEW_KEY, '{"filter":"nope","sort":{"key":"x","dir":"up"},"saved":-2}')
    expect(recallView()).toEqual(DEFAULT_VIEW)
  })
})

describe('opened from Home', () => {
  it('starts on the filter named in the address (?filter=arriving)', () => {
    window.history.pushState({}, '', '/torrents?filter=arriving')
    try {
      mount([torrent('d1', { name: 'Down' }), torrent('s1', { name: 'Seed', status: 'seeding', complete: true, done: 100 })])
      expect(screen.getByRole('button', { name: 'Arriving' }).getAttribute('aria-pressed')).toBe('true')
      expect(rows().map((r) => r.dataset.hash)).toEqual(['d1'])
    } finally {
      window.history.pushState({}, '', '/')
    }
  })

  it('shows only what was added since this morning (?added=today) until the chip is closed', async () => {
    const user = userEvent.setup()
    window.history.pushState({}, '', '/torrents?added=today')
    try {
      const nowSec = Math.floor(Date.now() / 1000)
      mount([torrent('new', { name: 'New', added: nowSec }), torrent('old', { name: 'Old', added: nowSec - 3 * 86400 })])
      expect(rows().map((r) => r.dataset.hash)).toEqual(['new'])
      await user.click(screen.getByRole('button', { name: 'Added today. Show every day' }))
      expect(rows().map((r) => r.dataset.hash)).toEqual(['new', 'old'])
      expect(screen.queryByRole('button', { name: 'Added today. Show every day' })).toBeNull()
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
})

describe('saved filters', () => {
  const list = () => [
    torrent('a', { name: 'Slow Horses', label: 'TV', status: 'seeding', added: 5, complete: true, finished: 10 }),
    torrent('b', { name: 'Severance', label: 'TV', status: 'stopped', added: 4, complete: true, finished: 10 }),
    torrent('c', { name: 'The Matrix', label: 'Movies', status: 'stopped', added: 3, complete: true, finished: 10 }),
  ]
  const names = () => rows().map((r) => r.querySelector('a')!.textContent)
  const sentence = (o: object = {}) => ({ label: 'TV', state: 'any', age: null, ratio: null, name: '', ...o })
  const item = (o: object = {}) => ({ id: 1, name: 'Old TV', sentence: sentence({ state: 'stopped' }), action: '', enabled: true, created: 1, text: '', count: 1, size: 100, ...o })
  /** GET /api/saved answers `saved`; other calls get `others`. */
  function route(saved: unknown[], others?: (url: string, init?: RequestInit) => Response | undefined) {
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      const o = others?.(url, init)
      if (o) return o
      if (url === '/api/saved' && (!init || !init.method || init.method === 'GET')) return reply({ saved })
      return reply({ ids: ['1'] })
    })
  }
  const menu = () => screen.getByRole('combobox', { name: 'Saved filter' })

  it('applies a saved filter from the menu', async () => {
    route([item()])
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    await userEvent.selectOptions(menu(), '1')
    expect(names()).toEqual(['Severance'])
    expect(screen.getByText('TV torrents that are stopped')).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Edit' })).toBeTruthy()
  })
  it('opens ?saved=<id> with that filter applied', async () => {
    route([item()])
    window.history.pushState({}, '', '/torrents?saved=1')
    try {
      mount(list())
      await waitFor(() => expect(names()).toEqual(['Severance']))
      expect((menu() as HTMLSelectElement).value).toBe('1')
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
  it("offers a rule's own action beside its sentence when it has matches waiting", async () => {
    route([item()])
    window.history.pushState({}, '', '/torrents?saved=1')
    try {
      mount(list())
      await waitFor(() => expect(names()).toEqual(['Severance']))
      expect(screen.queryByRole('button', { name: /^Remove 12/ })).toBeNull()
      act(() =>
        es.emit('attention', [
          { kind: 'rule', hash: '', name: 'Old TV', reason: 'TV finished more than 3 weeks ago', since: 1, actions: ['runRule'], rule: { id: 1, action: 'removeData', count: 12, size: 5, fingerprint: 'f' } },
        ]),
      )
      await userEvent.click(await screen.findByRole('button', { name: 'Remove 12 and delete files' }))
      expect(await screen.findByRole('dialog', { name: 'Remove 12 torrents?' })).toBeTruthy()
    } finally {
      window.history.pushState({}, '', '/')
    }
  })

  it('says so and shows everything when ?saved= names an id that is not there', async () => {
    route([item()])
    window.history.pushState({}, '', '/torrents?saved=9')
    try {
      mount(list())
      await screen.findByRole('combobox', { name: 'Saved filter' })
      expect(await screen.findByText('That saved filter no longer exists.')).toBeTruthy()
      expect(names()).toHaveLength(3)
      expect((menu() as HTMLSelectElement).value).toBe('')
      // Cleared: picking a filter and clearing it again says nothing more.
      await userEvent.selectOptions(menu(), '1')
      await userEvent.click(screen.getByRole('button', { name: 'Clear' }))
      expect(screen.getAllByText('That saved filter no longer exists.')).toHaveLength(1)
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
  it('clears a saved filter', async () => {
    route([item()])
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    await userEvent.selectOptions(menu(), '1')
    await userEvent.click(screen.getByRole('button', { name: 'Clear' }))
    expect(names()).toHaveLength(3)
    expect((menu() as HTMLSelectElement).value).toBe('')
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull()
  })
  it('drops the saved filter when a state button, the label menu or search is used', async () => {
    route([item()])
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    await userEvent.selectOptions(menu(), '1')
    await userEvent.click(screen.getByRole('button', { name: 'Seeding' }))
    expect((menu() as HTMLSelectElement).value).toBe('')
    expect(names()).toEqual(['Slow Horses'])
    await userEvent.selectOptions(menu(), '1')
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Show label' }), '=Movies')
    expect((menu() as HTMLSelectElement).value).toBe('')
    await userEvent.selectOptions(menu(), '1')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search torrents' }), 'x')
    expect((menu() as HTMLSelectElement).value).toBe('')
  })
  it('saves the current view', async () => {
    const made = item({ id: 2, name: 'Stopped TV', sentence: sentence({ state: 'stopped' }) })
    let have: unknown[] = []
    route([], (url, init) => {
      if (url !== '/api/saved') return undefined
      if (init?.method === 'POST') {
        have = [made]
        return reply(made, 201)
      }
      return reply({ saved: have })
    })
    mount(list())
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Show label' }), '=TV')
    await userEvent.click(screen.getByRole('button', { name: 'New filter' }))
    const dialog = await screen.findByRole('region', { name: 'New filter' })
    expect((within(dialog).getByRole('combobox', { name: 'Label' }) as HTMLSelectElement).value).toBe('label:TV')
    expect((within(dialog).getByRole('combobox', { name: 'State' }) as HTMLSelectElement).value).toBe('stopped')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Stopped TV')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.getByText('Saved "Stopped TV".')).toBeTruthy())
    const post = fetchMock.mock.calls.find((c) => c[0] === '/api/saved' && c[1]?.method === 'POST')!
    expect(JSON.parse(post[1].body)).toEqual({ name: 'Stopped TV', sentence: sentence({ state: 'stopped' }), action: '' })
    expect((menu() as HTMLSelectElement).value).toBe('2')
  })
  it("shows the server's refusal in the panel", async () => {
    route([], (url, init) => (url === '/api/saved' && init?.method === 'POST' ? reply({ error: 'There is already one called Old TV.' }, 409) : undefined))
    mount(list())
    await userEvent.click(screen.getByRole('button', { name: 'New filter' }))
    const dialog = await screen.findByRole('region', { name: 'New filter' })
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), 'Old TV')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    expect(await within(dialog).findByText(/There is already one called/)).toBeTruthy()
    expect(screen.getByRole('region', { name: 'New filter' })).toBeTruthy()
  })
  it('edits a saved filter and keeps its action and enabled flag', async () => {
    const rule = item({ action: 'stop', enabled: false })
    route([rule], (url, init) => (url === '/api/saved/1' && init?.method === 'PUT' ? reply({ ...rule, name: 'Old TV 2' }) : undefined))
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    await userEvent.selectOptions(menu(), '1')
    await userEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = await screen.findByRole('region', { name: 'Edit saved filter' })
    expect((within(dialog).getByRole('textbox', { name: 'Name' }) as HTMLInputElement).value).toBe('Old TV')
    await userEvent.type(within(dialog).getByRole('textbox', { name: 'Name' }), ' 2')
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(screen.getByText('Saved "Old TV 2".')).toBeTruthy())
    const put = fetchMock.mock.calls.find((c) => c[0] === '/api/saved/1' && c[1]?.method === 'PUT')!
    expect(JSON.parse(put[1].body)).toMatchObject({ name: 'Old TV 2', action: 'stop', enabled: false })
  })
  it('says a state tab is empty, not that a search failed', async () => {
    mount(many(2))
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    expect(await screen.findByText('Nothing is stopped')).toBeTruthy()
    expect(screen.queryByText('No torrents match')).toBeNull()
  })
  it('still loads a saved filter whose label is gone', async () => {
    route([item({ sentence: sentence({ label: 'Docs', state: 'any' }) })])
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    await userEvent.selectOptions(menu(), '1')
    expect(rows()).toHaveLength(0)
    expect(screen.getByText('No torrents match')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Edit' }))
    const dialog = await screen.findByRole('region', { name: 'Edit saved filter' })
    expect((within(dialog).getByRole('combobox', { name: 'Label' }) as HTMLSelectElement).value).toBe('label:Docs')
  })
  it('lets ?saved= win over ?filter=', async () => {
    route([item({ sentence: sentence({ label: null, state: 'any' }) })])
    window.history.pushState({}, '', '/torrents?filter=stopped&saved=1')
    try {
      mount(list())
      await waitFor(() => expect(names()).toHaveLength(3))
      expect(screen.getByRole('button', { name: 'All' }).getAttribute('aria-pressed')).toBe('true')
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
  it('shows no rows until the saved list answers a ?saved= address', async () => {
    let answer!: () => void
    const gate = new Promise<void>((r) => (answer = r))
    fetchMock.mockImplementation(async (url: string) => {
      if (url === '/api/saved') {
        await gate
        return reply({ saved: [item()] })
      }
      return reply({ ids: ['1'] })
    })
    window.history.pushState({}, '', '/torrents?saved=1')
    try {
      mount(list())
      expect(rows()).toHaveLength(0)
      expect(screen.getByRole('status', { name: 'Loading torrents' })).toBeTruthy()
      answer()
      await waitFor(() => expect(names()).toEqual(['Severance']))
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
  it('falls back to every torrent when the saved list fails to load', async () => {
    fetchMock.mockImplementation(async (url: string) => (url === '/api/saved' ? reply({ error: 'no' }, 500) : reply({ ids: ['1'] })))
    window.history.pushState({}, '', '/torrents?saved=1')
    try {
      mount(list())
      await waitFor(() => expect(names()).toHaveLength(3))
      expect(await screen.findByText('That saved filter no longer exists.')).toBeTruthy()
    } finally {
      window.history.pushState({}, '', '/')
    }
  })
  it('filters the list as the new filter is changed', async () => {
    route([])
    mount(list())
    await userEvent.click(screen.getByRole('button', { name: 'New filter' }))
    const panel = await screen.findByRole('region', { name: 'New filter' })
    expect(names()).toEqual(['Slow Horses', 'Severance', 'The Matrix'])
    await userEvent.selectOptions(within(panel).getByRole('combobox', { name: 'Label' }), 'label:TV')
    expect(names()).toEqual(['Slow Horses', 'Severance'])
    await userEvent.selectOptions(within(panel).getByRole('combobox', { name: 'State' }), 'stopped')
    expect(names()).toEqual(['Severance'])
    expect(fetchMock.mock.calls.some((c) => c[1]?.method === 'POST')).toBe(false)
  })
  it('puts the list back on Cancel', async () => {
    route([])
    mount(list())
    await userEvent.click(screen.getByRole('button', { name: 'Stopped' }))
    expect(names()).toEqual(['Severance', 'The Matrix'])
    await userEvent.click(screen.getByRole('button', { name: 'New filter' }))
    const panel = await screen.findByRole('region', { name: 'New filter' })
    await userEvent.selectOptions(within(panel).getByRole('combobox', { name: 'State' }), 'any')
    expect(names()).toEqual(['Slow Horses', 'Severance', 'The Matrix'])
    await userEvent.click(within(panel).getByRole('button', { name: 'Cancel' }))
    expect(screen.queryByRole('region', { name: 'New filter' })).toBeNull()
    expect(screen.getByRole('button', { name: 'Stopped' }).getAttribute('aria-pressed')).toBe('true')
    expect(names()).toEqual(['Severance', 'The Matrix'])
  })
  it('hides New filter while a saved filter is applied', async () => {
    route([item()])
    mount(list())
    await screen.findByRole('combobox', { name: 'Saved filter' })
    expect(screen.getByRole('button', { name: 'New filter' })).toBeTruthy()
    await userEvent.selectOptions(menu(), '1')
    expect(screen.queryByRole('button', { name: 'New filter' })).toBeNull()
  })
  it('hides the Saved menu when there are none', async () => {
    route([])
    mount(list())
    await waitFor(() => expect(fetchMock.mock.calls.some((c) => c[0] === '/api/saved')).toBe(true))
    expect(screen.queryByRole('combobox', { name: 'Saved filter' })).toBeNull()
  })
})
