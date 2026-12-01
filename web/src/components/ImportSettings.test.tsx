import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { memoryLocation } from 'wouter/memory-location'
import { Router } from 'wouter'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ImportRead, Show } from '../lib/shows'
import { resetShows } from '../lib/useShows'
import { seriousViolations } from '../test/axe'
import { ImportSettings } from './ImportSettings'
import { ToastProvider } from './Toasts'

const fetchMock = vi.fn()
const PATH = '/srv/rutorrent/share/users/me/settings'
const reply = (body: unknown, status = 200) =>
  new Response(status === 204 ? null : JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
const calls = (method: string, url: string) =>
  fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))
const show = (name: string, o = {}) => ({
  name,
  text: `Get the best copy of each new ${name} episode.`,
  known: false,
  enabledInRutorrent: true,
  note: '',
  ...o,
})
let read: ImportRead
let readStatus: number
let created: Show[]

beforeEach(() => {
  localStorage.clear()
  resetShows()
  readStatus = 200
  read = {
    feeds: [{ name: 'Main feed', url: 'https://feed.example/…', known: false }],
    shows: [show('Severance'), show('Shetland'), show('Matlock (2024)', { known: true })],
    byHand: [
      {
        name: 'By Hand',
        pattern: '/Americas\\.Culinary\\.Cup\\.S\\d{2}E\\d{2}/i',
        why: 'Its pattern uses "\\d{2}", which has no plain equivalent.',
      },
    ],
    history: 2890,
    problem: '',
  }
  created = []
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    if (url === '/api/import/rutorrent/read') {
      return readStatus === 200 ? reply(read) : reply({ error: 'That folder has no ruTorrent RSS settings in it.' }, readStatus)
    }
    if (url === '/api/import/rutorrent') {
      const only = init?.body ? (JSON.parse(String(init.body)).only as string[] | undefined) : undefined
      created = read.shows
        .filter((s) => !s.known && (!only || only.includes(s.name)))
        .map(
          (s, i) =>
            ({
              id: i + 1,
              name: s.name,
              source: 'rutorrent',
              enabled: false,
            }) as Show,
        )
      const only2 = init?.body ? (JSON.parse(String(init.body)).only as string[] | undefined) : undefined
      const updated = read.shows.filter((s) => s.known && s.willUpdate && (!only2 || only2.includes(s.name))).length
      return reply({
        feeds: 1,
        shows: created.length,
        history: 2890,
        byHand: 1,
        updated,
      })
    }
    if (url === '/api/shows' && method === 'GET') return reply({ shows: created })
    return reply({}, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(onImported = vi.fn()) {
  const loc = memoryLocation({ path: '/settings', record: true })
  const view = render(
    <Router hook={loc.hook}>
      <ToastProvider>
        <ImportSettings onImported={onImported} />
      </ToastProvider>
    </Router>,
  )
  return { ...view, loc, onImported }
}
async function readIt() {
  await userEvent.type(screen.getByLabelText('ruTorrent settings folder'), PATH)
  await userEvent.click(screen.getByRole('button', { name: 'Read' }))
  await screen.findByText(/past downloads/)
}

describe('ImportSettings', () => {
  it('asks for the folder first and sends nothing until Read', () => {
    mount()
    expect(screen.queryByRole('button', { name: /Bring over/ })).toBeNull()
    expect(calls('POST', '/api/import/rutorrent/read')).toHaveLength(0)
  })

  it('reads the folder and lists each filter with its sentence', async () => {
    const view = mount()
    await readIt()
    expect(calls('POST', '/api/import/rutorrent/read')).toEqual([{ path: PATH }])
    expect(screen.getByText('1 feed · 4 filters · 2,890 past downloads')).toBeTruthy()
    expect(screen.getByRole('checkbox', { name: /Severance/ })).toHaveProperty('checked', true)
    expect(screen.getByText('Get the best copy of each new Severance episode.')).toBeTruthy()
    // already followed: unticked and disabled
    const known = screen.getByRole('checkbox', {
      name: /Matlock/,
    }) as HTMLInputElement
    expect(known.checked).toBe(false)
    expect(known.disabled).toBe(true)
    expect(screen.getByText('Already followed')).toBeTruthy()
    // by hand: no checkbox, the reason and the original pattern
    expect(screen.queryByRole('checkbox', { name: /By Hand/ })).toBeNull()
    expect(screen.getByText(/has no plain equivalent/)).toBeTruthy()
    expect(screen.getByText('/Americas\\.Culinary\\.Cup\\.S\\d{2}E\\d{2}/i')).toBeTruthy()
    expect(screen.getByText(/Imported follows start paused\. Switch off ruTorrent's own RSS filters/)).toBeTruthy()
    expect(screen.getByText(/Past downloads are brought over so nothing you already have is grabbed again\./)).toBeTruthy()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('remembers the folder', async () => {
    const first = mount()
    await readIt()
    first.unmount()
    mount()
    expect((screen.getByLabelText('ruTorrent settings folder') as HTMLInputElement).value).toBe(PATH)
    expect(localStorage.getItem('agos-rutorrent-path')).toBe(PATH)
  })

  it('counts the ticks on the button, with All and None', async () => {
    mount()
    await readIt()
    expect(screen.getByRole('button', { name: 'Bring over 2 filters' })).toBeTruthy()
    await userEvent.click(screen.getByRole('checkbox', { name: /Shetland/ }))
    expect(screen.getByRole('button', { name: 'Bring over 1 filter' })).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'None' }))
    const none = screen.getByRole('button', {
      name: 'Bring over 0 filters',
    }) as HTMLButtonElement
    expect(none.disabled).toBe(true)
    await userEvent.click(screen.getByRole('button', { name: 'All' }))
    expect(screen.getByRole('button', { name: 'Bring over 2 filters' })).toBeTruthy()
    expect((screen.getByRole('checkbox', { name: /Matlock/ }) as HTMLInputElement).checked).toBe(false)
  })

  it('sends exactly the ticked names, never deletes, and says what happened', async () => {
    const { loc, onImported } = mount()
    await readIt()
    await userEvent.click(screen.getByRole('checkbox', { name: /Shetland/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Bring over 1 filter' }))
    expect(await screen.findByText(/1 follow added, paused\. 1 feed and 2,890 past downloads came with it\./)).toBeTruthy()
    expect(calls('POST', '/api/import/rutorrent')).toEqual([{ path: PATH, only: ['Severance'] }])
    expect(fetchMock.mock.calls.filter((c) => c[1]?.method === 'DELETE')).toHaveLength(0)
    expect(onImported).toHaveBeenCalled()
    await userEvent.click(screen.getByRole('link', { name: 'See what you follow' }))
    expect(loc.history?.at(-1)).toBe('/following')
    // the list is spent: nothing left to bring over until the folder is read again
    expect(screen.queryByRole('button', { name: /Bring over/ })).toBeNull()
  })

  it('names the follows it will correct, sends them in only, and reports the count', async () => {
    read.shows = [show('Severance'), show('Matlock (2024)', { known: true, willUpdate: true }), show('Hells Kitchen', { known: true, willUpdate: true })]
    mount()
    await readIt()
    expect(screen.getByText('2 follows you already imported will be corrected to match from the start of the name, as ruTorrent did.')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Bring over 1 filter' }))
    expect(await screen.findByText(/1 follow added, paused\./)).toBeTruthy()
    expect(screen.getByText(/2 follows corrected\./)).toBeTruthy()
    expect(calls('POST', '/api/import/rutorrent')).toEqual([{ path: PATH, only: ['Severance', 'Matlock (2024)', 'Hells Kitchen'] }])
  })

  it('with nothing new to add, the button corrects the follows', async () => {
    read.shows = [show('Matlock (2024)', { known: true, willUpdate: true })]
    mount()
    await readIt()
    expect(screen.getByText('1 follow you already imported will be corrected to match from the start of the name, as ruTorrent did.')).toBeTruthy()
    const go = screen.getByRole('button', { name: 'Correct 1 follow' }) as HTMLButtonElement
    expect(go.disabled).toBe(false)
    await userEvent.click(go)
    expect(await screen.findByText('1 follow corrected.')).toBeTruthy()
    expect(screen.queryByText(/added, paused/)).toBeNull()
    expect(calls('POST', '/api/import/rutorrent')).toEqual([{ path: PATH, only: ['Matlock (2024)'] }])
  })

  it('says nothing about corrections when no row will update', async () => {
    mount()
    await readIt()
    expect(screen.queryByText(/will be corrected/)).toBeNull()
  })

  it('shows the cap sentence and will not import', async () => {
    read.problem = 'Agos follows up to 20 feeds. It has 19 and this would add 2.'
    mount()
    await readIt()
    expect(screen.getByText(read.problem).closest('[data-tone]')?.getAttribute('data-tone')).toBe('warn')
    expect(
      (
        screen.getByRole('button', {
          name: 'Bring over 2 filters',
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true)
  })

  it('shows a folder that is not there under the field', async () => {
    readStatus = 422
    mount()
    const field = screen.getByLabelText('ruTorrent settings folder')
    await userEvent.type(field, '/nope')
    await userEvent.click(screen.getByRole('button', { name: 'Read' }))
    const msg = await screen.findByText('That folder has no ruTorrent RSS settings in it.')
    expect(msg.getAttribute('role')).toBe('alert')
    expect(field.getAttribute('aria-invalid')).toBe('true')
    expect(field.getAttribute('aria-describedby')!.split(' ')).toContain(msg.id)
    expect(screen.queryByRole('button', { name: /Bring over/ })).toBeNull()
  })

  it('asks for a folder instead of sending an empty path', async () => {
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Read' }))
    expect(await screen.findByText('Type the folder where ruTorrent keeps its settings.')).toBeTruthy()
    expect(calls('POST', '/api/import/rutorrent/read')).toHaveLength(0)
  })

  it('shows skeleton rows and a busy button while reading', async () => {
    let release: (r: Response) => void = () => {}
    fetchMock.mockImplementationOnce(() => new Promise<Response>((r) => (release = r)))
    mount()
    await userEvent.type(screen.getByLabelText('ruTorrent settings folder'), PATH)
    await userEvent.click(screen.getByRole('button', { name: 'Read' }))
    const busy = screen.getByRole('button', {
      name: 'Reading…',
    }) as HTMLButtonElement
    expect(busy.disabled).toBe(true)
    expect(within(screen.getByRole('status', { name: 'Reading the folder' })).getAllByTestId('imp-sk').length).toBeGreaterThan(2)
    release(reply(read))
    await screen.findByText(/past downloads/)
  })
})
