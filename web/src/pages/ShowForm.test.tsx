import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { LiveProvider, LiveStore } from '../lib/live'
import { looksLikeRelease, newSpec, wordsOf, type Feed, type Preview, type PreviewRow, type Show } from '../lib/shows'
import { resetShows } from '../lib/useShows'
import { seriousViolations } from '../test/axe'
import { ClientProvider } from '../lib/client'
import { FakeEventSource, QBIT, snapshot, torrent } from '../test/fakes'
import { releaseName, ShowForm } from './ShowForm'

const fetchMock = vi.fn()
let store: LiveStore
let location: ReturnType<typeof memoryLocation>
const reply = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

const feed = (id: number, o: Partial<Feed> = {}): Feed => ({
  id,
  name: `Feed ${id}`,
  url: 'https://feed.example/…',
  label: 'TV',
  every: 300,
  enabled: true,
  checked: 1,
  ok: 1,
  error: '',
  items: 10,
  ...o,
})
const preview = (o: Partial<Preview> = {}): Preview => ({
  text: 'Get the best copy of each new Severance episode.',
  days: 12,
  grabbed: 2,
  skipped: 5,
  rows: [
    {
      title: 'Severance - S03E04 [ 2026 ] [ MKV | 2160p ] [ Uploader: Anonymous ] [ Severance.S03E04.2160p.DV.WEB-DL-GRP ]',
      do: 'grab',
      reason: 'The usual best copy (2160p DV.HDR)',
      at: 1,
      episode: 'S03E04',
      quality: '2160p DV',
    },
    {
      title: 'Severance - S03E04 [ 2026 ] [ MKV | 1080p ] [ Uploader: Anonymous ] [ Severance.S03E04.1080p.WEB-DL-GRP ]',
      do: 'skip',
      reason: 'A better copy was already listed',
      at: 1,
      episode: 'S03E04',
      quality: '1080p',
    },
  ],
  ...o,
})
const titleHits = [
  { title: 'Severance', key: 'severance', count: 212, usual: '2160p DV.HDR' },
  { title: 'Severance: The Lexington Letter', key: 'severance the lexington letter', count: 3, usual: '' },
]
let feeds: Feed[]
let shows: Show[]
let fromName: (body: { text: string }) => Promise<Response>
let previewImpl: (body: { name: string; spec: ReturnType<typeof newSpec> }) => Promise<Response>
const sent = (method: string, url: string) =>
  fetchMock.mock.calls.filter((c) => c[0] === url && (c[1]?.method ?? 'GET') === method).map((c) => (c[1]?.body ? JSON.parse(c[1].body) : undefined))

let grabsImpl: (url: string) => Promise<Response>
beforeEach(() => {
  grabsImpl = async () => reply({ total: 0, page: 1, pages: 1, per: 10, grabs: [] })
  resetShows()
  FakeEventSource.all = []
  feeds = [feed(1)]
  shows = []
  previewImpl = async () => reply(preview())
  fromName = async () => reply({ error: 'That does not read as a release.' }, 422)
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const body = init?.body ? JSON.parse(init.body as string) : undefined
    if (url === '/api/feeds') return reply({ feeds })
    if (url === '/api/shows' && method === 'GET') return reply({ shows })
    if (/^\/api\/shows\/\d+\/grabs/.test(url)) return grabsImpl(url)
    if (url.startsWith('/api/shows/titles')) return reply({ titles: titleHits })
    if (url === '/api/shows/from-name') return fromName(body)
    if (url === '/api/shows/preview') return previewImpl(body)
    if (url === '/api/shows' && method === 'POST') return reply({ id: 9, ...body }, 201)
    if (/^\/api\/shows\/\d+$/.test(url) && method === 'PUT') return reply({ id: 4, ...body })
    if (/^\/api\/shows\/\d+$/.test(url) && method === 'DELETE') return reply(null, 204)
    return reply({}, 404)
  })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(id: number | null = null, client?: typeof QBIT) {
  location = memoryLocation({ path: id === null ? '/following/new' : `/following/${id}`, record: true })
  const page = (
    <Router hook={location.hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <ShowForm id={id} />
        </ToastProvider>
      </LiveProvider>
    </Router>
  )
  const view = render(client ? <ClientProvider info={client}>{page}</ClientProvider> : page)
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([torrent('a', { label: 'TV' }), torrent('b', { label: 'Movies' })])))
  return view
}
const pressed = (name: string) => screen.getByRole('button', { name }).getAttribute('aria-pressed') === 'true'
const field = () => screen.getByRole('combobox', { name: 'Name' })
const ready = () => screen.findByRole('combobox', { name: 'Name' })
async function pickSeverance(user: ReturnType<typeof userEvent.setup>) {
  await user.click(field())
  await user.type(field(), 'Sever')
  const opt = await screen.findByRole('option', { name: /^Severance\s*212 releases/ })
  await user.click(opt)
}
const lastPreview = () => sent('POST', '/api/shows/preview').at(-1)

