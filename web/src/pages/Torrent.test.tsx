import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Routes } from '../app/routes'
import { ClientProvider } from '../lib/client'
import { LiveProvider, LiveStore } from '../lib/live'
import { probe } from '../lib/probe'
import type { Torrent as T } from '../lib/types'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, patch, QBIT, snapshot, torrent } from '../test/fakes'

const fetchMock = vi.fn()
let store: LiveStore
let es: FakeEventSource
let location: ReturnType<typeof memoryLocation>

const reply = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const DISK = { path: '/d', total: 16e12, free: 14.3 * 1024 ** 4, checkedAt: 1, usedPercent: 10, state: 'ok' }
interface Routes {
  home?: () => Response | Promise<Response>
  activity?: (url: string) => Response | Promise<Response>
  files?: () => Response | Promise<Response>
  peers?: () => Response | Promise<Response>
  trackers?: () => Response | Promise<Response>
  info?: () => Response | Promise<Response>
  file?: () => Response | Promise<Response>
}
function serve(r: Routes = {}) {
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    if (url === '/api/home') return r.home ? r.home() : reply({ attention: [], disks: [DISK] })
    if (url.startsWith('/api/activity')) return r.activity ? r.activity(url) : reply({ items: [], next: 0 })
    if (url.endsWith('/files')) return r.files ? r.files() : reply([{ path: 'a/b.mkv', size: 2048, done: 1024, priority: 1 }])
    if (url.endsWith('/peers')) return r.peers ? r.peers() : reply([{ address: '10.0.0.1:5000', client: 'qBit', downRate: 100, upRate: 0, progress: 50 }])
    if (url.endsWith('/trackers')) return r.trackers ? r.trackers() : reply([{ url: 'https://tr.example/announce', enabled: true, seeders: 4, leechers: 2, lastAnnounce: 1, message: '' }])
    if (url.endsWith('/info')) return r.info ? r.info() : reply({ comment: 'https://tr.example/t/9', private: false, created: 1700000000, downloaded: 4096 })
    if (url.endsWith('/file')) return r.file ? r.file() : new Response('d4:infoe', { status: 200 })
    if (url === '/api/actions') return reply({ ids: ['1'] }, 202)
    if (url === '/api/mover') return reply({ enabled: false, base: '', overrides: null, ready: true })
    throw new Error(`unexpected ${init?.method ?? 'GET'} ${url}`)
  })
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  serve()
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  probe.detail = undefined
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(hash: string, list?: T[], qbit = false) {
  location = memoryLocation({ path: `/torrents/${hash}`, record: true })
  const page = (
    <Router hook={location.hook}>
      <LiveProvider store={store}>
        <Routes />
      </LiveProvider>
    </Router>
  )
  const view = render(qbit ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
  es = FakeEventSource.all[0]
  if (list) send(snapshot(list))
  return view
}
const send = (m: ReturnType<typeof snapshot>) => act(() => es.emit('snapshot', m))
const health = () => screen.getByRole('region', { name: 'Health' })
const row = (label: string) => within(health()).getAllByRole('listitem').find((li) => within(li).queryByText(label, { selector: 'b' }))!
const calls = (suffix: string) => fetchMock.mock.calls.filter((c) => String(c[0]).endsWith(suffix))
const actionBodies = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/actions').map((c) => JSON.parse(c[1].body))
const group = () => screen.getByRole('group', { name: 'Actions for this torrent' })

const healthy = () => torrent('h1', { name: 'Slow Horses', dir: '/d', status: 'seeding', complete: true, done: 100, size: 100, downRate: 0, upRate: 5, peers: 12, message: '' })

describe('health rows', () => {
  it('a healthy torrent: tracker, files, peers and disk, none tinted', async () => {
    mount('h1', [healthy()])
    expect(screen.getByRole('heading', { level: 1, name: 'Slow Horses' })).toBeTruthy()
    expect(within(row('Tracker')).getByText('Announcing, no errors')).toBeTruthy()
    expect(within(row('Files')).getByText(/All of it is here/)).toBeTruthy()
    expect(within(row('Peers')).getByText(/12 connected/)).toBeTruthy()
    expect(await within(row('Disk')).findByText(/14\.3 TB free where it saves/)).toBeTruthy()
    expect(health().querySelectorAll('[data-warn]')).toHaveLength(0)
    expect(within(health()).getByText('All good')).toBeTruthy()
  })
  it('a tracker message with no sentence of its own reads "reported a problem", with the tracker\'s words as detail', () => {
    mount('h1', [{ ...healthy(), message: 'Tracker: [Zorp quux]' }])
    const r = row('Tracker')
    expect(within(r).getByText('The tracker reported a problem.')).toBeTruthy()
    expect(within(r).getByText('Tracker: [Zorp quux]').tagName).toBe('SMALL')
  })
  it('a tracker error tints the Tracker row and says what the tracker said', () => {
    mount('h1', [{ ...healthy(), message: 'Tracker: unregistered torrent' }])
    const r = row('Tracker')
    expect(r.hasAttribute('data-warn')).toBe(true)
    expect(within(r).getByText('The tracker no longer lists this torrent.')).toBeTruthy()
    expect(within(r).getByText('Tracker: unregistered torrent')).toBeTruthy() // the tracker's own words, kept as detail
    expect(within(r).getByText('Needs attention', { exact: false })).toBeTruthy() // not colour alone
    expect(health().querySelectorAll('[data-warn]')).toHaveLength(1)
    expect(within(health()).getByText('1 needs attention')).toBeTruthy()
  })
  it('a moving torrent shows Moving in Health, pauses the header actions and says why on the page', () => {
    mount('h1', [{ ...healthy(), status: 'moving' }])
    expect(within(row('Move')).getByText(/Moving/)).toBeTruthy()
    for (const n of ['Stop', 'Label', 'Move to…', 'Recheck', 'Remove']) {
      expect(within(group()).getByRole('button', { name: n }).getAttribute('aria-disabled')).toBe('true')
    }
    expect(screen.getByText('Actions are paused while Agos moves this torrent.')).toBeTruthy()
  })
  it('a move that ends turns the actions back on by itself', () => {
    mount('h1', [{ ...healthy(), status: 'moving' }])
    act(() => es.emit('patch', patch(2, { upsert: [healthy()] })))
    expect(within(group()).getByRole('button', { name: 'Remove' }).getAttribute('aria-disabled')).toBeNull()
    expect(screen.queryByText('Actions are paused while Agos moves this torrent.')).toBeNull()
    expect(within(health()).queryByText('Move', { selector: 'b' })).toBeNull()
  })
  it('a stopped, complete torrent says Stopped, not Seeding', () => {
    mount('h1', [{ ...healthy(), status: 'stopped', active: false, upRate: 0 }])
    const card = screen.getByRole('region', { name: 'Upload' })
    expect(within(card).getByText('Stopped')).toBeTruthy()
    expect(within(card).queryByText('Seeding')).toBeNull()
  })
  it('a download with nobody to get it from is tinted; a low disk is tinted', async () => {
    serve({ home: () => reply({ attention: [], disks: [{ ...DISK, free: 1e11, usedPercent: 99, state: 'low' }] }) })
    mount('h1', [{ ...healthy(), status: 'downloading', complete: false, done: 10, peers: 0, downRate: 0 }])
    expect(row('Peers').hasAttribute('data-warn')).toBe(true)
    await waitFor(() => expect(row('Disk').hasAttribute('data-warn')).toBe(true))
  })
  it('the disk is the one holding its folder; no match says so without tinting', async () => {
    serve({ home: () => reply({ attention: [], disks: [{ ...DISK, path: '/elsewhere' }, { ...DISK, path: '/d', free: 5 * 1024 ** 4 }, { ...DISK, path: '/d/sub', free: 1024 ** 4 }] }) })
    const view = mount('h1', [{ ...healthy(), dir: '/d/media' }])
    expect(await within(row('Disk')).findByText(/5\.0 TB free where it saves/)).toBeTruthy() // /d, not /d/sub, not /elsewhere
    view.unmount()
    cleanupAndRemount()
    serve({ home: () => reply({ attention: [], disks: [{ ...DISK, path: '/dx' }] }) })
    mount('h1', [{ ...healthy(), dir: '/d' }])
    expect(await within(row('Disk')).findByText(/No reading for this folder/)).toBeTruthy()
    expect(row('Disk').hasAttribute('data-warn')).toBe(false)
  })
  it('a second folder on the same disk finds that disk through its paths', async () => {
    serve({ home: () => reply({ attention: [], disks: [{ ...DISK, path: '/data/dl', paths: ['/data/dl', '/data/movies'], free: 7 * 1024 ** 4 }] }) })
    mount('h1', [{ ...healthy(), dir: '/data/movies/Action' }])
    expect(await within(row('Disk')).findByText(/7\.0 TB free where it saves/)).toBeTruthy()
  })
  it('/data/TV does not hold /data/TV2', async () => {
    serve({ home: () => reply({ attention: [], disks: [{ ...DISK, path: '/data/TV', paths: ['/data/TV'] }] }) })
    mount('h1', [{ ...healthy(), dir: '/data/TV2' }])
    expect(await within(row('Disk')).findByText(/No reading for this folder/)).toBeTruthy()
  })
  it('a failed read of the disks says so, without tinting', async () => {
    serve({ home: () => reply({ error: 'Something went wrong.' }, 500) })
    mount('h1', [healthy()])
    expect(await within(row('Disk')).findByText("Couldn't read the disk space")).toBeTruthy()
    expect(row('Disk').hasAttribute('data-warn')).toBe(false)
  })
  function cleanupAndRemount() {
    FakeEventSource.all = []
    store.disconnect()
    store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  }
})

describe('speed', () => {
  it('shows the header and Health from memory before any request has answered', () => {
    fetchMock.mockImplementation(() => new Promise(() => {}))
    mount('h1', [healthy()])
    expect(screen.getByRole('heading', { level: 1, name: 'Slow Horses' })).toBeTruthy()
    expect(within(row('Tracker')).getByText('Announcing, no errors')).toBeTruthy()
    expect(within(row('Peers')).getByText(/12 connected/)).toBeTruthy()
    expect(within(row('Disk')).getByText(/Reading the disk/)).toBeTruthy() // the one row that needs a request
  })
  it('a patch for a different torrent does not render this screen again', () => {
    mount('h1', [healthy(), torrent('h2')])
    let renders = 0
    probe.detail = () => renders++
    act(() => es.emit('patch', patch(2, { upsert: [{ ...store.getTorrent('h2')!, downRate: 999 }], totals: { count: 2, downloading: 1, seeding: 1, stopped: 0, errors: 0, upRate: 1, downRate: 999 } })))
    expect(renders).toBe(0)
    act(() => es.emit('patch', patch(3, { upsert: [{ ...healthy(), peers: 3 }] })))
    expect(renders).toBe(1)
    expect(within(row('Peers')).getByText(/3 connected/)).toBeTruthy()
  })
  it('shows the shape of rows while a tab waits for rtorrent', () => {
    fetchMock.mockImplementation(() => new Promise(() => {}))
    mount('h1', [healthy()])
    expect(screen.getByRole('status', { name: 'Loading files' })).toBeTruthy()
    expect(screen.queryByText(/Loading…/)).toBeNull()
  })
})

describe('tabs', () => {
  it('each tab names the panel it controls', async () => {
    mount('h1', [healthy()])
    for (const name of ['Files', 'Peers', 'Trackers']) {
      const tab = screen.getByRole('tab', { name })
      const panel = document.getElementById(tab.getAttribute('aria-controls')!)
      expect(panel?.getAttribute('role')).toBe('tabpanel')
      expect(panel?.getAttribute('aria-labelledby')).toBe(tab.id)
    }
  })
  const tab = (n: string) => screen.getByRole('tab', { name: n })
  it('are the standard tabs: one stop, arrows and Home/End move focus, Enter opens, panels are labelled', async () => {
    mount('h1', [healthy()])
    const user = userEvent.setup()
    const tabs = screen.getAllByRole('tab')
    expect(tabs.map((t) => t.textContent)).toEqual(['Files', 'Peers', 'Trackers', 'About'])
    expect(tab('Files').getAttribute('aria-selected')).toBe('true')
    expect(tabs.map((t) => t.tabIndex)).toEqual([0, -1, -1, -1])
    tab('Files').focus()
    await user.keyboard('{ArrowRight}')
    expect(document.activeElement).toBe(tab('Peers'))
    expect(tab('Files').getAttribute('aria-selected')).toBe('true') // moving is not opening
    expect(calls('/peers')).toHaveLength(0)
    await user.keyboard('{End}')
    expect(document.activeElement).toBe(tab('About'))
    await user.keyboard('{ArrowRight}')
    expect(document.activeElement).toBe(tab('Files')) // wraps
    await user.keyboard('{ArrowLeft}')
    expect(document.activeElement).toBe(tab('About'))
    await user.keyboard('{Home}')
    expect(document.activeElement).toBe(tab('Files'))
    await user.keyboard('{ArrowRight}{Enter}')
    expect(tab('Peers').getAttribute('aria-selected')).toBe('true')
    expect(tab('Files').getAttribute('aria-selected')).toBe('false')
    expect(await screen.findByText('10.0.0.1:5000')).toBeTruthy()
    const panel = screen.getByRole('tabpanel', { name: 'Peers' })
    expect(panel.hidden).toBe(false)
    expect(screen.getAllByRole('tabpanel', { hidden: true }).filter((p) => p.hidden).map((p) => p.getAttribute('aria-labelledby'))).toHaveLength(3)
  })
  it('load on first open, once', async () => {
    mount('h1', [healthy()])
    const user = userEvent.setup()
    await screen.findByText('a/b.mkv')
    expect(calls('/files')).toHaveLength(1)
    expect(calls('/peers')).toHaveLength(0)
    expect(calls('/trackers')).toHaveLength(0)
    await user.click(tab('Trackers'))
    expect(await screen.findByText('https://tr.example/announce')).toBeTruthy()
    await user.click(tab('Files'))
    await user.click(tab('Trackers'))
    expect(calls('/trackers')).toHaveLength(1)
    expect(calls('/files')).toHaveLength(1)
  })
  it('a 503 shows "rtorrent hasn\'t answered" with Retry, and Retry asks again', async () => {
    let n = 0
    serve({ files: () => (n++ === 0 ? reply({ error: "rtorrent hasn't answered" }, 503) : reply([{ path: 'x.mkv', size: 10, done: 10, priority: 1 }])) })
    mount('h1', [healthy()])
    const panel = await screen.findByRole('tabpanel', { name: 'Files' })
    expect(await within(panel).findByText("rtorrent hasn't answered")).toBeTruthy()
    await userEvent.click(within(panel).getByRole('button', { name: 'Retry' }))
    expect(await within(panel).findByText('x.mkv')).toBeTruthy()
    expect(calls('/files')).toHaveLength(2)
  })
  it('a different failure says it plainly, with Retry too', async () => {
    serve({ trackers: () => reply({ error: "rtorrent couldn't give that list." }, 502) })
    mount('h1', [healthy()])
    await userEvent.click(tab('Trackers'))
    const panel = screen.getByRole('tabpanel', { name: 'Trackers' })
    expect(await within(panel).findByText("rtorrent couldn't give that list.")).toBeTruthy()
    expect(within(panel).getByRole('button', { name: 'Retry' })).toBeTruthy()
  })
  it('a tracker with a message is tinted in the Trackers tab', async () => {
    serve({ trackers: () => reply([{ url: 'https://tr.example/a', enabled: true, seeders: 0, leechers: 0, lastAnnounce: 1, message: 'Not registered' }]) })
    mount('h1', [healthy()])
    await userEvent.click(tab('Trackers'))
    const cell = await screen.findByText('Not registered')
    expect(cell.closest('tr')!.hasAttribute('data-warn')).toBe(true)
  })
})

describe('a torrent that is not there', () => {
  it('waits with a skeleton until the first snapshot, then says it is no longer here, with a way back', async () => {
    mount('nope')
    expect(screen.getByRole('status', { name: 'Loading torrent' })).toBeTruthy()
    expect(screen.queryByText('This torrent is no longer here')).toBeNull()
    send(snapshot([healthy()]))
    expect(screen.getByRole('heading', { name: 'This torrent is no longer here' })).toBeTruthy()
    const back = screen.getByRole('link', { name: 'Back to Torrents' })
    await userEvent.click(back)
    expect(location.history!.at(-1)).toBe('/torrents')
  })
  it('makes no request for a torrent that is gone', () => {
    mount('nope', [healthy()])
    expect(calls('/files')).toHaveLength(0)
  })
  it('a torrent removed while open turns into that message', () => {
    mount('h1', [healthy()])
    act(() => es.emit('patch', patch(2, { remove: ['h1'] })))
    expect(screen.getByRole('heading', { name: 'This torrent is no longer here' })).toBeTruthy()
  })
})

describe('its story', () => {
  const rows = [
    { id: 9, at: 300, kind: 'finished', hash: 'h1', name: 'Slow Horses', detail: '1610612736' },
    { id: 8, at: 250, kind: 'finished', hash: 'other', name: 'Other', detail: '5' },
    { id: 7, at: 200, kind: 'labelled', hash: 'h1', name: 'Slow Horses', detail: 'TV' },
    { id: 6, at: 100, kind: 'added', hash: 'h1', name: 'Slow Horses', detail: 'TV' },
    { id: 5, at: 90, kind: 'rtorrent_up', hash: '', name: '', detail: '' },
  ]
  // The server filters by hash; the fake does the same.
  const forHash = (url: string) => reply({ items: rows.filter((r) => r.hash === new URL(url, 'http://x').searchParams.get('hash')), next: 0 })
  const storyCalls = () => fetchMock.mock.calls.map((c) => String(c[0])).filter((u) => u.startsWith('/api/activity'))
  it('lists only this torrent, oldest first, as sentences, and ends with where it is now', async () => {
    serve({ activity: forHash })
    mount('h1', [healthy()])
    const story = screen.getByRole('region', { name: 'Its story' })
    const steps = await within(story).findAllByRole('listitem')
    expect(steps.map((s) => s.textContent)).toEqual([
      expect.stringContaining('Added to Agos with the label TV'),
      expect.stringContaining('Labelled TV'),
      expect.stringContaining('Finished downloading, 1.5 GB'),
      expect.stringContaining('Seeding'),
    ])
    expect(story.textContent).not.toContain('1610612736')
    expect(story.textContent).not.toContain('Other')
  })
  it('makes one request, filtered by hash and kind, for any torrent', async () => {
    serve({ activity: () => reply({ items: [], next: 0 }) })
    mount('h1', [healthy()])
    expect(await screen.findByText('Added to rtorrent')).toBeTruthy() // no "added" row: a torrent Agos did not add
    const urls = storyCalls()
    expect(urls).toHaveLength(1)
    expect(urls[0]).toContain('hash=h1')
    expect(urls[0]).toContain('limit=200')
    expect(urls[0]).toContain('kinds=added%2Cfinished%2Clabelled%2Cmoved%2Cmove_failed%2Cremoved')
    expect(urls[0]).not.toContain('before=')
  })
  it('does not ask again when the torrent only starts, stops or is checked; does when it is labelled', async () => {
    serve({ activity: forHash })
    mount('h1', [healthy()])
    await screen.findByText('Finished downloading, 1.5 GB')
    expect(storyCalls()).toHaveLength(1)
    act(() => es.emit('patch', patch(2, { upsert: [{ ...healthy(), status: 'stopped', active: false }] })))
    act(() => es.emit('patch', patch(3, { upsert: [{ ...healthy(), status: 'checking', hashing: true }] })))
    act(() => es.emit('patch', patch(4, { upsert: [healthy()] })))
    await new Promise((r) => setTimeout(r, 30))
    expect(storyCalls()).toHaveLength(1)
    act(() => es.emit('patch', patch(5, { upsert: [{ ...healthy(), label: 'Movies' }] })))
    await waitFor(() => expect(storyCalls()).toHaveLength(2))
  })
  it('keeps a failed move visible and tinted', async () => {
    serve({ activity: () => reply({ items: [{ id: 1, at: 100, kind: 'move_failed', hash: 'h1', name: 'n', detail: 'The disk is full.' }], next: 0 }) })
    mount('h1', [healthy()])
    const step = (await screen.findByText("Couldn't move it. The disk is full.")).closest('li')!
    expect(step.hasAttribute('data-warn')).toBe(true)
  })
  it('falls back to when rtorrent saw it, if no "added" row exists', async () => {
    mount('h1', [{ ...healthy(), added: 1700000000 }])
    expect(await screen.findByText('Added to rtorrent')).toBeTruthy()
  })
  it('a failed request for the story says so and offers Retry, without breaking the screen', async () => {
    let n = 0
    serve({ activity: () => (n++ === 0 ? reply({ error: 'Something went wrong.' }, 500) : reply({ items: [], next: 0 })) })
    mount('h1', [healthy()])
    const story = screen.getByRole('region', { name: 'Its story' })
    await userEvent.click(await within(story).findByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(within(story).queryByRole('button', { name: 'Retry' })).toBeNull())
  })
})

describe('header actions behave as the bulk bar does for one torrent', () => {
  it('Stop sends one request and says so; a stopped torrent offers Start', async () => {
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Stop' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'stop', hashes: ['h1'] }]))
    expect(await screen.findByText('Stopped 1 torrent.')).toBeTruthy()
    act(() => es.emit('patch', patch(2, { upsert: [{ ...healthy(), status: 'stopped', active: false }] })))
    expect(within(group()).getByRole('button', { name: 'Start' })).toBeTruthy()
    expect(within(group()).queryByRole('button', { name: 'Stop' })).toBeNull()
  })
  it('Recheck', async () => {
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Recheck' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'recheck', hashes: ['h1'] }]))
    expect(await screen.findByText('Rechecked 1 torrent.')).toBeTruthy()
  })
  it('Label asks which, sends it, and the toast has Undo', async () => {
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/actions') return JSON.parse(String(init?.body)).kind === 'undo' ? reply({ ids: ['u'] }, 202) : reply({ ids: ['1'], undoTokens: { h1: 'tok' } }, 202)
      if (url === '/api/mover') return reply({ enabled: false, base: '', overrides: null, ready: true })
      if (url === '/api/home') return reply({ attention: [], disks: [] })
      if (url.startsWith('/api/activity')) return reply({ items: [], next: 0 })
      return reply([])
    })
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Label' }))
    const dlg = await screen.findByRole('dialog', { name: 'Label 1 torrent' })
    await userEvent.type(within(dlg).getByLabelText('Label'), 'TV')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Set label' }))
    expect(await screen.findByText('Labelled TV.')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(actionBodies().at(-1)).toEqual({ kind: 'undo', token: 'tok' }))
    expect(await screen.findByText('Undid the label change.')).toBeTruthy()
  })
  it('Move to… sends the folder', async () => {
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Move to…' }))
    const dlg = await screen.findByRole('dialog', { name: 'Move 1 torrent' })
    await userEvent.type(within(dlg).getByLabelText('Move to this folder'), '/data/Movies')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Move 1 torrent' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'moveTo', hashes: ['h1'], dir: '/data/Movies' }]))
    expect(await screen.findByText('Moving 1 torrent to /data/Movies.')).toBeTruthy()
  })
  it('Remove uses the "its" wording with the data box unticked, then goes back to the list with focus on its tab stop', async () => {
    mount('h1', [healthy(), torrent('h2', { name: 'Other' })])
    await userEvent.click(within(group()).getByRole('button', { name: 'Remove' }))
    const dlg = await screen.findByRole('dialog', { name: 'Remove 1 torrent?' })
    const box = within(dlg).getByRole('checkbox', { name: 'Also delete its data' }) as HTMLInputElement
    expect(box.checked).toBe(false)
    expect(within(dlg).getByText('Its files stay on the disk.')).toBeTruthy()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove 1 torrent' }))
    await waitFor(() => expect(actionBodies()).toEqual([{ kind: 'remove', hashes: ['h1'], withData: false }]))
    expect(await screen.findByText('Removing 1 torrent.')).toBeTruthy()
    expect(location.history!.at(-1)).toBe('/torrents')
    await waitFor(() => {
      const el = document.activeElement as HTMLElement
      expect(el.dataset.hash).toBeTruthy()
      expect(el.getAttribute('tabindex')).toBe('0')
    })
  })
  it('a refused Remove stays on this screen and says why', async () => {
    fetchMock.mockImplementation(async (url: string) => (url === '/api/actions' ? reply({ error: 'That torrent is being moved.' }, 409) : url === '/api/home' ? reply({ attention: [], disks: [] }) : url.startsWith('/api/activity') ? reply({ items: [], next: 0 }) : reply([])))
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Remove' }))
    const dlg = await screen.findByRole('dialog', { name: 'Remove 1 torrent?' })
    await userEvent.click(within(dlg).getByRole('button', { name: 'Remove 1 torrent' }))
    expect(await screen.findByText("Couldn't remove 1 torrent. That torrent is being moved.")).toBeTruthy()
    expect(location.history!.at(-1)).toBe('/torrents/h1')
    expect(screen.getByRole('heading', { level: 1, name: 'Slow Horses' })).toBeTruthy()
  })
  it('a refused action says why', async () => {
    fetchMock.mockImplementation(async (url: string) => (url === '/api/actions' ? reply({ error: 'That torrent is being moved.' }, 409) : url === '/api/home' ? reply({ attention: [], disks: [] }) : url.startsWith('/api/activity') ? reply({ items: [], next: 0 }) : reply([])))
    mount('h1', [healthy()])
    await userEvent.click(within(group()).getByRole('button', { name: 'Recheck' }))
    expect(await screen.findByText("Couldn't recheck 1 torrent. That torrent is being moved.")).toBeTruthy()
  })
  it('a disabled action does nothing when pressed, and stays reachable by keyboard', async () => {
    mount('h1', [{ ...healthy(), status: 'moving' }])
    const stop = within(group()).getByRole('button', { name: 'Stop' })
    stop.focus()
    expect(document.activeElement).toBe(stop)
    await userEvent.click(stop)
    expect(actionBodies()).toEqual([])
    expect(stop.getAttribute('aria-describedby')).toBeTruthy()
  })
})

