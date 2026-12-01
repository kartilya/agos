import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Link, Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { setUnauthorizedHandler } from '../lib/api'
import { ClientProvider, type ClientInfo } from '../lib/client'
import { LiveProvider, LiveStore } from '../lib/live'
import type { MoverBody } from '../lib/settings'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, QBIT, snapshot, torrent } from '../test/fakes'
import { Settings } from './Settings'

const fetchMock = vi.fn()
let store: LiveStore
const reply = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const GB = 1024 ** 3
const mover = (o: Partial<MoverBody> = {}): MoverBody => ({ enabled: false, base: '/media', overrides: {}, ready: true, preview: { count: 3, bytes: 4.5 * GB }, revision: 1, ...o })
/** The server's answer to a save built from settings that have changed since. */
const stale = (current: MoverBody) => reply({ error: "The mover's settings were changed since this page loaded them. Check them and save again.", stale: true, current }, 409)
const settings = { 'attention.excludeLabel': '', 'disk.minFreePercent': 10, rtorrent: 'unix:/run/rtorrent.sock' }

let m: MoverBody
let putMover: (body: Record<string, unknown>) => Response | Promise<Response>
const calls = (method: string, url: string) => fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))

beforeEach(() => {
  FakeEventSource.all = []
  m = mover()
  // Like the server: a save built from another revision is refused and changes nothing.
  putMover = (b) => {
    if (b.revision !== m.revision) return stale(m)
    m = { ...m, enabled: (b.enabled as boolean | undefined) ?? m.enabled, base: b.base as string, overrides: b.overrides as Record<string, string>, revision: m.revision + 1 }
    return reply(m)
  }
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    if (url === '/api/mover') return method === 'PUT' ? putMover(JSON.parse(init!.body as string)) : reply(m)
    if (url === '/api/settings') {
      if (method === 'PUT') return reply({ ...settings, ...JSON.parse(init!.body as string) })
      return reply(settings)
    }
    if (url === '/api/limits') return reply({ down: 0, up: 0, kept: null })
    if (url === '/api/saved') return reply({ saved: [] })
    if (url === '/api/feeds') return reply({ feeds: [] })
    if (url === '/api/password') return reply(null, 204)
    if (url === '/api/logout') return reply(null, 204)
    return reply({}, 404)
  })
  vi.stubGlobal('fetch', fetchMock)
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } })
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  setUnauthorizedHandler(null)
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(o: { rtOK?: boolean; lastOKAt?: number; client?: ClientInfo } = {}) {
  const loc = memoryLocation({ path: '/settings', record: true })
  const page = (
    <Router hook={loc.hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Link href="/torrents">Torrents</Link>
          <Settings />
        </ToastProvider>
      </LiveProvider>
    </Router>
  )
  const view = render(o.client ? <ClientProvider info={o.client}>{page}</ClientProvider> : page)
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([torrent('a'.repeat(40), { label: 'Movies' }), torrent('b'.repeat(40), { label: 'Shows' })], { rtOK: o.rtOK ?? true, lastOKAt: o.lastOKAt ?? Math.floor(Date.now() / 1000) - 3 })))
  return { view, loc }
}
const sw = async () => (await screen.findByRole('switch', { name: 'Move finished downloads by label' })) as HTMLInputElement

describe('the default screen', () => {
  it('has four labelled groups, the switch off, and nothing serious for axe', async () => {
    const { view } = mount()
    const s = await sw()
    expect(s.checked).toBe(false)
    for (const g of ['Files', 'Waiting for you', 'Connection', 'Account']) expect(screen.getByRole('region', { name: g })).toBeTruthy()
    await screen.findByText('unix:/run/rtorrent.sock')
    expect(await seriousViolations(view.container)).toEqual([])
  })
  it('shows the switch as off until the server says otherwise', async () => {
    let release!: (r: Response) => void
    fetchMock.mockImplementationOnce(() => new Promise((r) => (release = r)))
    mount()
    expect(screen.queryByRole('switch', { name: 'Move finished downloads by label' })).toBeNull() // nothing to flip while loading
    release(reply(mover({ enabled: true })))
    expect((await sw()).checked).toBe(true)
  })
  it('cannot be turned on without a base folder', async () => {
    m = mover({ base: '' })
    mount()
    const s = await sw()
    expect(s.disabled).toBe(true)
    expect(screen.getByText('Choose the base folder below first.')).toBeTruthy()
    expect(s.getAttribute('aria-describedby')).toBeTruthy()
  })
})