describe('the Name field', () => {
  it('lists the titles on the feeds with their counts and usual quality, and picking one sets the match to "is"', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Sever')
    const opt = await screen.findByRole('option', { name: /Severance\s*212 releases · usually 2160p DV\.HDR/ })
    expect(screen.getByRole('option', { name: /Lexington Letter\s*3 releases/ })).toBeTruthy()
    await user.click(opt)
    expect((field() as HTMLInputElement).value).toBe('Severance')
    await waitFor(() => expect(lastPreview()?.spec.match).toEqual({ mode: 'is', words: ['severance'] }))
    expect(lastPreview()?.name).toBe('Severance')
  })

  it('can be driven from the keyboard: arrows, Enter to pick, Escape to close', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Sever')
    await screen.findByRole('option', { name: /^Severance\s*212/ })
    await user.keyboard('{ArrowDown}')
    expect(field().getAttribute('aria-activedescendant')).toBeTruthy()
    expect(screen.getAllByRole('option')[0].getAttribute('aria-selected')).toBe('true')
    await user.keyboard('{Enter}')
    expect((field() as HTMLInputElement).value).toBe('Severance')
    expect(field().getAttribute('aria-expanded')).toBe('false')
    await waitFor(() => expect(lastPreview()?.spec.match.mode).toBe('is'))
  })

  it('uses "starts" and the typed words, normalised, when nothing is picked', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), "Grey's Anatomy & Co.")
    await waitFor(() => expect(lastPreview()?.spec.match).toEqual({ mode: 'starts', words: ['greys', 'anatomy', 'and', 'co'] }))
    expect(screen.getByText(/Whole words only: "moonshiner" won't match Moonshiners\./)).toBeTruthy()
  })

  it('names rtorrent in the label hint', async () => {
    mount()
    await ready()
    expect(screen.getByText('The label torrents from this follow get in rtorrent.')).toBeTruthy()
  })

  it('names qBittorrent in the label hint', async () => {
    mount(null, QBIT)
    await ready()
    expect(screen.getByText('The label torrents from this follow get in qBittorrent.')).toBeTruthy()
  })

  it('normalises what is typed the way the server does', () => {
    expect(wordsOf("Marvel's Agents: S.H.I.E.L.D. & friends")).toEqual(['marvels', 'agents', 's', 'h', 'i', 'e', 'l', 'd', 'and', 'friends'])
  })

  it('shows no match-mode select on a new show, and no whole-words hint once a title is picked', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    expect(screen.queryByRole('combobox', { name: 'How the name matches' })).toBeNull()
    await pickSeverance(user)
    expect(screen.queryByText(/Whole words only/)).toBeNull()
  })

  it('shows the select on a show that already matches by "contains", and a change is saved', async () => {
    const user = userEvent.setup()
    const s: Show = {
      id: 4,
      name: 'Love Island',
      enabled: true,
      source: 'rutorrent',
      text: 'x',
      usual: '',
      last: null,
      waiting: 0,
      grabs: 0,
      problem: '',
      titles: 3,
      spec: { ...newSpec(), match: { mode: 'contains', words: ['love', 'island'] }, since: 5 },
    }
    shows = [s]
    mount(4)
    const select = await screen.findByRole('combobox', { name: 'How the name matches' })
    expect((select as HTMLSelectElement).value).toBe('contains')
    expect(screen.getByText(/Whole words only/)).toBeTruthy()
    await user.selectOptions(select, 'starts')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(sent('PUT', '/api/shows/4')).toHaveLength(1))
    expect(sent('PUT', '/api/shows/4')[0].spec.match).toEqual({ mode: 'starts', words: ['love', 'island'] })
    expect(sent('PUT', '/api/shows/4')[0].enabled).toBe(true)
  })
})