describe('going from one torrent to another', () => {
  it('shows nothing of the first one: not its story, not its open tab', async () => {
    serve({
      activity: (url) => reply({ items: new URL(url, 'http://x').searchParams.get('hash') === 'h1' ? [{ id: 1, at: 100, kind: 'labelled', hash: 'h1', name: 'A', detail: 'OnlyA' }] : [], next: 0 }),
      files: () => reply([{ path: 'a/only-in-a.mkv', size: 10, done: 10, priority: 1 }]),
    })
    mount('h1', [healthy(), torrent('h2', { name: 'Second one', complete: true, status: 'seeding' })])
    expect(await screen.findByText('Labelled OnlyA')).toBeTruthy()
    await userEvent.click(screen.getByRole('tab', { name: 'Peers' }))
    expect(await screen.findByText('10.0.0.1:5000')).toBeTruthy()
    serve({ files: () => reply([{ path: 'b/only-in-b.mkv', size: 10, done: 10, priority: 1 }]) })
    act(() => location.navigate('/torrents/h2'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Second one' })).toBeTruthy()
    expect(screen.queryByText('Labelled OnlyA')).toBeNull()
    expect(screen.queryByText('10.0.0.1:5000')).toBeNull()
    expect(screen.getByRole('tab', { name: 'Files', selected: true })).toBeTruthy()
    expect(await screen.findByText('b/only-in-b.mkv')).toBeTruthy()
    expect(screen.queryByText('a/only-in-a.mkv')).toBeNull()
  })
})

describe('leaving', () => {
  it('the back link goes to the list and puts focus on its tab stop', async () => {
    mount('h1', [healthy(), torrent('h2')])
    await userEvent.click(screen.getByRole('link', { name: 'Back to Torrents' }))
    expect(location.history!.at(-1)).toBe('/torrents')
    await waitFor(() => expect((document.activeElement as HTMLElement).dataset.hash).toBeTruthy())
  })
  it('Escape goes back, but not when it only closes a dialog or leaves a field', async () => {
    mount('h1', [healthy()])
    const user = userEvent.setup()
    await user.click(within(group()).getByRole('button', { name: 'Label' }))
    await screen.findByRole('dialog')
    await user.keyboard('{Escape}')
    expect(location.history!.at(-1)).toBe('/torrents/h1')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await user.keyboard('{Escape}')
    expect(location.history!.at(-1)).toBe('/torrents')
  })
  it('lands with focus on the page, not on the old list row', () => {
    mount('h1', [healthy()])
    expect(document.activeElement).toBe(document.getElementById('main'))
  })
})

describe('the About tab', () => {
  const openAbout = async () => {
    await userEvent.click(screen.getByRole('tab', { name: 'About' }))
    const panel = screen.getByRole('tabpanel', { name: 'About' })
    await within(panel).findByText('Info hash')
    return panel
  }
  const said = (panel: HTMLElement, term: string) => within(panel).getByText(term, { selector: 'dt' }).nextElementSibling!.textContent

  it('asks rtorrent only when opened, and says what it knows', async () => {
    mount('h1', [{ ...healthy(), upRate: 0, lastActive: 0, upTotal: 2048 }])
    expect(calls('/info')).toHaveLength(0)
    const panel = await openAbout()
    expect(calls('/info')).toHaveLength(1)
    expect(said(panel, 'Info hash')).toBe('h1')
    expect(said(panel, 'Downloaded')).toBe('4.0 KB')
    expect(said(panel, 'Uploaded')).toBe('2.0 KB')
    expect(said(panel, 'Private')).toBe('No')
    expect(said(panel, 'Last active')).toBe('Not since Agos began keeping track')
    expect(within(panel).getByRole('link', { name: 'https://tr.example/t/9' }).getAttribute('rel')).toBe('noreferrer noopener')
  })
  it('copies the hash and says so, and says when it could not', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    mount('h1', [healthy()])
    const panel = await openAbout()
    const copy = within(panel).getByRole('button', { name: 'Copy info hash' })
    await userEvent.click(copy)
    expect(writeText).toHaveBeenCalledWith('h1')
    const status = copy.parentElement!.querySelector('[role="status"]')!
    expect(status.textContent).toMatch(/^Copied/)
    expect((copy as HTMLButtonElement).disabled).toBe(false)
    writeText.mockRejectedValueOnce(new Error('denied'))
    await userEvent.click(copy)
    expect(status.textContent).toMatch(/^Copy failed/)
  })
  it('offers a magnet link only for a torrent that is not private', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
    mount('h1', [healthy()])
    let panel = await openAbout()
    await userEvent.click(within(panel).getByRole('button', { name: 'Copy magnet link' }))
    expect(writeText).toHaveBeenCalledWith('magnet:?xt=urn:btih:h1&dn=Slow%20Horses')
    cleanup()
    serve({ info: () => reply({ comment: '', private: true, created: 0, downloaded: 0 }) })
    mount('h1', [healthy()])
    panel = await openAbout()
    expect(within(panel).queryByRole('button', { name: 'Copy magnet link' })).toBeNull()
    expect(said(panel, 'Private')).toBe('Yes: peers come only from its tracker')
    expect(within(panel).queryByText('Comment')).toBeNull()
  })
  it('saves the .torrent file, and gives the reason when the server has none', async () => {
    const made = vi.fn(() => 'blob:x')
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: made, revokeObjectURL: vi.fn() }))
    const clicked: string[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.download)
    })
    mount('h1', [{ ...healthy(), name: 'Slow: Horses' }])
    const panel = await openAbout()
    await userEvent.click(within(panel).getByRole('button', { name: 'Download .torrent' }))
    await waitFor(() => expect(clicked).toEqual(['Slow_ Horses.torrent']))
    serve({ file: () => reply({ error: "Agos can't read this torrent's .torrent file from rtorrent's session folder." }, 404) })
    await userEvent.click(within(panel).getByRole('button', { name: 'Download .torrent' }))
    expect(await screen.findByText(/can't read this torrent's \.torrent file/)).toBeTruthy()
    expect(clicked).toHaveLength(1)
    click.mockRestore()
  })
})