describe('turning moving on', () => {
  it('opens a confirmation with the count and size, and sends nothing until it is confirmed', async () => {
    const { view } = mount()
    await userEvent.click(await sw())
    const d = await screen.findByRole('dialog')
    expect(within(d).getByText('3 finished torrents (4.5 GB) will move now.')).toBeTruthy()
    expect(within(d).getByText('/media', { exact: false })).toBeTruthy()
    expect(d.textContent).toContain('The files move on the disk. rtorrent keeps seeding them from the new place.')
    expect(d.textContent).toContain("can't put moved files back by itself")
    expect(document.activeElement).toBe(within(d).getByRole('button', { name: 'Cancel' }))
    expect(calls('PUT', '/api/mover')).toEqual([])
    expect((await sw()).checked).toBe(false) // the switch alone changed nothing
    expect(await seriousViolations(view.container)).toEqual([])
    await userEvent.click(within(d).getByRole('button', { name: 'Cancel' }))
    expect(calls('PUT', '/api/mover')).toEqual([])
    expect((await sw()).checked).toBe(false)
  })

  it('sends the count the person saw, then shows the switch on', async () => {
    mount()
    await userEvent.click(await sw())
    await userEvent.click(await screen.findByRole('button', { name: 'Turn on and move 3' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toEqual([{ enabled: true, base: '/media', overrides: {}, confirmCount: 3, revision: 1 }]))
    await waitFor(async () => expect((await sw()).checked).toBe(true))
    expect(await screen.findByText(/Moving is on. 3 finished torrents are moving now./)).toBeTruthy()
  })

  it('on a 409 shows the new count in the same dialog and asks again; it never confirms a number it did not show', async () => {
    let first = true
    putMover = (b) => {
      if (first) {
        first = false
        m = mover({ preview: { count: 5, bytes: 7 * GB } })
        return reply({ error: 'The number of torrents that would move has changed. Check the list and confirm again.', count: 5, bytes: 7 * GB }, 409)
      }
      expect(b.confirmCount).toBe(5)
      m = { ...m, enabled: true }
      return reply(m)
    }
    mount()
    await userEvent.click(await sw())
    await userEvent.click(await screen.findByRole('button', { name: 'Turn on and move 3' }))
    const d = await screen.findByRole('dialog')
    await within(d).findByText('5 finished torrents (7.0 GB) will move now.')
    expect(within(d).getByRole('alert').textContent).toContain('It is now 5')
    expect(await seriousViolations(document.body)).toEqual([]) // the refreshed dialog
    expect(calls('PUT', '/api/mover')).toHaveLength(1) // nothing was confirmed behind the person's back
    expect(calls('GET', '/api/mover')).toHaveLength(2) // load, and the check before the dialog; the 409's own count was used
    await userEvent.click(within(d).getByRole('button', { name: 'Turn on and move 5' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
    expect(calls('PUT', '/api/mover')[1].confirmCount).toBe(5)
  })

  it('still asks when nothing is waiting, and says what happens from then on', async () => {
    m = mover({ preview: { count: 0, bytes: 0 } })
    mount()
    await userEvent.click(await sw())
    const d = await screen.findByRole('dialog')
    expect(d.textContent).toContain('Nothing is waiting to move right now.')
    expect(d.textContent).toContain('From then on, each torrent that finishes will go to')
    await userEvent.click(within(d).getByRole('button', { name: 'Turn on' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')[0].confirmCount).toBe(0))
  })

  it('names labels that have a folder of their own', async () => {
    m = mover({ overrides: { Movies: '/mnt/films' } })
    mount()
    await userEvent.click(await sw())
    const d = await screen.findByRole('dialog')
    expect(within(d).getByText('/mnt/films')).toBeTruthy()
  })
})

describe('moving on: the file-moving edge cases', () => {
  const defer = () => {
    let release!: (r: Response) => void
    const p = new Promise<Response>((r) => (release = r))
    return { p, release }
  }

  it('Cancel is not live while the request is going out, and the switch still ends on', async () => {
    const d = defer()
    putMover = () => d.p
    mount()
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
    const cancel = within(dlg).getByRole('button', { name: 'Cancel' }) as HTMLButtonElement
    expect(cancel.disabled).toBe(true)
    expect(within(dlg).getByText(/It is being turned on/)).toBeTruthy()
    await userEvent.click(cancel)
    expect(screen.getByRole('dialog')).toBeTruthy() // still there
    m = { ...m, enabled: true }
    d.release(reply(m))
    await waitFor(async () => expect((await sw()).checked).toBe(true))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('a double click on the confirm button sends one request', async () => {
    const d = defer()
    putMover = () => d.p
    mount()
    await userEvent.click(await sw())
    const b = await screen.findByRole('button', { name: 'Turn on and move 3' })
    await userEvent.dblClick(b)
    b.focus()
    await userEvent.keyboard('{Enter}')
    expect(calls('PUT', '/api/mover')).toHaveLength(1)
    m = { ...m, enabled: true }
    d.release(reply(m))
    await waitFor(async () => expect((await sw()).checked).toBe(true))
  })

  const saveBase = async (to: string) => {
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.clear(input)
    await userEvent.type(input, to)
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
  }

  it('the switch is unavailable, with a reason, while a folder save is pending, and the save sends no "enabled"', async () => {
    const slow = defer()
    putMover = () => slow.p
    mount()
    await saveBase('/data/media')
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(1))
    const s = await sw()
    expect(s.disabled).toBe(true)
    expect(screen.getByText(/Saving your folder change/)).toBeTruthy()
    expect('enabled' in calls('PUT', '/api/mover')[0]).toBe(false)
    m = { ...m, base: '/data/media' }
    slow.release(reply(m))
    await waitFor(async () => expect((await sw()).disabled).toBe(false))
  })

  it('after the save lands the dialog names the new folder, and the enable sends that folder', async () => {
    mount()
    await saveBase('/data/media')
    await waitFor(async () => expect((await sw()).disabled).toBe(false))
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    expect(within(dlg).getByText('/data/media')).toBeTruthy()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
    expect(calls('PUT', '/api/mover')[1]).toEqual({ enabled: true, base: '/data/media', overrides: {}, confirmCount: 3, revision: 2 })
  })

  it('when the saved folders change between showing and confirming, nothing is sent; the dialog shows the new ones and asks again', async () => {
    mount()
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    expect(within(dlg).getByText('/media')).toBeTruthy()
    // a save lands behind the open dialog (the page is inert, so submit the form directly)
    const input = screen.getByRole('textbox', { name: 'Base folder', hidden: true }) as HTMLInputElement
    fireEvent.change(input, { target: { value: '/data/x' } })
    fireEvent.submit(input.closest('form')!)
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(1))
    m = { ...m, preview: { count: 4, bytes: 2 * GB } }
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
    await within(dlg).findByText('/data/x')
    expect(calls('PUT', '/api/mover')).toHaveLength(1) // only the folder save: no enable went out
    expect(within(dlg).getByRole('alert').textContent).toContain('Something changed while you were reading')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 4' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
    expect(calls('PUT', '/api/mover')[1]).toEqual({ enabled: true, base: '/data/x', overrides: {}, confirmCount: 4, revision: 2 })
  })

  it('an answer that arrives late, after a newer one, cannot undo a save', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const hung = defer()
      let n = 0
      putMover = (b) => {
        if (n++ === 0) return hung.p // the first save never answers in time
        m = { ...m, base: b.base as string }
        return reply(m)
      }
      mount()
      await saveBase('/data/old')
      await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(1))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(15100)
      })
      expect(await screen.findByText(/It may or may not have saved/)).toBeTruthy()
      // the person saves again; this one answers
      await saveBase('/data/new')
      await waitFor(() => expect((screen.getByRole('textbox', { name: 'Base folder' }) as HTMLInputElement).value).toBe('/data/new'))
      await screen.findByText('Saved')
      // now the first one answers, late, with the old folder
      hung.release(reply({ ...m, base: '/data/old' }))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100)
      })
      expect((screen.getByRole('textbox', { name: 'Base folder' }) as HTMLInputElement).value).toBe('/data/new')
    } finally {
      vi.useRealTimers()
    }
  })

  it('an unsaved base folder draft is not in the enable request, and the dialog says so', async () => {
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.clear(input)
    await userEvent.type(input, '/draft/only')
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    expect(dlg.textContent).toContain("You have folder changes you haven't saved. They are not used until you save them.")
    expect(within(dlg).getByText('/media')).toBeTruthy()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(1))
    expect(calls('PUT', '/api/mover')[0]).toEqual({ enabled: true, base: '/media', overrides: {}, confirmCount: 3, revision: 1 })
  })

  it('a request that never answers shows "Still waiting", can be closed, reads the real state, and does not block later requests', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      let n = 0
      putMover = (b) => {
        if (n++ === 0) return new Promise<Response>(() => {}) // never answers
        m = { ...m, base: b.base as string }
        return reply(m)
      }
      mount()
      await userEvent.click(await sw())
      const dlg = await screen.findByRole('dialog')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
      expect((within(dlg).getByRole('button', { name: 'Cancel' }) as HTMLButtonElement).disabled).toBe(true)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(15100)
      })
      expect(within(dlg).getByRole('alert').textContent).toContain("Agos hasn't answered. It may or may not have turned on.")
      const close = within(dlg).getByRole('button', { name: 'Close' }) as HTMLButtonElement
      expect(close.disabled).toBe(false)
      m = { ...m, enabled: true } // what the server really did
      const gets = calls('GET', '/api/mover').length
      await userEvent.click(close)
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
      await waitFor(() => expect(calls('GET', '/api/mover').length).toBeGreaterThan(gets))
      await waitFor(async () => expect((await sw()).checked).toBe(true)) // the switch shows what is true
      // a later request is not stuck behind the one that never answered
      await saveBase('/data/later')
      await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
      expect(await screen.findByText('Saved')).toBeTruthy()
    } finally {
      vi.useRealTimers()
    }
  })

  it('after a 409 the count shown is the one for the folders sent, even if they changed elsewhere', async () => {
    let first = true
    putMover = (b) => {
      if (first) {
        first = false
        // Folders were changed on another device: the count for the folders in THIS request is 4, not what GET would now say (9).
        m = mover({ preview: { count: 9, bytes: 1 * GB } })
        return reply({ error: 'changed', count: 4, bytes: 2 * GB }, 409)
      }
      expect(b.confirmCount).toBe(4)
      m = { ...m, enabled: true }
      return reply(m)
    }
    mount()
    await userEvent.click(await sw())
    await userEvent.click(await screen.findByRole('button', { name: 'Turn on and move 3' }))
    const dlg = await screen.findByRole('dialog')
    await within(dlg).findByText('4 finished torrents (2.0 GB) will move now.')
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 4' }))
    await waitFor(() => expect(calls('PUT', '/api/mover').at(-1)?.confirmCount).toBe(4))
  })

  it('lists every label folder in the confirmation, folding the rest behind "and N more"', async () => {
    const o: Record<string, string> = {}
    for (let i = 1; i <= 8; i++) o[`Label${i}`] = `/mnt/l${i}`
    m = mover({ overrides: o })
    mount()
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    expect(within(dlg).queryByText('/mnt/l8')).toBeNull()
    await userEvent.click(within(dlg).getByRole('button', { name: 'and 3 more' }))
    for (let i = 1; i <= 8; i++) expect(within(dlg).getByText(`/mnt/l${i}`)).toBeTruthy()
  })

  it('a failed count check says so in plain words and leaves the switch off', async () => {
    mount()
    const s = await sw()
    fetchMock.mockImplementationOnce(async () => reply({ error: 'Agos could not read rtorrent.' }, 502))
    await userEvent.click(s)
    expect(await screen.findByText(/Couldn't check what would move\. Agos could not read rtorrent\./)).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect((await sw()).checked).toBe(false)
  })

  it('a refused turn-off says so and the switch stays on', async () => {
    m = mover({ enabled: true })
    putMover = () => reply({ error: 'Agos could not save that.' }, 500)
    mount()
    await userEvent.click(await sw())
    expect(await screen.findByText(/Couldn't turn it off\. Agos could not save that\./)).toBeTruthy()
    await waitFor(async () => expect((await sw()).checked).toBe(true))
  })
})

describe('turning moving off', () => {
  it('is immediate, says running moves will finish, and offers no Undo', async () => {
    m = mover({ enabled: true })
    mount()
    const s = await sw()
    expect(s.checked).toBe(true)
    expect(await seriousViolations(document.body)).toEqual([]) // switched on
    await userEvent.click(s)
    await waitFor(() => expect(calls('PUT', '/api/mover')).toEqual([{ enabled: false, base: '/media', overrides: {}, revision: 1 }]))
    expect(await screen.findByText('Moving is off. Moves that are already running will finish. Turning it back on will ask again.')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Undo/ })).toBeNull()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect((await sw()).checked).toBe(false)
  })
  it('toggles with the Space key', async () => {
    m = mover({ enabled: true })
    mount()
    const s = await sw()
    s.focus()
    await userEvent.keyboard(' ')
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(1))
  })
})