describe('the choices', () => {
  it('starts from the defaults, with the first feed label', async () => {
    mount()
    await ready()
    expect(pressed('Best copy only')).toBe(true)
    expect(pressed('2160p')).toBe(true)
    expect(pressed('1080p')).toBe(true)
    expect(pressed('720p')).toBe(false)
    expect(pressed('Dolby Vision / HDR')).toBe(true)
    expect(pressed('3 hours')).toBe(true)
    expect(pressed('New from now on')).toBe(true)
    expect(pressed('Ignore it')).toBe(true)
    expect(pressed('Episodes and season packs')).toBe(true)
    expect(pressed('Anything with this name')).toBe(false)
    expect((screen.getByRole('combobox', { name: 'Where it goes' }) as HTMLSelectElement).value).toBe('TV')
  })

  it('hides the wait choice for "First to arrive" and brings it back for "Best copy only"', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    expect(screen.getByRole('group', { name: 'Wait for a better copy' })).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'First to arrive' }))
    expect(screen.queryByRole('group', { name: 'Wait for a better copy' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Best copy only' }))
    expect(screen.getByRole('group', { name: 'Wait for a better copy' })).toBeTruthy()
  })

  it('says what the show usually comes in under the wait choice, and that it is taken at once', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await pickSeverance(user)
    expect(screen.getByText("This usually comes in 2160p DV.HDR. That copy is taken as soon as it's listed.")).toBeTruthy()
  })

  it('shows the feeds choice only with more than one feed', async () => {
    mount()
    await ready()
    expect(screen.queryByRole('group', { name: 'Which feeds' })).toBeNull()
  })

  it('offers the feeds when there are two, and sends the chosen one', async () => {
    const user = userEvent.setup()
    feeds = [feed(1), feed(2, { name: 'Second' })]
    mount()
    await ready()
    expect(pressed('All feeds')).toBe(true)
    await user.click(screen.getByRole('button', { name: 'Second' }))
    expect(pressed('All feeds')).toBe(false)
    await user.type(field(), 'Severance')
    await waitFor(() => expect(lastPreview()?.spec.feeds).toEqual([2]))
  })

  it('"Anything" clears the sizes, and picking a size leaves it', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.click(screen.getByRole('button', { name: 'Anything' }))
    expect(pressed('2160p')).toBe(false)
    expect(pressed('Anything')).toBe(true)
    await user.click(screen.getByRole('button', { name: '720p' }))
    expect(pressed('Anything')).toBe(false)
    expect(pressed('720p')).toBe(true)
  })
})

describe('what the follow takes', () => {
  it('sits directly under Name, before Which copies, with its hint', async () => {
    mount()
    await ready()
    const legends = [...document.querySelectorAll('legend')].map((l) => l.textContent)
    expect(legends.indexOf('Take')).toBe(legends.indexOf('Which copies') - 1)
    expect(screen.getByText('Skips films, complete-series packs, extras and soundtracks.')).toBeTruthy()
  })

  it('switches to anything, sends it with the preview and the save, and keeps "This season"', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await pickSeverance(user)
    await user.click(screen.getByRole('button', { name: 'Anything with this name' }))
    expect(pressed('Anything with this name')).toBe(true)
    expect(pressed('Episodes and season packs')).toBe(false)
    expect(screen.getByRole('button', { name: 'This season' })).toBeTruthy()
    await waitFor(() => expect(lastPreview()?.spec.kind).toBe('any'))
    await user.click(screen.getByRole('button', { name: 'Follow Severance' }))
    await waitFor(() => expect(sent('POST', '/api/shows')).toHaveLength(1))
    expect(sent('POST', '/api/shows')[0].spec.kind).toBe('any')
  })

  it('reads a follow saved before the server knew kinds as episodes only, and saves it as such', async () => {
    const user = userEvent.setup()
    const old = { ...newSpec('TV'), match: { mode: 'is', words: ['severance'] }, since: 77 } as Partial<ReturnType<typeof newSpec>>
    delete old.kind
    shows = [{ id: 4, name: 'Severance', enabled: false, source: '', text: 'x', usual: '', last: null, waiting: 0, grabs: 0, problem: '', titles: 1, spec: old as ReturnType<typeof newSpec> }]
    mount(4)
    await screen.findByRole('button', { name: 'Save' })
    expect(pressed('Episodes and season packs')).toBe(true)
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(sent('PUT', '/api/shows/4')).toHaveLength(1))
    expect(sent('PUT', '/api/shows/4')[0].spec.kind).toBe('episodes')
  })
})

