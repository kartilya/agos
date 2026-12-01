import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientProvider } from '../lib/client'
import { seriousViolations } from '../test/axe'
import { QBIT } from '../test/fakes'
import { DetailTabs } from './DetailTabs'
import { ToastProvider } from './Toasts'

const fetchMock = vi.fn()
const reply = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const ONE = { url: 'https://one.example/announce', enabled: true, seeders: 4, leechers: 2, lastAnnounce: 1, message: '' }
const TWO = { url: 'https://two.example/announce', enabled: true, seeders: 0, leechers: 0, lastAnnounce: 0, message: '' }

const FA = { path: 'a.mkv', size: 10, done: 10, priority: 1 }
const FB = { path: 'b.nfo', size: 1, done: 0, priority: 1 }

type Handler = (url: string, init?: RequestInit) => Response | Promise<Response> | undefined
let extra: Handler = () => undefined
const sent = (method: string, path: string) => fetchMock.mock.calls.filter(([u, i]) => u === path && (i?.method ?? 'GET') === method)
const bodyOf = (call: unknown[]) => JSON.parse((call[1] as RequestInit).body as string)

beforeEach(() => {
  extra = () => undefined
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const own = await extra(url, init)
    if (own) return own
    if (url.endsWith('/files')) return reply([FA, FB])
    if (url.endsWith('/trackers') && !init?.method) return reply([ONE, TWO])
    throw new Error(`unexpected ${init?.method ?? 'GET'} ${url}`)
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

async function openTrackers() {
  const user = userEvent.setup()
  const view = render(
    <ToastProvider>
      <DetailTabs hash="H1" />
    </ToastProvider>,
  )
  await user.click(screen.getByRole('tab', { name: 'Trackers' }))
  const panel = screen.getByRole('tabpanel', { name: 'Trackers' })
  await within(panel).findByRole('table')
  return { user, panel, view }
}
const switches = (panel: HTMLElement) => within(panel).getAllByRole('switch') as HTMLInputElement[]

describe('the Trackers tab', () => {
  it('names each switch after its tracker and shows the state in words', async () => {
    const { panel, view } = await openTrackers()
    expect(switches(panel).map((s) => s.getAttribute('aria-labelledby')!.split(' ').map((id) => document.getElementById(id)!.textContent).join(' '))).toEqual([
      `Use ${ONE.url}`,
      `Use ${TWO.url}`,
    ])
    expect(within(panel).getAllByText('On')).toHaveLength(2)
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('switches a tracker off at once and keeps what the server answers', async () => {
    let finish: (r: Response) => void = () => {}
    extra = (_u, init) => (init?.method === 'PUT' ? new Promise<Response>((res) => (finish = res)) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(switches(panel)[1])
    // Before the server has answered.
    expect(switches(panel)[1].checked).toBe(false)
    expect(switches(panel)[1].disabled).toBe(true)
    const call = sent('PUT', '/api/torrents/H1/trackers/1')[0]
    expect(bodyOf(call)).toEqual({ url: TWO.url, enabled: false })
    finish(reply([ONE, { ...TWO, enabled: false }]))
    await waitFor(() => expect(switches(panel)[1].disabled).toBe(false))
    expect(switches(panel)[1].checked).toBe(false)
    expect(within(panel).getByText('Off')).toBeTruthy()
  })

  it('puts the switch back and says why when the change is refused', async () => {
    extra = (_u, init) => (init?.method === 'PUT' ? reply({ error: 'The tracker list has changed. Open the tab again and retry.' }, 409) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(switches(panel)[0])
    await waitFor(() => expect(screen.getByText(/Couldn’t switch that tracker off\. The tracker list has changed/)).toBeTruthy())
    expect(switches(panel)[0].checked).toBe(true)
    expect(switches(panel)[0].disabled).toBe(false)
  })

  it('asks the trackers again through the action queue', async () => {
    extra = (url) => (url === '/api/actions' ? reply({ ids: ['7'] }, 202) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(within(panel).getByRole('button', { name: 'Ask the trackers again' }))
    await waitFor(() => expect(screen.getByText(/Asked the trackers again/)).toBeTruthy())
    expect(bodyOf(sent('POST', '/api/actions')[0])).toEqual({ kind: 'announce', hashes: ['H1'] })
  })

  it('says so when asking again is refused', async () => {
    extra = (url) => (url === '/api/actions' ? reply({ error: 'That torrent is being moved.' }, 409) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(within(panel).getByRole('button', { name: 'Ask the trackers again' }))
    await waitFor(() => expect(screen.getByText(/Couldn’t ask the trackers\. That torrent is being moved\./)).toBeTruthy())
  })

  it('adds a tracker and shows the new list', async () => {
    const THREE = { ...TWO, url: 'udp://three.example:6969/announce' }
    extra = (url, init) => (init?.method === 'POST' && url.endsWith('/trackers') ? reply([ONE, TWO, THREE]) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(within(panel).getByRole('button', { name: 'Add a tracker' }))
    const field = within(panel).getByRole('textbox', { name: 'Tracker address' })
    expect(document.activeElement).toBe(field)
    await user.type(field, `  ${THREE.url}{Enter}`)
    await waitFor(() => expect(switches(panel)).toHaveLength(3))
    expect(bodyOf(sent('POST', '/api/torrents/H1/trackers')[0])).toEqual({ url: THREE.url })
    expect(within(panel).queryByRole('textbox')).toBeNull()
    expect(screen.getByText('Added the tracker.')).toBeTruthy()
  })

  it('does not send an address that is not one, and links the reason to the field', async () => {
    const { user, panel, view } = await openTrackers()
    await user.click(within(panel).getByRole('button', { name: 'Add a tracker' }))
    const field = within(panel).getByRole('textbox', { name: 'Tracker address' })
    // Nothing is called wrong while it is still being typed.
    await user.type(field, 'tracker.example/announce')
    expect(field.getAttribute('aria-invalid')).toBeNull()
    expect(field.getAttribute('aria-describedby')!.split(' ')).toHaveLength(1)
    await user.click(within(panel).getByRole('button', { name: 'Add' }))
    const err = within(panel).getByRole('alert')
    expect(err.textContent).toMatch(/starts with http/)
    expect(field.getAttribute('aria-invalid')).toBe('true')
    expect(field.getAttribute('aria-describedby')).toContain(err.id)
    expect(document.activeElement).toBe(field)
    expect(sent('POST', '/api/torrents/H1/trackers')).toHaveLength(0)
    expect(await seriousViolations(view.container)).toEqual([])
    // Fixing it clears the message as it is typed.
    await user.clear(field)
    await user.type(field, 'https://tracker.example/announce')
    expect(within(panel).queryByRole('alert')).toBeNull()
  })

  it('shows what the server refused about the address beside the field', async () => {
    extra = (url, init) => (init?.method === 'POST' && url.endsWith('/trackers') ? reply({ error: 'This torrent already has that tracker.' }, 409) : undefined)
    const { user, panel } = await openTrackers()
    await user.click(within(panel).getByRole('button', { name: 'Add a tracker' }))
    await user.type(within(panel).getByRole('textbox', { name: 'Tracker address' }), `${ONE.url}{Enter}`)
    expect((await within(panel).findByRole('alert')).textContent).toBe('This torrent already has that tracker.')
    expect(switches(panel)).toHaveLength(2)
  })

  it('offers adding one when the torrent has no trackers', async () => {
    extra = (url, init) => (url.endsWith('/trackers') && !init?.method ? reply([]) : undefined)
    const user = userEvent.setup()
    render(
      <ToastProvider>
        <DetailTabs hash="H1" />
      </ToastProvider>,
    )
    await user.click(screen.getByRole('tab', { name: 'Trackers' }))
    const panel = screen.getByRole('tabpanel', { name: 'Trackers' })
    expect(await within(panel).findByText('This torrent has no trackers.')).toBeTruthy()
    expect((within(panel).getByRole('button', { name: 'Ask the trackers again' }) as HTMLButtonElement).disabled).toBe(true)
    expect(within(panel).getByRole('button', { name: 'Add a tracker' })).toBeTruthy()
  })
})

describe('the Files tab', () => {
  async function openFiles() {
    const user = userEvent.setup()
    const view = render(
      <ToastProvider>
        <DetailTabs hash="H1" />
      </ToastProvider>,
    )
    const panel = screen.getByRole('tabpanel', { name: 'Files' })
    await within(panel).findByRole('table')
    return { user, panel, view }
  }
  const PATH = '/api/torrents/H1/files/priority'

  it('names each priority control after its file', async () => {
    const { panel, view } = await openFiles()
    expect(within(panel).getByRole('combobox', { name: 'Priority a.mkv' })).toBeTruthy()
    expect((within(panel).getByRole('combobox', { name: 'Priority b.nfo' }) as HTMLSelectElement).value).toBe('1')
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('skips one file at once and keeps what the server answers', async () => {
    let finish: (r: Response) => void = () => {}
    extra = (url) => (url === PATH ? new Promise<Response>((res) => (finish = res)) : undefined)
    const { user, panel } = await openFiles()
    const b = () => within(panel).getByRole('combobox', { name: 'Priority b.nfo' }) as HTMLSelectElement
    await user.selectOptions(b(), 'Skip')
    expect(b().value).toBe('0')
    expect(b().disabled).toBe(true)
    expect(bodyOf(sent('PUT', PATH)[0])).toEqual({ indexes: [1], priority: 0 })
    finish(reply([FA, { ...FB, priority: 0 }]))
    await waitFor(() => expect(b().disabled).toBe(false))
    expect(b().value).toBe('0')
  })

  it('sets every file with one request', async () => {
    extra = (url) => (url === PATH ? reply([{ ...FA, priority: 2 }, { ...FB, priority: 2 }]) : undefined)
    const { user, panel } = await openFiles()
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Every file' }), 'High')
    await waitFor(() => expect(sent('PUT', PATH)).toHaveLength(1))
    expect(bodyOf(sent('PUT', PATH)[0])).toEqual({ all: true, priority: 2 })
    await waitFor(() => expect((within(panel).getByRole('combobox', { name: 'Priority a.mkv' }) as HTMLSelectElement).value).toBe('2'))
    // The "every file" control is a command, not a state: it goes back to its prompt.
    expect((within(panel).getByRole('combobox', { name: 'Every file' }) as HTMLSelectElement).value).toBe('')
  })

  it('puts the priority back and says why when the change is refused', async () => {
    extra = (url) => (url === PATH ? reply({ error: 'That torrent is being moved.' }, 409) : undefined)
    const { user, panel } = await openFiles()
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Priority a.mkv' }), 'High')
    await waitFor(() => expect(screen.getByText(/Couldn’t change that file’s priority\. That torrent is being moved\./)).toBeTruthy())
    expect((within(panel).getByRole('combobox', { name: 'Priority a.mkv' }) as HTMLSelectElement).value).toBe('1')
  })

  it('offers no "every file" control for a single file', async () => {
    extra = (url, init) => (url.endsWith('/files') && !init?.method ? reply([FA]) : undefined)
    const { panel } = await openFiles()
    expect(within(panel).queryByRole('combobox', { name: 'Every file' })).toBeNull()
  })
})

describe('the details with qBittorrent', () => {
  it('names it, has no In use switch, and shows no date for a tracker that never reports one', async () => {
    extra = (url, init) => (url.endsWith('/trackers') && !init?.method ? reply([{ ...ONE, lastAnnounce: 0 }]) : undefined)
    const user = userEvent.setup()
    render(
      <ClientProvider info={QBIT}>
        <ToastProvider>
          <DetailTabs hash="H1" />
        </ToastProvider>
      </ClientProvider>,
    )
    expect(screen.getByRole('region', { name: 'Details from qBittorrent' })).toBeTruthy()
    await user.click(screen.getByRole('tab', { name: 'Trackers' }))
    const panel = screen.getByRole('tabpanel', { name: 'Trackers' })
    const table = await within(panel).findByRole('table')
    expect(within(panel).queryAllByRole('switch')).toHaveLength(0)
    expect(within(table).queryByRole('columnheader', { name: 'In use' })).toBeNull()
    const asked = within(table).getAllByRole('cell').find((c) => c.getAttribute('data-label') === 'Last asked')!
    expect(asked.textContent).toBe('—')
    expect(table.textContent).not.toMatch(/1970/)
  })
})
