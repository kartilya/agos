import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { ClientProvider } from '../lib/client'
import { startOfDay } from '../lib/home'
import { LiveProvider, LiveStore } from '../lib/live'
import { probe } from '../lib/probe'
import type { ActivityRow, AttentionItem, Torrent } from '../lib/types'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, patch, QBIT, snapshot, torrent } from '../test/fakes'
import { Home } from './Home'

const fetchMock = vi.fn()
let store: LiveStore
let es: FakeEventSource

const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const midnight = () => startOfDay(new Date()).getTime() / 1000
const H = 3600
const A = 'a'.repeat(40)
const B = 'b'.repeat(40)
const C = 'c'.repeat(40)

const disks = [{ path: '/data', paths: ['/data'], total: 1000 * 1024 ** 3, free: 110 * 1024 ** 3, checkedAt: 1, usedPercent: 89, state: 'ok' }]
const week = Array.from({ length: 7 }, (_, i) => ({ day: `2026-11-${19 + i}`, finished: i, bytes: i * 1024 ** 3 }))
const homeBody = (o: Record<string, unknown> = {}) => ({ attention: [], disks, today: { added: 1, finished: 2 }, week, arriving: [], ...o })
const row = (id: number, hours: number, kind: string, name = `Show ${id}`): ActivityRow => ({ id, at: midnight() + hours * H, kind, hash: A, name, detail: kind === 'finished' ? '1073741824' : '' })