describe('the preview', () => {
  it('counts every outcome that is present in the header and leaves out zeros', async () => {
    const row = (d: PreviewRow['do'], i: number): PreviewRow => ({ title: `t${i}`, do: d, reason: 'r', at: 1, episode: 'S01E01', quality: '1080p' })
    previewImpl = async () =>
      reply(preview({ grabbed: 1, skipped: 2, rows: [row('grab', 1), row('skip', 2), row('skip', 3), row('wait', 4), row('wait', 5), row('wait', 6), row('had', 7)] }))
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Severance')
    expect(await screen.findByText(/last 12 days · 1 grabbed · 2 skipped · 3 waiting · 1 already have$/)).toBeTruthy()
  })

  it('reads just "3 waiting" when every row is waiting', async () => {
    const row = (i: number): PreviewRow => ({ title: `t${i}`, do: 'wait', reason: 'r', at: 1, episode: 'S01E01', quality: '1080p' })
    previewImpl = async () => reply(preview({ grabbed: 0, skipped: 0, rows: [row(1), row(2), row(3)] }))
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Severance')
    expect(await screen.findByText(/last 12 days · 3 waiting$/)).toBeTruthy()
  })

  it('gives the generic wait hint when the server has no usual copy for the title', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Severance:')
    await user.click(await screen.findByRole('option', { name: /Lexington Letter/ }))
    expect(screen.getByText('If a better copy may follow, Agos waits this long before taking the best one listed.')).toBeTruthy()
    expect(screen.queryByText(/usually comes in/)).toBeNull()
  })

  it('words the header for 0 and 1 days and never ends on a separator', async () => {
    const user = userEvent.setup()
    const row = (i: number): PreviewRow => ({ title: `t${i}`, do: 'wait', reason: 'r', at: 1, episode: 'S01E01', quality: '1080p' })
    previewImpl = async () => reply(preview({ days: 0, grabbed: 0, skipped: 0, rows: [] }))
    mount()
    await ready()
    await user.type(field(), 'Severance')
    expect(await screen.findByText('Your feeds have nothing listed to try this on yet')).toBeTruthy()
    previewImpl = async () => reply(preview({ days: 1, grabbed: 0, skipped: 0, rows: [row(1)] }))
    await user.type(field(), ' x')
    expect(await screen.findByText('Tried on what your feeds have listed in the last day · 1 waiting')).toBeTruthy()
  })

  it('shows the header, a tag and a reason per row, and the release name from the last bracket', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Severance')
    expect(await screen.findByText('Tried on what your feeds have listed in the last 12 days · 2 grabbed · 5 skipped')).toBeTruthy()
    expect(screen.getByText('The usual best copy (2160p DV.HDR)')).toBeTruthy()
    expect(screen.getByText('A better copy was already listed')).toBeTruthy()
    expect(screen.getByText('Grabbed')).toBeTruthy()
    expect(screen.getByText('Skipped')).toBeTruthy()
    expect(screen.getByText('Severance.S03E04.2160p.DV.WEB-DL-GRP')).toBeTruthy()
    expect(screen.getByText('Get the best copy of each new Severance episode.')).toBeTruthy()
  })

  it('shows skeleton rows while it is asked, never a loading string', async () => {
    const user = userEvent.setup()
    previewImpl = () => new Promise(() => {})
    mount()
    await ready()
    await user.type(field(), 'Sev')
    await screen.findByRole('status', { name: 'Working out what this would have done' })
    expect(screen.queryByText(/Loading…/)).toBeNull()
  })

  it('asks again after a change, once, 300 ms after the last one', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'Severance')
    await screen.findByText(/2 grabbed/)
    const before = sent('POST', '/api/shows/preview').length
    await user.click(screen.getByRole('button', { name: '720p' }))
    await user.click(screen.getByRole('button', { name: 'Remux' }))
    await waitFor(() => expect(sent('POST', '/api/shows/preview').length).toBe(before + 1))
    expect(lastPreview()?.spec.quality).toEqual(['2160p', '1080p', '720p'])
    expect(lastPreview()?.spec.extras.remux).toBe(true)
  })

  it('ignores a reply that arrives after a newer one', async () => {
    const user = userEvent.setup()
    const waiting: ((r: Response) => void)[] = []
    previewImpl = () => new Promise<Response>((res) => waiting.push(res))
    mount()
    await ready()
    await user.type(field(), 'Sev')
    await waitFor(() => expect(waiting).toHaveLength(1))
    await user.click(screen.getByRole('button', { name: '720p' }))
    await waitFor(() => expect(waiting).toHaveLength(2))
    await act(async () => waiting[1](reply(preview({ grabbed: 7, skipped: 1 }))))
    await screen.findByText(/7 grabbed · 1 skipped/)
    await act(async () => waiting[0](reply(preview({ grabbed: 99, skipped: 99 }))))
    expect(screen.queryByText(/99 grabbed/)).toBeNull()
    expect(screen.getByText(/7 grabbed · 1 skipped/)).toBeTruthy()
  })

  it('says when nothing on the feeds matches yet', async () => {
    const user = userEvent.setup()
    previewImpl = async () => reply(preview({ grabbed: 0, skipped: 0, rows: [] }))
    mount()
    await ready()
    await user.type(field(), 'Nothing')
    expect(await screen.findByText('Nothing on your feeds matches yet. It will start with the next release listed.')).toBeTruthy()
  })

  it('shortens a title to its last bracket block', () => {
    expect(releaseName('A - S01E01 [ 2026 ] [ x ] [ A.S01E01.1080p-GRP ]')).toBe('A.S01E01.1080p-GRP')
    expect(releaseName('No brackets here')).toBe('No brackets here')
  })
})