describe('the folders', () => {
  it('checks the base folder before sending and shows the server’s refusal beside it', async () => {
    mount()
    const input = (await screen.findByRole('textbox', { name: 'Base folder' })) as HTMLInputElement
    await userEvent.clear(input)
    await userEvent.type(input, 'media')
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
    expect(await screen.findByText('Type the full path, starting with /.')).toBeTruthy()
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(calls('PUT', '/api/mover')).toEqual([])
    await userEvent.clear(input)
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
    expect(await screen.findByText('Type the folder to move them to.')).toBeTruthy()
    putMover = () => reply({ error: 'The folder for moved downloads must be a full path, such as /data/media.' }, 400)
    await userEvent.type(input, '/nowhere')
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
    expect((await screen.findByRole('alert')).textContent).toContain('must be a full path')
    expect(input.getAttribute('aria-describedby')).toContain(screen.getByRole('alert').id)
    expect(await seriousViolations(document.body)).toEqual([]) // a field with an error
  })

  it('saves a base folder with a clear Saved state and does not touch the switch', async () => {
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.clear(input)
    await userEvent.type(input, '/data/media')
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
    await waitFor(() => expect(calls('PUT', '/api/mover')).toEqual([{ base: '/data/media', overrides: {}, revision: 1 }]))
    expect(await screen.findByText('Saved')).toBeTruthy()
    expect((await sw()).checked).toBe(false)
  })

  it('says, before saving, whether existing torrents will move, while the switch is on', async () => {
    m = mover({ enabled: true })
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    expect(screen.queryByText(/Files already moved stay where they are/)).toBeNull()
    await userEvent.type(input, '2')
    expect(screen.getByText(/Files already moved stay where they are\. Moves that are queued but haven't started, and torrents that finish from now on, will use the new folder\./)).toBeTruthy()
  })

  it('saves a folder for one label and keeps the others', async () => {
    m = mover({ overrides: { Shows: '/mnt/tv' } })
    mount()
    await userEvent.click(await screen.findByText('Folders for individual labels'))
    const films = await screen.findByRole('textbox', { name: 'Folder for the label Movies' })
    expect((films as HTMLInputElement).placeholder).toBe('/media/Movies')
    await userEvent.type(films, '/mnt/films')
    await userEvent.click(within(films.closest('form')!).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toEqual([{ base: '/media', overrides: { Shows: '/mnt/tv', Movies: '/mnt/films' }, revision: 1 }]))
  })
})

describe('Waiting for you', () => {
  it('saves the label to leave out and the disk limit, and refuses a bad percentage in words', async () => {
    mount()
    await userEvent.type(await screen.findByRole('textbox', { name: 'Label to leave out' }), 'Keep')
    const group = screen.getByRole('region', { name: 'Waiting for you' })
    await userEvent.click(within(group).getAllByRole('button', { name: 'Save' })[0])
    await waitFor(() => expect(calls('PUT', '/api/settings')).toEqual([{ 'attention.excludeLabel': 'Keep' }]))
    const pct = within(group).getByRole('textbox', { name: 'Free space, in percent' })
    await userEvent.clear(pct)
    await userEvent.type(pct, '90')
    await userEvent.click(within(pct.closest('form')!).getByRole('button', { name: 'Save' }))
    expect(await within(group).findByText('Use a number from 0 to 50. 0 turns the warning off.')).toBeTruthy()
    await userEvent.clear(pct)
    await userEvent.type(pct, '7.5')
    await userEvent.click(within(pct.closest('form')!).getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(calls('PUT', '/api/settings')[1]).toEqual({ 'disk.minFreePercent': 7.5 }))
  })
})

describe('Connection', () => {
  it('shows the address read-only with a copy button, and the state in words', async () => {
    mount()
    expect(await screen.findByText('Answering')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }))
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith('unix:/run/rtorrent.sock')
    expect(await screen.findByText('Address copied.')).toBeTruthy()
    expect(screen.getByText(/3 s ago/)).toBeTruthy()
  })
  it('says how long rtorrent has not answered', async () => {
    mount({ rtOK: false, lastOKAt: Math.floor(Date.now() / 1000) - 40 })
    expect(await screen.findByText(/Not answering for 4\d s/)).toBeTruthy()
    expect(screen.getByText('Last answer').closest('.srow')!.textContent).toMatch(/4\d s ago/)
  })
})