describe('view transition', () => {
  type Doc = { startViewTransition?: (cb: () => void) => unknown }
  const doc = document as unknown as Doc
  afterEach(() => {
    delete doc.startViewTransition
  })
  const openFromList = async () => {
    location = memoryLocation({ path: '/torrents', record: true })
    render(
      <Router hook={location.hook}>
        <LiveProvider store={store}>
          <Routes />
        </LiveProvider>
      </Router>,
    )
    es = FakeEventSource.all[0]
    send(snapshot([healthy()]))
    await userEvent.click(document.querySelector('tbody tr[data-hash] a')!)
  }
  it('where the browser has it, the list to detail move goes through it and the tile carries a name', async () => {
    const start = vi.fn((cb: () => void) => {
      cb()
      return { finished: Promise.resolve() }
    })
    doc.startViewTransition = start
    await openFromList()
    expect(start).toHaveBeenCalledTimes(1)
    expect(location.history!.at(-1)).toBe('/torrents/h1')
    expect(screen.getByRole('heading', { level: 1, name: 'Slow Horses' })).toBeTruthy()
  })
  it('where it is missing, navigation still works', async () => {
    expect(doc.startViewTransition).toBeUndefined()
    await openFromList()
    expect(location.history!.at(-1)).toBe('/torrents/h1')
    expect(screen.getByRole('heading', { level: 1, name: 'Slow Horses' })).toBeTruthy()
  })
  it('with reduced motion asked for, it is not used', async () => {
    const start = vi.fn((cb: () => void) => {
      cb()
      return { finished: Promise.resolve() }
    })
    doc.startViewTransition = start
    const mm = window.matchMedia
    window.matchMedia = ((q: string) => ({ ...mm(q), matches: q.includes('prefers-reduced-motion') })) as typeof window.matchMedia
    try {
      await openFromList()
    } finally {
      window.matchMedia = mm
    }
    expect(start).not.toHaveBeenCalled()
    expect(location.history!.at(-1)).toBe('/torrents/h1')
  })
})