describe('saving', () => {
  it('sends the chosen spec and goes to the list with a toast', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await pickSeverance(user)
    await user.click(screen.getByRole('button', { name: 'First to arrive' }))
    await user.click(screen.getByRole('button', { name: '720p' }))
    await user.click(screen.getByRole('button', { name: 'Remux' }))
    await user.click(screen.getByRole('button', { name: 'Get it too' }))
    await user.click(screen.getByRole('button', { name: 'This season' }))
    await user.click(screen.getByRole('button', { name: 'Follow Severance' }))
    await waitFor(() => expect(sent('POST', '/api/shows')).toHaveLength(1))
    expect(sent('POST', '/api/shows')[0]).toEqual({
      name: 'Severance',
      enabled: true,
      spec: {
        match: { mode: 'is', words: ['severance'] },
        feeds: [],
        copies: 'first',
        quality: ['2160p', '1080p', '720p'],
        extras: { hdr: true, remux: true, surround: false },
        wait: 10800,
        from: 'season',
        later: 'also',
        label: 'TV',
        kind: 'episodes',
        since: 0,
      },
    })
    await waitFor(() => expect(location.history?.at(-1)).toBe('/following'))
    expect(screen.getByText('Following Severance.')).toBeTruthy()
  })

  it('asks for a name instead of sending nothing', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.click(screen.getByRole('button', { name: /Follow/ }))
    expect(screen.getByRole('alert').textContent).toMatch(/Type a name/)
    expect(field().getAttribute('aria-invalid')).toBe('true')
    expect(sent('POST', '/api/shows')).toHaveLength(0)
  })

  it("shows the server's sentence above the buttons and stays", async () => {
    const user = userEvent.setup()
    fetchMock.mockImplementation(async (url: string, init?: RequestInit) => {
      if (url === '/api/feeds') return reply({ feeds })
      if (url.startsWith('/api/shows/titles')) return reply({ titles: [] })
      if (url === '/api/shows/preview') return reply(preview())
      if (url === '/api/shows' && init?.method === 'POST') return reply({ error: 'There is already a show called "Severance".' }, 409)
      return reply({}, 404)
    })
    mount()
    await ready()
    await user.type(field(), 'Severance')
    await user.click(screen.getByRole('button', { name: 'Follow Severance' }))
    expect(await screen.findByText('There is already a show called "Severance".')).toBeTruthy()
    expect(location.history?.at(-1)).toBe('/following/new')
    expect((screen.getByRole('button', { name: 'Follow Severance' }) as HTMLButtonElement).disabled).toBe(false)
  })

  it('edits an existing show: Save, and a toast that says Saved.', async () => {
    const user = userEvent.setup()
    shows = [
      {
        id: 4,
        name: 'Severance',
        enabled: false,
        source: '',
        text: 'x',
        usual: '',
        last: null,
        waiting: 0,
        grabs: 0,
        problem: '',
        titles: 1,
        spec: { ...newSpec('TV'), match: { mode: 'is', words: ['severance'] }, since: 77 },
      },
    ]
    mount(4)
    await screen.findByRole('button', { name: 'Save' })
    expect((field() as HTMLInputElement).value).toBe('Severance')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(sent('PUT', '/api/shows/4')).toHaveLength(1))
    expect(sent('PUT', '/api/shows/4')[0].enabled).toBe(false)
    expect(await screen.findByText('Saved.')).toBeTruthy()
  })

  it('deletes after a confirmation that says torrents stay', async () => {
    const user = userEvent.setup()
    shows = [
      {
        id: 4,
        name: 'Severance',
        enabled: true,
        source: '',
        text: 'x',
        usual: '',
        last: null,
        waiting: 0,
        grabs: 0,
        problem: '',
        titles: 1,
        spec: { ...newSpec(), match: { mode: 'is', words: ['severance'] } },
      },
    ]
    mount(4)
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dlg = screen.getByRole('dialog', { name: 'Delete Severance?' })
    expect(within(dlg).getByText('Stops following Severance. Torrents already added stay.')).toBeTruthy()
    expect(sent('DELETE', '/api/shows/4')).toHaveLength(0)
    await user.click(within(dlg).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(sent('DELETE', '/api/shows/4')).toHaveLength(1))
    await waitFor(() => expect(location.history?.at(-1)).toBe('/following'))
  })

  it('says so when the show is gone', async () => {
    mount(77)
    expect(await screen.findByText('That follow is gone')).toBeTruthy()
  })

  it('has no serious accessibility violations', async () => {
    const user = userEvent.setup()
    const { container } = mount()
    await ready()
    await user.type(field(), 'Severance')
    await screen.findByText(/2 grabbed/)
    expect(await seriousViolations(container)).toEqual([])
  })
})