describe('Account', () => {
  const open = async () => {
    await userEvent.click(await screen.findByRole('button', { name: /Change password/ }))
  }
  it('states the rules first and asks for the current password and the new one twice', async () => {
    const { view } = mount()
    await open()
    expect(screen.getByText(/Use at least 10 characters/)).toBeTruthy()
    const cur = screen.getByLabelText('Current password')
    expect(cur.getAttribute('autocomplete')).toBe('current-password')
    expect(screen.getByLabelText('New password').getAttribute('autocomplete')).toBe('new-password')
    expect(screen.getByLabelText('New password again').getAttribute('autocomplete')).toBe('new-password')
    await userEvent.click(within(cur.closest('form')!).getByRole('button', { name: 'Change password' }))
    expect(await screen.findByText('Type your current password.')).toBeTruthy()
    expect(screen.getByText('Use at least 10 characters.')).toBeTruthy()
    expect(fetchMock.mock.calls.some((c) => c[0] === '/api/password')).toBe(false)
    expect(await seriousViolations(view.container)).toEqual([])
  })
  it('refuses two new passwords that differ, then changes it and stays signed in', async () => {
    const out = vi.fn()
    setUnauthorizedHandler(out)
    mount()
    await open()
    await userEvent.type(screen.getByLabelText('Current password'), 'old password!')
    await userEvent.type(screen.getByLabelText('New password'), 'a brand new password')
    await userEvent.type(screen.getByLabelText('New password again'), 'a brand new passwore')
    const form = screen.getByLabelText('Current password').closest('form')!
    await userEvent.click(within(form).getByRole('button', { name: 'Change password' }))
    expect(await screen.findByText('These two don’t match.')).toBeTruthy()
    await userEvent.clear(screen.getByLabelText('New password again'))
    await userEvent.type(screen.getByLabelText('New password again'), 'a brand new password')
    await userEvent.click(within(form).getByRole('button', { name: 'Change password' }))
    await waitFor(() => expect(calls('POST', '/api/password')).toEqual([{ current: 'old password!', new: 'a brand new password' }]))
    expect(await screen.findByText(/Password changed. You stay signed in here/)).toBeTruthy()
    expect(out).not.toHaveBeenCalled()
  })
  it('shows a wrong current password beside that field', async () => {
    fetchMock.mockImplementation(async (url: string) => (url === '/api/password' ? reply({ error: "That isn't your current password." }, 403) : url === '/api/settings' ? reply(settings) : reply(m)))
    mount()
    await open()
    await userEvent.type(screen.getByLabelText('Current password'), 'wrong')
    await userEvent.type(screen.getByLabelText('New password'), 'a brand new password')
    await userEvent.type(screen.getByLabelText('New password again'), 'a brand new password')
    await userEvent.click(within(screen.getByLabelText('Current password').closest('form')!).getByRole('button', { name: 'Change password' }))
    const err = await screen.findByText("That isn't your current password.")
    expect(screen.getByLabelText('Current password').getAttribute('aria-describedby')).toBe(err.id)
  })
  it('signs out with a plain button, not a dangerous one', async () => {
    const out = vi.fn()
    setUnauthorizedHandler(out)
    mount()
    const b = await screen.findByRole('button', { name: 'Sign out' })
    expect(b.className).not.toContain('danger')
    await userEvent.click(b)
    await waitFor(() => expect(out).toHaveBeenCalled())
    expect(calls('POST', '/api/logout')).toHaveLength(1)
  })
})