describe('accessibility (axe, serious and critical)', () => {
  const states: [string, () => void | Promise<void>, () => T[]][] = [
    ['a healthy torrent', () => {}, () => [healthy()]],
    ['a tracker error', () => {}, () => [{ ...healthy(), message: 'Tracker: unregistered' }]],
    ['a torrent being moved', () => {}, () => [{ ...healthy(), status: 'moving' }]],
  ]
  for (const [name, setup, list] of states) {
    it(name, async () => {
      await setup()
      const { container } = mount('h1', list())
      await screen.findByText('a/b.mkv')
      expect(await seriousViolations(container)).toEqual([])
    })
  }
  it('the About tab open', async () => {
    const { container } = mount('h1', [healthy()])
    await userEvent.click(screen.getByRole('tab', { name: 'About' }))
    await screen.findByText('Info hash')
    expect(await seriousViolations(container)).toEqual([])
  })
  for (const tab of ['Peers', 'Trackers']) {
    it(`the ${tab} tab open`, async () => {
      const { container } = mount('h1', [healthy()])
      await userEvent.click(screen.getByRole('tab', { name: tab }))
      await screen.findByRole('table', { name: tab })
      expect(await seriousViolations(container)).toEqual([])
    })
  }
  it('the Files tab open', async () => {
    const { container } = mount('h1', [healthy()])
    await screen.findByRole('table', { name: 'Files' })
    expect(await seriousViolations(container)).toEqual([])
  })
  it('the 503 retry state', async () => {
    serve({ files: () => reply({ error: "rtorrent hasn't answered" }, 503) })
    const { container } = mount('h1', [healthy()])
    await screen.findByRole('button', { name: 'Retry' })
    expect(await seriousViolations(container)).toEqual([])
  })
  it('the "no longer here" state', async () => {
    const { container } = mount('nope', [healthy()])
    expect(await seriousViolations(container)).toEqual([])
  })
  it('the loading shape', async () => {
    const { container } = mount('h1')
    expect(await seriousViolations(container)).toEqual([])
  })

  it('sorts the peers by a column, and says who connected and whether the link is encrypted', async () => {
    serve({
      peers: () =>
        reply([
          { address: '10.0.0.2', client: 'qBit', downRate: 0, upRate: 300, progress: 40, encrypted: true, incoming: true },
          { address: '10.0.0.1', client: 'Deluge', downRate: 0, upRate: 900, progress: 100, encrypted: false, incoming: false },
          { address: '10.0.0.3', client: 'rTorrent', downRate: 0, upRate: 0, progress: 7, encrypted: true, incoming: false },
        ]),
    })
    mount('h1', [healthy()])
    await userEvent.click(screen.getByRole('tab', { name: 'Peers' }))
    const table = await screen.findByRole('table', { name: 'Peers' })
    const order = () => within(table).getAllByRole('rowheader').map((c) => c.textContent)
    expect(order()).toEqual(['10.0.0.2', '10.0.0.1', '10.0.0.3'])
    expect(within(table).getByText('Incoming, encrypted')).toBeTruthy()
    expect(within(table).getByText('Outgoing, not encrypted')).toBeTruthy()
    const head = (name: string) => within(table).getByRole('columnheader', { name })
    // Numbers start biggest first; a second press turns the order round.
    await userEvent.click(within(head('Sending')).getByRole('button'))
    expect(order()).toEqual(['10.0.0.1', '10.0.0.2', '10.0.0.3'])
    expect(head('Sending').getAttribute('aria-sort')).toBe('descending')
    await userEvent.click(within(head('Sending')).getByRole('button'))
    expect(order()).toEqual(['10.0.0.3', '10.0.0.2', '10.0.0.1'])
    expect(head('Sending').getAttribute('aria-sort')).toBe('ascending')
    // Words start A to Z.
    await userEvent.click(within(head('Client')).getByRole('button'))
    expect(order()).toEqual(['10.0.0.1', '10.0.0.2', '10.0.0.3'])
    expect(head('Sending').getAttribute('aria-sort')).toBeNull()
  })
})

