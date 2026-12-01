import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LeaveGuard } from './LeaveGuard'
import { LiveProvider, LiveStore } from '../lib/live'
import { EMPTY, type Saved, type Shadow } from '../lib/saved'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, snapshot, torrent } from '../test/fakes'
import { SavedSettings } from './SavedSettings'
import { ToastProvider } from './Toasts'

const GB = 1024 ** 3
const fetchMock = vi.fn()
let store: LiveStore
let list: Saved[]
let settings: { holdLabel: string }
let shadowBody: unknown
const reply = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const calls = (method: string, url: string) => fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))

const old = { ...EMPTY, label: 'TV', state: 'finished' as const, age: { clock: 'finished' as const, op: 'more' as const, n: 3, unit: 'weeks' as const } }
const rule = (o: Partial<Saved> = {}): Saved => ({ id: 1, name: 'Old TV', sentence: old, action: 'removeData', enabled: true, created: 1, text: '', count: 0, size: 0, shadow: null, ...o })
const filter = (o: Partial<Saved> = {}): Saved => ({ id: 2, name: 'Movies', sentence: { ...EMPTY, label: 'Movies' }, action: '', enabled: true, created: 1, text: '', count: 0, size: 0, shadow: null, ...o })

const NOW = Math.floor(Date.now() / 1000)
const tv = (h: string, o = {}) => torrent(h.repeat(40), { label: 'TV', complete: true, finished: NOW - 60 * 86400, size: GB, status: 'seeding', ...o })