describe('leaving with unsaved changes', () => {
  it('asks first, and Stay keeps the edit', async () => {
    const { loc } = mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.type(input, '2')
    await userEvent.click(screen.getByRole('link', { name: 'Torrents' }))
    const d = await screen.findByRole('dialog')
    expect(within(d).getByRole('heading').textContent).toBe('Leave without saving?')
    expect(document.activeElement).toBe(within(d).getByRole('button', { name: 'Stay and keep editing' }))
    await userEvent.click(within(d).getByRole('button', { name: 'Stay and keep editing' }))
    expect(loc.history?.at(-1)).toBe('/settings')
    expect((input as HTMLInputElement).value).toBe('/media2')
    await userEvent.click(screen.getByRole('link', { name: 'Torrents' }))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Leave and lose changes' }))
    await waitFor(() => expect(loc.history?.at(-1)).toBe('/torrents'))
  })
  it('asks when the browser Back button is pressed, too', async () => {
    const push = vi.spyOn(window.history, 'pushState')
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.type(input, '2')
    expect(push).toHaveBeenCalledTimes(1) // the extra entry Back will land on
    window.dispatchEvent(new PopStateEvent('popstate'))
    const d = await screen.findByRole('dialog')
    expect(within(d).getByRole('heading').textContent).toBe('Leave without saving?')
    await userEvent.click(within(d).getByRole('button', { name: 'Stay and keep editing' }))
    expect(push).toHaveBeenCalledTimes(2) // guarded again
    expect(back).not.toHaveBeenCalled()
    window.dispatchEvent(new PopStateEvent('popstate'))
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Leave and lose changes' }))
    expect(back).toHaveBeenCalledTimes(1) // one more step back, out of the screen
    push.mockRestore()
    back.mockRestore()
  })
  it('takes its extra history entry off again once the edit is saved or undone', async () => {
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.type(input, '2')
    await userEvent.type(input, '{Backspace}')
    await waitFor(() => expect(back).toHaveBeenCalledTimes(1))
    back.mockRestore()
  })
  it('leaves in one step when the edit was saved or undone before Back was pressed', async () => {
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.type(input, '2')
    await userEvent.type(input, '{Backspace}')
    await waitFor(() => expect(back).toHaveBeenCalledTimes(1)) // our own entry comes off
    back.mockClear()
    window.dispatchEvent(new PopStateEvent('popstate')) // the traversal we started landing
    expect(back).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
    back.mockRestore()
  })
  it('does not ask when a field goes clean and dirty again before the step back has landed', async () => {
    const push = vi.spyOn(window.history, 'pushState')
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    mount()
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.type(input, '2')
    await userEvent.type(input, '{Backspace}')
    await waitFor(() => expect(back).toHaveBeenCalledTimes(1))
    await userEvent.type(input, '3') // dirty again; the step back has not landed yet
    expect(push).toHaveBeenCalledTimes(1) // not pushed on top of the traversal in flight
    window.dispatchEvent(new PopStateEvent('popstate')) // our own traversal lands
    expect(screen.queryByRole('dialog')).toBeNull() // it is not the person's Back
    expect(push).toHaveBeenCalledTimes(2) // and the page is guarded again
    window.dispatchEvent(new PopStateEvent('popstate')) // the person's Back
    expect(await screen.findByRole('dialog')).toBeTruthy()
    push.mockRestore()
    back.mockRestore()
  })
  it('keeps guarding a label draft whose row is filtered out of sight', async () => {
    const o: Record<string, string> = {}
    for (let i = 1; i <= 9; i++) o[`Lab${i}`] = `/mnt/l${i}`
    m = mover({ overrides: o })
    mount()
    await userEvent.click(await screen.findByText('Folders for individual labels'))
    await userEvent.type(await screen.findByRole('textbox', { name: 'Folder for the label Lab1' }), 'x')
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search labels' }), 'Lab9') // Lab1's row goes away
    expect(screen.queryByRole('textbox', { name: 'Folder for the label Lab1' })).toBeNull()
    await userEvent.click(screen.getByRole('link', { name: 'Torrents' }))
    expect((await screen.findByRole('dialog')).textContent).toContain('Leave without saving?')
  })
  it('does not touch the history when signing out unmounts the screen with edits', async () => {
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    const { view } = mount()
    await userEvent.type(await screen.findByRole('textbox', { name: 'Base folder' }), '2')
    back.mockClear()
    view.unmount()
    await new Promise((r) => setTimeout(r, 20))
    expect(back).not.toHaveBeenCalled()
    back.mockRestore()
  })
  it('lets go straight away when nothing was changed', async () => {
    const { loc } = mount()
    await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.click(screen.getByRole('link', { name: 'Torrents' }))
    await waitFor(() => expect(loc.history?.at(-1)).toBe('/torrents'))
  })
})