interface Routes {
  home?: unknown | (() => Response)
  activity?: ActivityRow[]
  /** Answers one /api/activity page (the `before` it was asked for), for a day longer than the pages read. */
  activityPage?: (before: number) => { items: ActivityRow[]; next: number }
  actions?: unknown | (() => Promise<Response>)
}
function serve(r: Routes = {}) {
  fetchMock.mockImplementation(async (url: string) => {
    if (url.split('?')[0] === '/api/home') {
      if (typeof r.home === 'function') return (r.home as () => Response)()
      return reply(r.home ?? homeBody())
    }
    if (url.startsWith('/api/activity')) {
      if (r.activityPage) return reply(r.activityPage(Number(new URL(url, 'http://x').searchParams.get('before') ?? 0)))
      return reply({ items: r.activity ?? [], next: 0 })
    }
    if (url === '/api/actions') return typeof r.actions === 'function' ? (r.actions as () => Promise<Response>)() : reply(r.actions ?? { ids: ['1'] }, 202)
    if (url === '/api/mover') return reply({ enabled: true, base: '/media', overrides: null, ready: true })
    return reply({}, 404)
  })
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  probe.home = undefined
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(list: Torrent[] | null = [], attention: AttentionItem[] = [], qbit = false, reason?: 'signin_refused') {
  const loc = memoryLocation({ path: '/', record: true })
  const page = (
    <Router hook={loc.hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Home />
        </ToastProvider>
      </LiveProvider>
    </Router>
  )
  const view = render(qbit ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
  es = FakeEventSource.all[0]
  if (list) {
    const totals = { count: list.length, downloading: list.filter((t) => t.status === 'downloading').length, seeding: 0, stopped: 0, errors: 0, upRate: 0, downRate: list.reduce((n, t) => n + (t.status === 'downloading' ? t.downRate : 0), 0) }
    act(() => es.emit('snapshot', snapshot(list, { totals, reason })))
    act(() => es.emit('attention', attention))
  }
  return { view, loc }
}
const item = (o: Partial<AttentionItem>): AttentionItem => ({ kind: 'unfiled', hash: A, name: 'Severance.S03E04', reason: 'Finished, but has no label yet', since: Math.floor(Date.now() / 1000) - 600, actions: ['label'], ...o })
const actionBodies = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/actions').map((c) => JSON.parse(c[1].body))

describe('a busy day', () => {
  const rows = [row(5, 9, 'finished', 'Slow Horses'), row(4, 8, 'added', 'Severance'), row(3, 6, 'move_failed', 'Drag Race'), row(2, 3, 'finished', 'Taskmaster'), row(1, 1, 'added', 'Bulk')]
  it('says what happened since midnight, with the numbers and one dot per entry', async () => {
    serve({ activity: rows, home: homeBody({ today: { added: 2, finished: 2 } }) })
    mount([torrent(A, { name: 'Severance', size: 1000, done: 500, downRate: 100 })])
    expect(await screen.findByText('2 added and 2 finished since midnight')).toBeTruthy()
    const stat = (name: string) => screen.getByRole('group', { name })
    expect(within(stat('Added today')).getByText('2')).toBeTruthy()
    expect(within(stat('Arriving now')).getByText('1')).toBeTruthy()
    expect(within(stat('Arriving now')).getByRole('link', { name: 'Arriving now' }).getAttribute('href')).toBe('/torrents?filter=arriving')
    expect(within(stat('Added today')).getByRole('link', { name: 'Added today' }).getAttribute('href')).toBe('/torrents?added=today')
    expect(within(stat('Disk')).getByText(/110\.0/)).toBeTruthy()
    expect(document.querySelectorAll('.dial-dot')).toHaveLength(5)
    const list = screen.getByRole('list', { name: 'Today, newest first' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(5)
    expect(within(list).getByText('Slow Horses')).toBeTruthy()
    expect(within(list).getByText("Couldn't be moved")).toBeTruthy()
  })
  it('puts a 06:00 entry on the right of the dial and a 12:00 one at the bottom', async () => {
    serve({ activity: [row(2, 12, 'finished'), row(1, 6, 'finished')] })
    mount([])
    await screen.findByRole('list', { name: 'Today, newest first' })
    const dots = [...document.querySelectorAll('.dial-dot')]
    const at = (t: string) => dots.find((d) => d.getAttribute('data-at') === t)!
    expect(Number(at('06:00').getAttribute('cx'))).toBeGreaterThan(115)
    expect(Number(at('06:00').getAttribute('cy'))).toBeCloseTo(115)
    expect(Number(at('12:00').getAttribute('cx'))).toBeCloseTo(115)
    expect(Number(at('12:00').getAttribute('cy'))).toBeGreaterThan(115)
  })
  it('hides the dial from assistive technology; the list is its text', async () => {
    serve({ activity: rows })
    mount([])
    await screen.findByRole('list', { name: 'Today, newest first' })
    expect(document.querySelector('.dial')?.getAttribute('aria-hidden')).toBe('true')
  })
  it('collapses a long day behind "Show all"', async () => {
    const many = Array.from({ length: 12 }, (_, i) => row(i + 1, 1 + i * 0.5, 'finished'))
    serve({ activity: many })
    mount([])
    const list = await screen.findByRole('list', { name: 'Today, newest first' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(8)
    await userEvent.click(screen.getByRole('button', { name: 'Show all 12' }))
    expect(within(list).getAllByRole('listitem')).toHaveLength(12)
  })
  it('has no serious accessibility violations', async () => {
    serve({ activity: rows })
    const { view } = mount([torrent(A, { name: 'Severance', size: 1000, done: 500, downRate: 100 })], [item({ kind: 'torrent_error', actions: ['recheck', 'remove'], reason: 'Has an error: Unregistered torrent' })])
    await screen.findByRole('list', { name: 'Today, newest first' })
    expect(await seriousViolations(view.container)).toEqual([])
  })
})

describe('waiting for you', () => {
  it('says "Nothing needs you." when nothing does', async () => {
    serve()
    mount([])
    expect(await screen.findAllByText('Nothing needs you.')).toHaveLength(2)
  })

  it('a failed torrent offers its own two actions, one of them strongest, in plain words', async () => {
    serve()
    mount([torrent(A, { name: 'Bad.mkv', status: 'error', message: 'Tracker: [Failure reason "Unregistered torrent"]' })], [item({ kind: 'torrent_error', name: 'Bad.mkv', actions: ['recheck', 'remove'], reason: 'Has an error: Tracker: [x]' })])
    const card = (await screen.findByText('Bad.mkv has a problem')).closest('li')!
    expect(within(card).getByText('The tracker no longer lists this torrent.')).toBeTruthy()
    expect(within(card).queryByText(/Failure reason/)).toBeNull()
    const check = within(card).getByRole('button', { name: 'Check it again' })
    expect(check.className).not.toContain('ghost')
    expect(within(card).getByRole('button', { name: 'Remove' }).className).toContain('danger-text')
    await userEvent.click(check)
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'recheck', hashes: [A] }]))
  })

  it('a failed move offers Try again and Move to', async () => {
    serve()
    mount([torrent(A, { name: 'Moved.mkv', complete: true, status: 'seeding' })], [item({ kind: 'move_failed', name: 'Moved.mkv', actions: ['retry', 'moveTo'], reason: 'The folder is full.' })])
    const card = (await screen.findByText("Couldn't move Moved.mkv")).closest('li')!
    expect(within(card).getByText('The folder is full.')).toBeTruthy()
    await userEvent.click(within(card).getByRole('button', { name: 'Move to…' }))
    expect(await screen.findByRole('dialog', { name: 'Move 1 torrent' })).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    await userEvent.click(within(card).getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'retry', hashes: [A] }]))
  })

  it('several cards that can only be removed get one row to remove them together, and it still asks first', async () => {
    serve()
    const B2 = 'B'.repeat(40)
    mount(
      [torrent(A, { name: 'One.mkv', status: 'error' }), torrent(B2, { name: 'Two.mkv', status: 'error' })],
      [
        item({ kind: 'torrent_error', hash: A, name: 'One.mkv', actions: ['remove'], reason: 'Has an error: Tracker: [x]' }),
        item({ kind: 'torrent_error', hash: B2, name: 'Two.mkv', actions: ['remove'], reason: 'Has an error: Tracker: [x]' }),
      ],
    )
    const row = await screen.findByRole('group', { name: 'All torrents their tracker dropped' })
    expect(within(row).getByText('2 can only be removed')).toBeTruthy()
    await userEvent.click(within(row).getByRole('button', { name: 'Remove all and delete files' }))
    const dlg = await screen.findByRole('dialog', { name: 'Remove 2 torrents?' })
    expect(actionBodies()).toEqual([])
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove and delete data' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'remove', hashes: [A, B2], withData: true }]))
  })

  it('"Remove and delete files" opens the same question with deleting ticked, and still asks first', async () => {
    serve()
    mount([torrent(A, { name: 'Bad.mkv', status: 'error' })], [item({ kind: 'torrent_error', name: 'Bad.mkv', actions: ['recheck', 'remove'], reason: 'Has an error: x' })])
    const btn = await screen.findByRole('button', { name: 'Remove and delete files' })
    expect(btn.className).toContain('danger-text')
    await userEvent.click(btn)
    const dlg = await screen.findByRole('dialog', { name: 'Remove 1 torrent?' })
    expect((within(dlg).getByRole('checkbox', { name: 'Also delete its data' }) as HTMLInputElement).checked).toBe(true)
    expect(within(dlg).getByText(/can't be undone/)).toBeTruthy()
    expect(actionBodies()).toEqual([])
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove and delete data' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'remove', hashes: [A], withData: true }]))
  })

  it('remove asks first, then sends', async () => {
    serve()
    mount([torrent(A, { name: 'Bad.mkv', status: 'error' })], [item({ kind: 'torrent_error', name: 'Bad.mkv', actions: ['recheck', 'remove'], reason: 'Has an error: x' })])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove' }))
    const dlg = await screen.findByRole('dialog', { name: 'Remove 1 torrent?' })
    expect(actionBodies()).toEqual([])
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove 1 torrent' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'remove', hashes: [A], withData: false }]))
  })

  it('an unfiled torrent shows the labels in use as one-click buttons, most used first; a click labels it and offers Undo', async () => {
    serve({ actions: { ids: ['1'], undoTokens: { [A]: 'tok' } } })
    const lib = [
      torrent(A, { name: 'Severance.S03E04', complete: true, status: 'seeding' }),
      ...['TV', 'TV', 'TV', 'Movies', 'Movies', 'Music', 'Docs'].map((l, i) => torrent(`x${i}`, { name: `x${i}`, label: l, complete: true, status: 'seeding' })),
    ]
    mount(lib, [item({})])
    const card = (await screen.findByText('Severance.S03E04 has no label yet')).closest('li')!
    const buttons = within(card).getAllByRole('button').map((b) => b.textContent)
    expect(buttons.slice(0, 2)).toEqual(['TV', 'Movies'])
    expect(buttons).toHaveLength(4) // three labels and More
    expect(buttons[3]).toBe('More…')
    await userEvent.click(within(card).getByRole('button', { name: 'TV' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'label', hashes: [A], label: 'TV' }]))
    expect(await screen.findByRole('button', { name: 'Undo' })).toBeTruthy()
    expect(screen.getByText(/Labelled TV/)).toBeTruthy()
  })

  it('"More…" opens the label picker', async () => {
    serve()
    mount([torrent(A, { complete: true, status: 'seeding' }), torrent('x', { label: 'TV', complete: true, status: 'seeding' })], [item({})])
    await userEvent.click(await screen.findByRole('button', { name: 'More…' }))
    expect(await screen.findByRole('dialog', { name: 'Label 1 torrent' })).toBeTruthy()
  })

  it('an item with no actions still renders, with a link to its torrent', async () => {
    serve()
    mount([torrent(A, { name: 'Odd' })], [item({ kind: 'something_new', name: 'Odd', reason: 'Something to look at', actions: null })])
    const card = (await screen.findByText('Something to look at')).closest('li')!
    expect(within(card).getByRole('link', { name: 'Odd' }).getAttribute('href')).toBe(`/torrents/${A}`)
    expect(within(card).queryAllByRole('button')).toHaveLength(0)
  })

  it('rtorrent and disk items have no buttons and no torrent link', async () => {
    serve()
    mount([], [
      item({ kind: 'rtorrent_unreachable', hash: '', name: '', reason: "rtorrent hasn't answered for 40 s", actions: [] }),
      item({ kind: 'disk_low', hash: '', name: '/data', reason: 'The disk holding /data is 96% full', actions: [] }),
    ])
    const rt = (await screen.findByText("rtorrent isn't answering")).closest('li')!
    expect(within(rt).getByText("rtorrent hasn't answered for 40 s")).toBeTruthy()
    expect(within(rt).queryAllByRole('button')).toHaveLength(0)
    expect(within(rt).queryAllByRole('link')).toHaveLength(0)
    expect(screen.getByText('A disk is nearly full')).toBeTruthy()
  })

  it('shows five cards and the rest behind "Show all"', async () => {
    serve()
    const items = Array.from({ length: 8 }, (_, i) => item({ hash: String(i).repeat(40), name: `T${i}`, actions: null }))
    mount([], items)
    await screen.findByText('T0 has no label yet')
    expect(document.querySelectorAll('.wait')).toHaveLength(5)
    await userEvent.click(screen.getByRole('button', { name: 'Show all 8' }))
    expect(document.querySelectorAll('.wait')).toHaveLength(8)
  })

  it('has no serious accessibility violations with every kind waiting', async () => {
    serve()
    const { view } = mount(
      [torrent(A, { name: 'One', status: 'error', message: 'x' }), torrent(B, { name: 'Two', complete: true, status: 'seeding' }), torrent(C, { name: 'Three', complete: true, status: 'seeding', label: 'TV' })],
      [
        item({ kind: 'torrent_error', hash: A, name: 'One', actions: ['recheck', 'remove'], reason: 'Has an error: x' }),
        item({ kind: 'unfiled', hash: B, name: 'Two', actions: ['label'] }),
        item({ kind: 'move_failed', hash: C, name: 'Three', actions: ['retry', 'moveTo'], reason: 'No room.' }),
        item({ kind: 'rtorrent_unreachable', hash: '', name: '', actions: [], reason: "rtorrent hasn't answered for 40 s" }),
        item({ kind: 'disk_low', hash: '', name: '/data', actions: null, reason: 'The disk holding /data is 96% full' }),
      ],
    )
    await screen.findByText("Couldn't move Three")
    expect(await seriousViolations(view.container)).toEqual([])
  })
})

describe('arriving', () => {
  it('lands a download from its rate, or says "Waiting for peers" instead of a made-up time', async () => {
    serve()
    mount([
      torrent(A, { name: 'Fast', size: 1000, done: 500, downRate: 10 }),
      torrent(B, { name: 'Stuck', size: 1000, done: 100, downRate: 0 }),
    ])
    const fast = (await screen.findByRole('link', { name: 'Fast' })).closest('li')!
    expect(within(fast).getByText(/50% · lands /)).toBeTruthy()
    const stuck = screen.getByRole('link', { name: 'Stuck' }).closest('li')!
    expect(within(stuck).getByText(/10% · Waiting for peers/)).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Open in Torrents' }).getAttribute('href')).toBe('/torrents?filter=arriving')
  })
  it('caps the list at five and links to the filtered list', async () => {
    serve()
    mount(Array.from({ length: 9 }, (_, i) => torrent(`t${i}`, { name: `D${i}`, size: 1000, done: 10 * i, downRate: 5 })))
    await screen.findByRole('link', { name: 'See all 9 arriving' })
    expect(document.querySelectorAll('.arr')).toHaveLength(5)
  })
  it('says what to do when nothing is arriving', async () => {
    serve()
    mount([])
    expect(await screen.findByText(/Nothing is arriving/)).toBeTruthy()
  })
})

describe('loading and failing', () => {
  it('shows skeletons shaped like the content, never a Loading text', async () => {
    fetchMock.mockImplementation(() => new Promise(() => {}))
    const { view } = mount(null)
    expect(view.container.querySelectorAll('.sk, .stat.sk').length).toBeGreaterThan(3)
    expect(screen.queryByText(/Loading/)).toBeNull()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('when /api/home fails, says so with a retry, and the live parts still work', async () => {
    let fail = true
    serve({ activity: [row(1, 1, 'added'), row(2, 2, 'finished'), row(3, 3, 'finished')], home: () => (fail ? reply({ error: 'Something went wrong.' }, 500) : reply(homeBody())) })
    const { view } = mount([torrent(A, { name: 'Live one', size: 1000, done: 500, downRate: 10 })], [item({ kind: 'move_failed', name: 'Live one', actions: ['retry'], reason: 'No room.' })])
    const alert = await screen.findByText(/Couldn't load today's numbers/)
    expect(alert).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Live one' })).toBeTruthy() // arriving, from the stream
    expect(screen.getByText("Couldn't move Live one")).toBeTruthy() // waiting, from the stream
    expect(await seriousViolations(view.container)).toEqual([])
    fail = false
    await userEvent.click(screen.getAllByRole('button', { name: 'Try again' }).find((b) => b.closest('.notice-inline'))!)
    await waitFor(() => expect(screen.queryByText(/Couldn't load today's numbers/)).toBeNull())
    expect(await screen.findByText('1 added and 2 finished since midnight')).toBeTruthy()
  })

  it('rtorrent not answering: the last known state still shows, and the page is accessible', async () => {
    serve()
    const { view } = mount([torrent(A, { name: 'Last known', size: 1000, done: 500, downRate: 10 })], [
      item({ kind: 'rtorrent_unreachable', hash: '', name: '', actions: [], reason: "rtorrent hasn't answered for 40 s" }),
    ])
    act(() => es.emit('patch', patch(2, { rtOK: false, lastOKAt: 1 })))
    expect(await screen.findByText("rtorrent isn't answering")).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Last known' })).toBeTruthy()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('first run: no torrents, no activity, no disk reading', async () => {
    serve({ home: homeBody({ disks: [], today: { added: 0, finished: 0 }, week: Array.from({ length: 7 }, (_, i) => ({ day: `2026-11-${19 + i}`, finished: 0, bytes: 0 })) }) })
    const { view } = mount([])
    expect(await screen.findByText('0 added and 0 finished since midnight')).toBeTruthy()
    expect(screen.getByText(/Nothing yet today/)).toBeTruthy()
    expect(screen.getByText('No disk is being watched')).toBeTruthy()
    expect(screen.getByText('Nothing has finished in the last 7 days.')).toBeTruthy()
    expect(await seriousViolations(view.container)).toEqual([])
  })
})

describe('the disk card', () => {
  it('shows the fullest disk and says how many others there are', async () => {
    const more = [{ ...disks[0], path: '/a', paths: ['/a'], usedPercent: 40, free: 600 * 1024 ** 3 }, { ...disks[0], path: '/b', paths: ['/b'], usedPercent: 93, free: 70 * 1024 ** 3, state: 'low' }, disks[0]]
    serve({ home: homeBody({ disks: more }) })
    mount([])
    const card = await screen.findByRole('group', { name: 'Disk' })
    await waitFor(() => expect(within(card).getByText(/93% of /)).toBeTruthy())
    expect(within(card).getByText(/and 2 other disks/)).toBeTruthy()
  })
})

describe('staying cheap', () => {
  it('a live patch to an unrelated torrent does not re-render the dial or the week', async () => {
    serve({ activity: [row(1, 1, 'finished')] })
    const calls: string[] = []
    probe.home = (part) => calls.push(part)
    const list = Array.from({ length: 300 }, (_, i) => torrent(`t${i}`, { name: `T${i}`, status: 'seeding', complete: true, label: 'TV' }))
    mount(list)
    await screen.findByRole('list', { name: 'Today, newest first' })
    await screen.findByRole('heading', { name: 'This week' })
    await act(async () => {})
    expect(calls.filter((c) => c === 'dial').length).toBeGreaterThan(0)
    expect(calls.filter((c) => c === 'week').length).toBeGreaterThan(0)
    calls.length = 0
    act(() => es.emit('patch', patch(2, { upsert: [{ ...list[7], upRate: 999 }] })))
    act(() => es.emit('patch', patch(3, { upsert: [{ ...list[8], upRate: 5 }] })))
    expect(calls).toEqual([])
  })
})

describe('a very large day', () => {
  // Pages of 200, newest first, all from today: the screen reads five and stops.
  const page = (before: number) => {
    const top = before || 10_000
    return { items: Array.from({ length: 200 }, (_, i) => ({ ...row(top - i, 5, 'finished'), id: top - i })), next: top - 200 }
  }
  it('counts from the server, not from the rows it read, and says the rows are cut short', async () => {
    serve({ activityPage: page, home: homeBody({ today: { added: 1500, finished: 3200 } }) })
    mount([])
    expect(await screen.findByText('1,500 added and 3,200 finished since midnight')).toBeTruthy()
    expect(within(screen.getByRole('group', { name: 'Added today' })).getByText('1,500')).toBeTruthy()
    expect(await screen.findByText(/Showing the latest 1,000 of 4,700/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Show all 4,700' })).toBeTruthy()
    expect(fetchMock.mock.calls.filter((c) => String(c[0]).startsWith('/api/activity'))).toHaveLength(5)
  })
  it('asks the server for the count from the browser\'s own midnight', async () => {
    serve()
    mount([])
    await screen.findByText(/since midnight/)
    const call = fetchMock.mock.calls.map((c) => String(c[0])).find((u) => u.startsWith('/api/home'))!
    expect(call).toBe(`/api/home?tz=${encodeURIComponent(Intl.DateTimeFormat().resolvedOptions().timeZone)}&since=${midnight()}`)
  })
  it('says nothing about a cut when the whole day was read', async () => {
    serve({ activity: [row(1, 1, 'finished')] })
    mount([])
    await screen.findByRole('list', { name: 'Today, newest first' })
    expect(screen.queryByText(/Showing the latest/)).toBeNull()
  })
})

describe('plain words for a tracker message', () => {
  it('a message nobody has a sentence for is not the main line; the card says the tracker reported a problem', async () => {
    serve()
    mount([torrent(A, { name: 'Odd.mkv', status: 'error', message: 'Tracker: [Zorp quux 0x7f]' })], [item({ kind: 'torrent_error', name: 'Odd.mkv', actions: ['recheck', 'remove'], reason: 'Has an error: Tracker: [Zorp quux 0x7f]' })])
    const card = (await screen.findByText('Odd.mkv has a problem')).closest('li')!
    expect(within(card).getByText('The tracker reported a problem.')).toBeTruthy()
    expect(within(card).queryByText(/Zorp/)).toBeNull()
  })
})

describe('an action is sent once', () => {
  it('a double click on "Check it again" sends one request, and the card\'s buttons are disabled while it is busy', async () => {
    let finish: () => void = () => {}
    serve({ actions: () => new Promise<Response>((res) => (finish = () => res(reply({ ids: ['1'] }, 202)))) })
    mount([torrent(A, { name: 'Bad.mkv', status: 'error' })], [item({ kind: 'torrent_error', name: 'Bad.mkv', actions: ['recheck', 'remove'], reason: 'Has an error: x' })])
    const card = (await screen.findByText('Bad.mkv has a problem')).closest('li')!
    await userEvent.dblClick(within(card).getByRole('button', { name: 'Check it again' }))
    expect(actionBodies()).toHaveLength(1)
    for (const b of within(card).getAllByRole('button')) expect((b as HTMLButtonElement).disabled).toBe(true)
    expect(within(card).getByRole('status').textContent).toBe('Working on it')
    await act(async () => finish())
  })
  it('a label button sends once on a double click', async () => {
    serve({ actions: () => new Promise<Response>(() => {}) })
    mount([torrent(A, { name: 'Two', complete: true, status: 'seeding' }), torrent('x', { label: 'TV', complete: true, status: 'seeding' })], [item({})])
    await userEvent.dblClick(await screen.findByRole('button', { name: 'TV' }))
    expect(actionBodies()).toHaveLength(1)
  })
})

describe('which button is filled', () => {
  const filled = (card: HTMLElement) => within(card).getAllByRole('button').filter((b) => !/ghost|txt/.test(b.className)).map((b) => b.textContent)
  const cardFor = async (actions: string[]) => {
    serve()
    mount([torrent(A, { name: 'Thing', complete: true, status: 'seeding', label: 'TV' })], [item({ kind: 'novel', name: 'Thing', actions, reason: 'r' })])
    return (await screen.findByText('Thing')).closest('li') as HTMLElement
  }
  it('Remove alone is never filled: nothing on the card is', async () => {
    expect(filled(await cardFor(['remove']))).toEqual([])
  })
  it('Move to alone is the filled one', async () => {
    expect(filled(await cardFor(['moveTo']))).toEqual(['Move to…'])
  })
  it('Move to beside Remove: Move to is filled, Remove is not', async () => {
    expect(filled(await cardFor(['remove', 'moveTo']))).toEqual(['Move to…'])
  })
  it('a check beside a label fills only the check', async () => {
    expect(filled(await cardFor(['recheck', 'label']))).toEqual(['Check it again'])
  })
})

describe('the day rolling over', () => {
  it('asks again with the new midnight when the local day changes, with no reload', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    try {
      vi.setSystemTime(new Date(2026, 10, 25, 23, 59, 30))
      serve()
      mount([])
      await act(async () => {})
      const sinces = () => fetchMock.mock.calls.map((c) => String(c[0])).filter((u) => u.startsWith('/api/home')).map((u) => Number(u.split('since=')[1]))
      expect(new Set(sinces())).toEqual(new Set([new Date(2026, 10, 25).getTime() / 1000]))
      await act(async () => {
        vi.advanceTimersByTime(61_000)
      })
      expect(sinces()).toContain(new Date(2026, 10, 26).getTime() / 1000)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('a rule waiting for you', () => {
  const rule = (o: Partial<NonNullable<AttentionItem['rule']>> = {}, action = 'removeData') => ({ id: 7, action, count: 12, size: 5 * 1024 ** 3, diskFrom: 89, diskTo: 88, fingerprint: 'fp-1', ...o })
  const ruleItem = (r = rule(), o: Partial<AttentionItem> = {}): AttentionItem => ({
    kind: 'rule', hash: '', name: 'Old TV', reason: 'Finished torrents older than 30 days', since: 0, actions: null, rule: r, ...o,
  })
  const posts = (path: string) => fetchMock.mock.calls.filter((c) => c[0] === path)
  const withRules = (extra: Record<string, () => Response> = {}) => {
    serve()
    const base = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      const f = extra[url]
      return f ? f() : base(url, init)
    })
  }

  it('shows a rule card with its count, size and action', async () => {
    serve()
    mount([], [ruleItem()])
    const card = (await screen.findByText('Old TV')).closest('li')!
    expect(within(card).getByText(/Finished torrents older than 30 days/)).toBeTruthy()
    expect(within(card).getByText(/5\.0 GB/)).toBeTruthy()
    const remove = within(card).getByRole('button', { name: 'Remove them and delete files' })
    // Quiet on the card, like every other removal on this panel; the confirmation carries the red.
    expect(remove.className).toContain('danger-text')
    expect(remove.className).not.toMatch(/(^| )danger( |$)/)
    expect(within(card).getByRole('button', { name: 'Not now' })).toBeTruthy()
  })
  it('gives the rule card a tile with a background', async () => {
    serve()
    mount([], [ruleItem()])
    const tile = (await screen.findByText('Old TV')).closest('li')!.querySelector('.av') as HTMLElement
    expect(tile.style.background).not.toBe('')
    expect(tile.textContent).toBe('O')
  })
  it('says what the click buys', async () => {
    serve()
    mount([], [ruleItem(), ruleItem(rule({ id: 8, diskFrom: 89, diskTo: 89 }), { name: 'Same' }), ruleItem(rule({ id: 9, diskFrom: 0, diskTo: 0 }), { name: 'Quiet' })])
    expect(await screen.findByText(/disk goes from 89% to 88% full/)).toBeTruthy()
    expect(screen.getByText(/disk stays at 89% full/)).toBeTruthy()
    const quiet = screen.getByText('Quiet').closest('li')!
    expect(quiet.textContent).not.toMatch(/disk/)
  })
  it('confirms before running a rule and says what will be deleted', async () => {
    withRules({ '/api/rules/7/run': () => reply({ ids: ['a'], count: 12, skipped: 0 }) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    const dialog = await screen.findByRole('dialog', { name: 'Remove 12 torrents?' })
    expect(within(dialog).getByText(/This can't be undone/)).toBeTruthy()
    expect(within(dialog).getByText(/Finished torrents older than 30 days/)).toBeTruthy()
    expect(posts('/api/rules/7/run')).toHaveLength(0)
    const confirm = within(dialog).getByRole('button', { name: /^Remove/ })
    expect(confirm.className).toContain('danger')
    await userEvent.click(confirm)
    await waitFor(() => expect(posts('/api/rules/7/run')).toHaveLength(1))
    expect(JSON.parse(posts('/api/rules/7/run')[0][1].body)).toEqual({ fingerprint: 'fp-1' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })
  it('hides the card as soon as the run succeeds, before the list refreshes', async () => {
    withRules({ '/api/rules/7/run': () => reply({ ids: ['a'], count: 12, skipped: 0 }) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: /^Remove/ }))
    await waitFor(() => expect(screen.queryByText('Old TV')).toBeNull())
  })
  it('skips a rule item that carries no rule', async () => {
    serve()
    mount([], [ruleItem(rule(), { rule: undefined, name: 'Ghost' })])
    expect((await screen.findAllByText('Nothing needs you.')).length).toBeGreaterThan(0)
    expect(screen.queryByText('Ghost')).toBeNull()
  })
  it('reports how many were removed and skipped', async () => {
    withRules({ '/api/rules/7/run': () => reply({ ids: ['a'], count: 11, skipped: 1 }) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: /^Remove/ }))
    expect(await screen.findByText('Removing 11 torrents. 1 skipped.')).toBeTruthy()
  })
  it('says when nothing matched any more', async () => {
    withRules({ '/api/rules/7/run': () => reply({ ids: [], count: 0, skipped: 0 }) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: /^Remove/ }))
    expect(await screen.findByText('Nothing matched any more.')).toBeTruthy()
  })
  it('closes on a changed list and says so, so the next click uses the fresh card', async () => {
    withRules({ '/api/rules/7/run': () => reply({ error: 'The list changed. Look again.' }, 409) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(within(dialog).getByRole('button', { name: /^Remove/ }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(await screen.findByText('The list changed. Look again.')).toBeTruthy()
    // The card stays, so the person can look again.
    expect(screen.getByText('Old TV')).toBeTruthy()
  })
  it('keeps the dialog open on other failures', async () => {
    withRules({ '/api/rules/7/run': () => reply({ error: 'Something went wrong.' }, 500) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Remove them and delete files' }))
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(within(dialog).getByRole('button', { name: /^Remove/ }))
    expect(await within(dialog).findByText('Something went wrong.')).toBeTruthy()
    expect(screen.getByRole('dialog')).toBeTruthy()
  })
  it('uses Stop wording and a plain confirm for stopping', async () => {
    serve()
    mount([], [ruleItem(rule({ action: 'stop', count: 1 }))])
    await userEvent.click(await screen.findByRole('button', { name: 'Stop them' }))
    const dialog = await screen.findByRole('dialog', { name: 'Stop 1 torrent?' })
    expect(within(dialog).queryByText(/can't be undone/)).toBeNull()
    expect(within(dialog).getByRole('button', { name: /^Stop/ }).className).not.toContain('danger')
  })
  it('hides the card on Not now', async () => {
    let release: () => void = () => {}
    const gate = new Promise<void>((r) => (release = r))
    serve()
    const base = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/rules/7/snooze') {
        await gate
        return new Response(null, { status: 204 })
      }
      return base(url, init)
    })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
    expect(screen.queryByText('Old TV')).toBeNull()
    expect(JSON.parse(posts('/api/rules/7/snooze')[0][1].body)).toEqual({ fingerprint: 'fp-1' })
    release()
  })
  it('brings the card back with a toast when Not now fails', async () => {
    withRules({ '/api/rules/7/snooze': () => reply({ error: 'No.' }, 500) })
    mount([], [ruleItem()])
    await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
    expect(await screen.findByText('Old TV')).toBeTruthy()
    expect(await screen.findByText(/Couldn't put Old TV off/)).toBeTruthy()
  })
  it('links Review to the saved filter', async () => {
    serve()
    mount([], [ruleItem()])
    const link = await screen.findByRole('link', { name: 'Review' })
    expect(link.getAttribute('href')).toMatch(/\/torrents\?saved=7$/)
  })
  it('keeps rule cards out of the Remove all row', async () => {
    serve()
    mount([torrent(A, { name: 'One' }), torrent(B, { name: 'Two' })], [
      ruleItem(rule(), { actions: ['remove'] }),
      item({ kind: 'torrent_error', hash: A, name: 'One', actions: ['remove'] }),
      item({ kind: 'torrent_error', hash: B, name: 'Two', actions: ['remove'] }),
    ])
    expect(await screen.findByText('2 can only be removed')).toBeTruthy()
  })
})

describe('with qBittorrent', () => {
  const down = item({ kind: 'rtorrent_unreachable', hash: '', name: '', actions: null, reason: "qBittorrent hasn't answered." })
  it("does not count the not-answering item while the sign-in is refused, in the stat or the heading", async () => {
    serve()
    mount([], [down], true, 'signin_refused')
    const stat = await screen.findByRole('group', { name: 'Waiting for you' })
    expect(within(stat).getByText('Nothing needs you.')).toBeTruthy()
    expect(within(stat).getByText('0')).toBeTruthy()
  })
  it('counts it when the sign-in was not refused', async () => {
    serve()
    mount([], [down], true)
    const stat = await screen.findByRole('group', { name: 'Waiting for you' })
    expect(within(stat).getByText('1')).toBeTruthy()
  })
  it('offers neither Move to… nor Try again on a failed move', async () => {
    serve()
    mount([torrent(A, { name: 'Moved.mkv', complete: true, status: 'seeding' })], [item({ kind: 'move_failed', name: 'Moved.mkv', actions: ['retry', 'moveTo', 'remove'], reason: 'The folder is full.' })], true)
    const card = (await screen.findByText(/Moved.mkv/)).closest('li')!
    expect(within(card).queryByRole('button', { name: 'Move to…' })).toBeNull()
    expect(within(card).queryByRole('button', { name: 'Try again' })).toBeNull()
    expect(within(card).getByRole('button', { name: 'Remove' })).toBeTruthy()
  })
  it('has no Disk card, and the other three stay', async () => {
    serve()
    mount([], [], true)
    await screen.findByRole('group', { name: 'Added today' })
    expect(screen.queryByRole('group', { name: 'Disk' })).toBeNull()
    expect(screen.getByRole('group', { name: 'Arriving now' })).toBeTruthy()
    expect(document.querySelector('.stats.three')).toBeTruthy()
  })
  it("doesn't mention a disk when the numbers can't load", async () => {
    serve({ home: () => reply({ error: 'x' }, 500) })
    mount([], [], true)
    expect(await screen.findByText("Couldn't load today's numbers, the week. What is arriving and what needs you below is still live.")).toBeTruthy()
  })
})