beforeEach(() => {
  FakeEventSource.all = []
  list = [rule(), filter()]
  shadowBody = {}
  settings = { holdLabel: '' }
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(init.body as string) : undefined
    if (url === '/api/saved' && method === 'GET') return reply({ saved: list })
    if (url === '/api/saved' && method === 'POST') {
      const s = { ...rule({ id: 9 }), ...body }
      list = [...list, s]
      return reply(s)
    }
    const m = /^\/api\/saved\/(\d+)$/.exec(url)
    if (m && method === 'PUT') {
      const s = { ...list.find((x) => x.id === Number(m[1]))!, ...body }
      list = list.map((x) => (x.id === s.id ? s : x))
      return reply(s)
    }
    if (m && method === 'DELETE') {
      list = list.filter((x) => x.id !== Number(m[1]))
      return reply(null, 204)
    }
    if (url === '/api/rules/1/shadow') return reply(shadowBody)
    if (url === '/api/settings') {
      if (method === 'PUT') settings = { ...settings, ...body }
      return reply({ 'attention.excludeLabel': '', 'disk.minFreePercent': 10, ...settings })
    }
    if (url === '/api/saved/parse') {
      return reply({ sentence: { ...old, label: 'TV' }, action: 'removeData', text: 'x', count: 0, size: 0 })
    }
    return reply({}, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(torrents = [tv('a'), tv('b', { size: 2 * GB }), torrent('c'.repeat(40), { label: 'Movies', size: GB })]) {
  const view = render(
    <LiveProvider store={store}>
      <ToastProvider>
        <LeaveGuard>
          <SavedSettings />
        </LeaveGuard>
      </ToastProvider>
    </LiveProvider>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot(torrents)))
  return view
}

const week = (o: Partial<Shadow> = {}): Shadow => ({ since: NOW - 10 * 86400, ready: true, picked: 540, removed: 536, stillHere: 4, missed: 3, ...o })
const pick = (name: string, o = {}) => ({ hash: name, name, size: GB, picked: NOW - 3 * 86400, gone: NOW - 86400, ...o })

describe('SavedSettings', () => {
  it('shows the day of the check before the week is up', async () => {
    list = [rule({ shadow: week({ since: NOW - 2 * 86400, ready: false, picked: 0, removed: 0, stillHere: 0, missed: 0 }) })]
    mount()
    expect((await screen.findByTestId('shadow-1')).textContent).toBe('Being checked against what you remove · day\u00a03\u00a0of\u00a07')
  })

  it('reports the week with its numbers', async () => {
    list = [rule({ shadow: week() })]
    mount()
    const line = await screen.findByTestId('shadow-1')
    expect(line.textContent).toBe('In its first week it picked 540 torrents. 536 were removed, 4 are still here two days after being picked, and 3 were removed that it had not picked.')
    expect(line.hasAttribute('data-ok')).toBe(false)
    expect(within(line).getByRole('button', { name: '4 are still here two days after being picked' })).toBeTruthy()
    expect(within(line).getByRole('button', { name: '3 were removed that it had not picked' })).toBeTruthy()
  })

  it('says so when the week was clean', async () => {
    list = [rule({ shadow: week({ removed: 540, stillHere: 0, missed: 0 }) })]
    mount()
    const line = await screen.findByTestId('shadow-1')
    expect(line.textContent).toBe('In its first week it picked 540 torrents and every one was removed. Nothing was removed that it had not picked.')
    expect(line.hasAttribute('data-ok')).toBe(true)
    expect(within(line).queryByRole('button')).toBeNull()
  })

  it('lists the torrents behind a number', async () => {
    list = [rule({ shadow: week() })]
    shadowBody = { report: week(), stillHere: [pick('Show.S01.mkv')], missed: [pick('Other.Show.S02.A.Very.Long.Name.mkv'), pick('Third.mkv')] }
    mount()
    await userEvent.click(await screen.findByRole('button', { name: '3 were removed that it had not picked' }))
    const dlg = await screen.findByRole('dialog', { name: 'Removed without being picked' })
    expect(await within(dlg).findByText('Other.Show.S02.A.Very.Long.Name.mkv')).toBeTruthy()
    expect(within(dlg).getByText('Third.mkv')).toBeTruthy()
    expect(within(dlg).getAllByText('1 d ago')).toHaveLength(2)
    expect(calls('GET', '/api/rules/1/shadow')).toHaveLength(1)
  })

  it('lists what is still here', async () => {
    list = [rule({ shadow: week() })]
    shadowBody = { report: week(), stillHere: [pick('Show.S01.mkv')], missed: [] }
    mount()
    await userEvent.click(await screen.findByRole('button', { name: '4 are still here two days after being picked' }))
    const dlg = await screen.findByRole('dialog', { name: 'Still here two days after being picked' })
    expect(await within(dlg).findByText('Show.S01.mkv')).toBeTruthy()
    expect(within(dlg).getByText('3 d ago')).toBeTruthy()
  })

  it('shows the server sentence when the list cannot be loaded', async () => {
    list = [rule({ shadow: week() })]
    const was = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => (url === '/api/rules/1/shadow' ? reply({ error: 'The list is not ready.' }, 500) : was(url, init)))
    mount()
    await userEvent.click(await screen.findByRole('button', { name: '3 were removed that it had not picked' }))
    expect(await within(await screen.findByRole('dialog')).findByText('The list is not ready.')).toBeTruthy()
  })

  it('shows no report on a filter', async () => {
    mount()
    await screen.findByText('Movies')
    expect(screen.queryByTestId('shadow-2')).toBeNull()
    expect(screen.queryByText(/first week/)).toBeNull()
  })

  it('lists filters and rules with their live counts', async () => {
    mount()
    expect(await screen.findByText('Old TV')).toBeTruthy()
    expect(screen.getByText('TV torrents that finished more than 3 weeks ago')).toBeTruthy()
    expect(screen.getByText('2 torrents match now · 3.0 GB')).toBeTruthy()
    expect(screen.getByText('then remove them and delete their files')).toBeTruthy()
    expect(screen.getByText('1 torrent matches now · 1.0 GB')).toBeTruthy()
    expect(screen.getAllByRole('switch')).toHaveLength(1)
  })

  it('leaves held torrents out of a rule but not out of a plain filter', async () => {
    list = [rule(), filter({ sentence: { ...EMPTY, label: 'TV' }, name: 'All TV' })]
    settings = { holdLabel: 'tv' }
    mount()
    expect(await screen.findByText('Nothing matches now')).toBeTruthy()
    expect(screen.getByText('2 torrents match now · 3.0 GB')).toBeTruthy()
  })

  it('creates a rule from typed text', async () => {
    mount()
    await userEvent.click(await screen.findByRole('button', { name: 'New filter or rule' }))
    const dlg = screen.getByRole('dialog', { name: 'New filter or rule' })
    await userEvent.type(within(dlg).getByLabelText('Describe it in your own words'), 'tv old{Enter}')
    await within(dlg).findByText('Read as:')
    await userEvent.type(within(dlg).getByLabelText('Name'), 'Clear old TV')
    expect(within(dlg).getByText('Files are deleted only after you confirm the card.')).toBeTruthy()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls('POST', '/api/saved')).toHaveLength(1))
    expect(calls('POST', '/api/saved')[0]).toMatchObject({ name: 'Clear old TV', action: 'removeData' })
    expect(await screen.findByText('Clear old TV')).toBeTruthy()
  })

  it('switches a rule off on the row', async () => {
    mount()
    const sw = (await screen.findByRole('switch', { name: 'Old TV' })) as HTMLInputElement
    expect(sw.checked).toBe(true)
    await userEvent.click(sw)
    expect(sw.checked).toBe(false)
    await waitFor(() => expect(calls('PUT', '/api/saved/1')).toHaveLength(1))
    expect(calls('PUT', '/api/saved/1')[0]).toMatchObject({ enabled: false, name: 'Old TV', action: 'removeData' })
  })

  it('puts the switch back and says so when the save fails', async () => {
    mount()
    const sw = (await screen.findByRole('switch', { name: 'Old TV' })) as HTMLInputElement
    const was = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => (init?.method === 'PUT' && url === '/api/saved/1' ? reply({ error: 'No.' }, 500) : was(url, init)))
    await userEvent.click(sw)
    await waitFor(() => expect(sw.checked).toBe(true))
    expect(await screen.findByText(/Couldn't turn "Old TV" off/)).toBeTruthy()
  })

  it('edits a rule', async () => {
    mount()
    await userEvent.click(await screen.findByRole('button', { name: 'Edit Old TV' }))
    const dlg = screen.getByRole('dialog', { name: 'Edit filter or rule' })
    const n = within(dlg).getByLabelText('Age number') as HTMLInputElement
    expect(n.value).toBe('3')
    await userEvent.clear(n)
    await userEvent.type(n, '4')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls('PUT', '/api/saved/1')).toHaveLength(1))
    const put = calls('PUT', '/api/saved/1')[0]
    expect(put.sentence.age.n).toBe(4)
    expect(put.enabled).toBe(true)
    expect(put.action).toBe('removeData')
  })

  it('deletes after one confirmation', async () => {
    mount()
    await userEvent.click(await screen.findByRole('button', { name: 'Delete Movies' }))
    expect(screen.getByText('Delete "Movies"? Torrents are not touched.')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(calls('DELETE', '/api/saved/2')).toHaveLength(0)
    await userEvent.click(screen.getByRole('button', { name: 'Delete Movies' }))
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(calls('DELETE', '/api/saved/2')).toHaveLength(1))
    await waitFor(() => expect(screen.queryByText('Movies', { selector: 'span' })).toBeNull())
  })

  it('shows the empty state', async () => {
    list = []
    mount()
    expect(await screen.findByText("No saved filters yet. Type one the way you'd say it.")).toBeTruthy()
  })

  it('saves the hold label', async () => {
    mount()
    const input = await screen.findByLabelText('Never touch torrents labelled')
    await userEvent.type(input, 'Keep')
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' }).at(-1)!)
    await waitFor(() => expect(calls('PUT', '/api/settings')).toEqual([{ holdLabel: 'Keep' }]))
  })

  it('shows a server refusal in the dialog and keeps it open', async () => {
    mount()
    await userEvent.click(await screen.findByRole('button', { name: 'New filter or rule' }))
    const dlg = screen.getByRole('dialog', { name: 'New filter or rule' })
    const was = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => (init?.method === 'POST' && url === '/api/saved' ? reply({ error: 'A rule can\'t use the hold label "Keep".' }, 400) : was(url, init)))
    await userEvent.type(within(dlg).getByLabelText('Name'), 'Mine')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Save' }))
    expect(await within(dlg).findByText('A rule can\'t use the hold label "Keep".')).toBeTruthy()
    expect(screen.getByRole('dialog', { name: 'New filter or rule' })).toBeTruthy()
  })

  it('says when the hold label could not be loaded and retries', async () => {
    const was = fetchMock.getMockImplementation()!
    let fail = true
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => (url === '/api/settings' && fail ? reply({ error: 'x' }, 500) : was(url, init)))
    mount()
    expect(await screen.findByText("Couldn't load this setting.")).toBeTruthy()
    fail = false
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByLabelText('Never touch torrents labelled')).toBeTruthy()
  })

  it('shows skeleton lines while loading', () => {
    fetchMock.mockImplementation(() => new Promise(() => {}))
    mount()
    expect(screen.getByRole('status', { name: 'Loading your filters and rules' })).toBeTruthy()
  })

  it('has no serious accessibility violations', async () => {
    const { container } = mount()
    await screen.findByText('Old TV')
    await screen.findByLabelText('Never touch torrents labelled')
    expect(await seriousViolations(container)).toEqual([])
  })
})