describe('saves built from settings that changed since', () => {
  const defer = () => {
    let release!: (r: Response) => void
    const p = new Promise<Response>((r) => (release = r))
    return { p, release }
  }
  const saveBase = async (to: string) => {
    const input = await screen.findByRole('textbox', { name: 'Base folder' })
    await userEvent.clear(input)
    await userEvent.type(input, to)
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
  }
  const baseField = () => screen.getByRole('textbox', { name: 'Base folder' }) as HTMLInputElement

  it('a refused folder save says why, keeps what you typed, and the next save is built from what is saved now', async () => {
    mount()
    await screen.findByRole('textbox', { name: 'Base folder' })
    m = { ...m, base: '/elsewhere', revision: 2 } // changed on another device
    await saveBase('/data/new')
    expect(await screen.findByText(/The mover's settings were changed since this page loaded them/)).toBeTruthy()
    expect(calls('PUT', '/api/mover')).toHaveLength(1) // nothing was sent again behind your back
    expect(baseField().value).toBe('/data/new')
    expect(m.base).toBe('/elsewhere')
    await userEvent.click(screen.getAllByRole('button', { name: 'Save' })[0])
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
    expect(calls('PUT', '/api/mover')[1]).toEqual({ base: '/data/new', overrides: {}, revision: 2 })
    expect(await screen.findByText('Saved')).toBeTruthy()
  })

  it('a refused enable shows the settings saved now in the dialog and asks again', async () => {
    mount()
    await userEvent.click(await sw())
    const dlg = await screen.findByRole('dialog')
    m = { ...m, base: '/other', preview: { count: 6, bytes: 1 * GB }, revision: 2 } // changed on another device
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
    await within(dlg).findByText('/other')
    expect(within(dlg).getByRole('alert').textContent).toContain('Something changed while you were reading')
    expect(calls('PUT', '/api/mover')).toHaveLength(1)
    expect(m.enabled).toBe(false)
    await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 6' }))
    await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
    expect(calls('PUT', '/api/mover')[1]).toEqual({ enabled: true, base: '/other', overrides: {}, confirmCount: 6, revision: 2 })
  })

  it('a hung folder save that lands after a confirmed enable changes nothing, and the switch stays on', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const hung = defer()
      let held: Record<string, unknown> | null = null
      const server = putMover
      putMover = (b) => {
        if (!held) {
          held = b // the first save hangs
          return hung.p
        }
        return server(b)
      }
      mount()
      await saveBase('/data/old')
      await act(async () => {
        await vi.advanceTimersByTimeAsync(15100)
      })
      expect(await screen.findByText(/It may or may not have saved/)).toBeTruthy()
      await userEvent.click(await sw())
      const dlg = await screen.findByRole('dialog')
      await userEvent.click(within(dlg).getByRole('button', { name: 'Turn on and move 3' }))
      await waitFor(async () => expect((await sw()).checked).toBe(true))
      // the hung save reaches the server now, built from the revision before the enable
      hung.release(await server(held!))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(100)
      })
      expect(m).toMatchObject({ enabled: true, base: '/media' })
      expect((await sw()).checked).toBe(true)
      expect(calls('PUT', '/api/mover')).toHaveLength(2)
    } finally {
      vi.useRealTimers()
    }
  })

  it('the wait for an answer starts when a request goes out, not when it was queued behind a slow one', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      putMover = () => new Promise<Response>(() => {}) // nothing answers
      mount()
      await saveBase('/data/a')
      await act(async () => {
        await vi.advanceTimersByTimeAsync(10000)
      })
      // the second save is a label's folder, so its message is in its own row
      await userEvent.click(screen.getByText('Folders for individual labels'))
      const row = screen.getByRole('textbox', { name: 'Folder for the label Movies' }).closest('li') as HTMLElement
      await userEvent.type(within(row).getByRole('textbox'), '/mnt/films')
      await userEvent.click(within(row).getByRole('button', { name: 'Save' })) // queued: the first has had 10 s of its 15
      expect(calls('PUT', '/api/mover')).toHaveLength(1)
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5100)
      })
      // the first was given up on at 15 s, so the second went out then
      await waitFor(() => expect(calls('PUT', '/api/mover')).toHaveLength(2))
      await act(async () => {
        await vi.advanceTimersByTimeAsync(11000) // 16 s after it was queued, 11 s after it went out
      })
      expect(within(row).queryByText(/It may or may not have saved/)).toBeNull()
      await act(async () => {
        await vi.advanceTimersByTimeAsync(4500) // 15.5 s after it went out
      })
      expect(await within(row).findByText(/It may or may not have saved/)).toBeTruthy()
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('This device', () => {
  afterEach(() => {
    delete (navigator as { registerProtocolHandler?: unknown }).registerProtocolHandler
  })

  it('is not shown where the browser offers neither installing nor magnet links', async () => {
    mount()
    await screen.findByRole('heading', { name: 'Account' })
    expect(screen.queryByRole('heading', { name: 'This device' })).toBeNull()
  })

  it('offers magnet links where the browser can take them, and says what happens next', async () => {
    const register = vi.fn()
    Object.defineProperty(navigator, 'registerProtocolHandler', { value: register, configurable: true })
    mount()
    await screen.findByRole('heading', { name: 'This device' })
    expect(screen.queryByRole('button', { name: 'Install' })).toBeNull() // no offer from the browser, so no button
    fireEvent.click(screen.getByRole('button', { name: 'Set up' }))
    expect(register).toHaveBeenCalledWith('magnet', expect.stringMatching(/\/add\?magnet=%s$/))
    expect(screen.getByText('Your browser asks you to confirm. Say yes there.')).toBeTruthy()
  })
})