describe('pasting a torrent name', () => {
  const PASTED = '/Users/me/Downloads/Zephyr.Harbour.S02E05.1080p.iP.WEB-DL.AAC2.0.H.264-GRP.[TRK].torrent'
  const readReply = () =>
    reply({
      name: 'Zephyr Harbour',
      spec: { ...newSpec(''), match: { mode: 'is', words: ['zephyr', 'harbour'] }, quality: ['1080p'], copies: 'best' },
      read: { title: 'Zephyr Harbour', resolution: '1080p', hdr: '', kind: 'episode', known: true },
    })
  const paste = async (user: ReturnType<typeof userEvent.setup>, text = PASTED) => {
    await user.click(field())
    await user.paste(text)
  }

  it('fills the name, the match and the quality, and says what it read', async () => {
    fromName = async () => readReply()
    const user = userEvent.setup()
    mount()
    await ready()
    await paste(user)
    expect(await screen.findByText(/Read from the name: Zephyr Harbour · 1080p\. Change anything below\./)).toBeTruthy()
    expect((field() as HTMLInputElement).value).toBe('Zephyr Harbour')
    expect(pressed('1080p')).toBe(true)
    expect(pressed('2160p')).toBe(false)
    // the form's own default label stays
    expect((screen.getByRole('combobox', { name: 'Where it goes' }) as HTMLSelectElement).value).toBe('TV')
    await waitFor(() => expect(lastPreview()?.spec.match).toEqual({ mode: 'is', words: ['zephyr', 'harbour'] }))
    expect(lastPreview()?.name).toBe('Zephyr Harbour')
    expect(sent('POST', '/api/shows/from-name')).toEqual([{ text: PASTED }])
    expect(field().getAttribute('aria-expanded')).toBe('false')
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('takes the kind from the read: anything for a film-shaped name, episodes for an episode, and Undo restores it', async () => {
    const user = userEvent.setup()
    const film = 'Odyssey.2026.1080p.BluRay.x264-GRP'
    fromName = async (b) =>
      reply({
        name: b.text === film ? 'Odyssey' : 'Zephyr Harbour',
        spec: { ...newSpec(''), kind: b.text === film ? 'any' : 'episodes', match: { mode: 'starts', words: ['x'] }, quality: ['1080p'] },
        read: { title: 'X', resolution: '1080p', hdr: '', kind: b.text === film ? 'film' : 'episode', known: false },
      })
    mount()
    await ready()
    await paste(user, film)
    await screen.findByText(/Read from the name/)
    expect(pressed('Anything with this name')).toBe(true)
    await waitFor(() => expect(lastPreview()?.spec.kind).toBe('any'))
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect(pressed('Episodes and season packs')).toBe(true)
    await paste(user, 'Zephyr.Harbour.S02E05.1080p.WEB-DL-GRP')
    await screen.findByText(/Read from the name/)
    expect(pressed('Episodes and season packs')).toBe(true)
    // a read from an older server has no kind: episodes
    fromName = async () => reply({ name: 'Old', spec: { ...newSpec(''), kind: undefined, match: { mode: 'is', words: ['old'] } }, read: { title: 'Old', resolution: '', hdr: '', kind: 'episode', known: false } })
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    await user.click(screen.getByRole('button', { name: 'Anything with this name' }))
    await paste(user, 'Old.S01E01.1080p-GRP')
    await screen.findByText(/Read from the name: Old/)
    expect(pressed('Episodes and season packs')).toBe(true)
  })

  it('keeps the title list from opening over the pasted name while it is read', async () => {
    let release: (r: Response) => void = () => {}
    fromName = () => new Promise<Response>((r) => (release = r))
    const user = userEvent.setup()
    mount()
    await ready()
    await paste(user)
    await waitFor(() => expect(sent('POST', '/api/shows/from-name')).toHaveLength(1))
    expect(field().getAttribute('aria-expanded')).toBe('false')
    expect(sent('POST', '/api/shows/preview')).toHaveLength(0)
    release(readReply())
    expect(await screen.findByText(/Read from the name/)).toBeTruthy()
  })

  it('Undo puts back the text and the form from before the paste', async () => {
    fromName = async () => readReply()
    const user = userEvent.setup()
    mount()
    await ready()
    await paste(user)
    await screen.findByText(/Read from the name/)
    await user.click(screen.getByRole('button', { name: 'Undo' }))
    expect((field() as HTMLInputElement).value).toBe('')
    expect(screen.queryByText(/Read from the name/)).toBeNull()
    expect(pressed('2160p')).toBe(true)
    expect(pressed('1080p')).toBe(true)
  })

  it('shows the 422 sentence under the field and leaves the form as it was', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await paste(user, 'Some.Thing.With.Dots.2024.torrent')
    expect(await screen.findByText('That does not read as a release.')).toBeTruthy()
    expect(pressed('2160p')).toBe(true)
    expect(pressed('1080p')).toBe(true)
    expect(screen.queryByText(/Read from the name/)).toBeNull()
  })

  it('typing a plain name still searches the titles and never calls the route', async () => {
    const user = userEvent.setup()
    mount()
    await ready()
    await user.type(field(), 'sev')
    await screen.findByRole('option', { name: /^Severance\s*212/ })
    expect(sent('POST', '/api/shows/from-name')).toHaveLength(0)
  })

  it('is never asked when editing an existing follow', async () => {
    shows = [
      {
        id: 4, name: 'Severance', spec: { ...newSpec('TV'), match: { mode: 'is', words: ['severance'] } }, enabled: true, source: '',
        text: 'Get the best copy of each new Severance episode.', usual: '', last: null, waiting: 0, grabs: 0, problem: '', titles: 3,
      },
    ]
    const user = userEvent.setup()
    mount(4)
    await ready()
    await user.clear(field())
    await user.paste(PASTED)
    await new Promise((r) => setTimeout(r, 450))
    expect(sent('POST', '/api/shows/from-name')).toHaveLength(0)
  })
})

describe('looksLikeRelease', () => {
  it.each(['Quiet.Voyage.S11E03.1080p.iP.WEB-DL.AAC2.0.H.264-GRP.[TRK].torrent', '/a/b/Name', 'Some.Show.2024.WEB', 'Some.Show.1080p.x'])('reads %s as a release name', (t) => {
    expect(looksLikeRelease(t)).toBe(true)
  })
  it.each(['sev', 'Severance', "Grey's Anatomy & Co.", 'Marvel Agents of S.H.I.E.L.D.', '1883'])('reads %s as a title being typed', (t) => {
    expect(looksLikeRelease(t)).toBe(false)
  })
})