describe('a torrent with qBittorrent', () => {
  it("says it was added to qBittorrent, and offers neither the .torrent file nor its comment", async () => {
    serve({ activity: () => reply({ items: [], next: 0 }) })
    mount('h1', [healthy()], true)
    expect(await screen.findByText('Added to qBittorrent')).toBeTruthy()
    await userEvent.click(screen.getByRole('tab', { name: 'About' }))
    const panel = screen.getByRole('tabpanel', { name: 'About' })
    await within(panel).findByText('Info hash')
    expect(within(panel).queryByRole('button', { name: 'Download .torrent' })).toBeNull()
    expect(within(panel).queryByText('Comment', { selector: 'dt' })).toBeNull()
    expect(within(panel).getByRole('button', { name: 'Copy magnet link' })).toBeTruthy()
  })
  it('offers no Move to…', async () => {
    serve({ activity: () => reply({ items: [], next: 0 }) })
    mount('h1', [healthy()], true)
    await screen.findByText('Added to qBittorrent')
    expect(within(group()).queryByRole('button', { name: 'Move to…' })).toBeNull()
    expect(within(group()).getByRole('button', { name: 'Recheck' })).toBeTruthy()
  })
  it('asks for no disk readings and shows no Disk row', async () => {
    serve({ activity: () => reply({ items: [], next: 0 }) })
    mount('h1', [healthy()], true)
    await screen.findByText('Added to qBittorrent')
    expect(calls('/api/home')).toHaveLength(0)
    expect(within(health()).queryByText('Disk', { selector: 'b' })).toBeNull()
    expect(within(health()).getByText('Tracker', { selector: 'b' })).toBeTruthy()
  })
})