describe('with qBittorrent', () => {
  const qbitSettings = { 'attention.excludeLabel': '', 'disk.minFreePercent': 10, clientAddress: 'http://qbit.example:8080' }
  const seen = () => fetchMock.mock.calls.map((c) => c[0])
  function qbit(body: Record<string, unknown> = qbitSettings) {
    const was = fetchMock.getMockImplementation()!
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => (url === '/api/settings' && !init?.method ? reply(body) : was(url, init)))
    return mount({ client: QBIT })
  }

  it('shows no Mover, no ruTorrent import and no disk warning, and never asks for the mover', async () => {
    qbit()
    await screen.findByText('http://qbit.example:8080')
    expect(screen.queryByRole('region', { name: 'Files' })).toBeNull()
    expect(screen.queryByRole('switch', { name: 'Move finished downloads by label' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Bring your filters over from ruTorrent' })).toBeNull()
    expect(screen.queryByText('Warn when a disk is nearly full')).toBeNull()
    expect(seen()).not.toContain('/api/mover')
  })

  it('shows the row "qBittorrent address" with what the server sent', async () => {
    qbit()
    const row = await screen.findByText('qBittorrent address')
    expect(row).toBeTruthy()
    expect(screen.getByText('Where Agos reaches qBittorrent. Set when Agos starts, so it can\'t be changed here.')).toBeTruthy()
    expect(screen.queryByText(/rtorrent/)).toBeNull()
  })

  it('says where finished downloads stay when automatic torrent management is off', async () => {
    qbit({ ...qbitSettings, autoManagement: false })
    expect(await screen.findByText("Finished downloads stay in qBittorrent's default folder. To file them by label, turn on Automatic torrent management in qBittorrent's Downloads settings.")).toBeTruthy()
  })

  it('says nothing about it when it is on', async () => {
    qbit({ ...qbitSettings, autoManagement: true })
    await screen.findByText('http://qbit.example:8080')
    expect(screen.queryByText(/Automatic torrent management/)).toBeNull()
  })

  it('says nothing about it when the server does not say', async () => {
    qbit()
    await screen.findByText('http://qbit.example:8080')
    expect(screen.queryByText(/Automatic torrent management/)).toBeNull()
  })

  it('names qBittorrent on the speed limits', async () => {
    qbit()
    expect(await screen.findByText('The most qBittorrent receives. 0 means no limit.')).toBeTruthy()
  })
})
