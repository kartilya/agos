import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from 'vitest'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, QBIT, snapshot, torrent } from '../test/fakes'
import { ClientProvider } from '../lib/client'
import { LiveProvider, LiveStore } from '../lib/live'
import { Shell } from './Shell'

let store: LiveStore
let es: FakeEventSource

beforeEach(() => {
  FakeEventSource.all = []
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => store.disconnect())

function mount(path = '/') {
  const { hook } = memoryLocation({ path })
  const view = render(
    <Router hook={hook}>
      <LiveProvider store={store}>
        <Shell title="Home" subtitle="Nothing needs you">
          <p>Page body</p>
        </Shell>
      </LiveProvider>
    </Router>,
  )
  es = FakeEventSource.all[0]
  return view
}
const send = (m: ReturnType<typeof snapshot>) => act(() => es.emit('snapshot', m))

describe('Shell', () => {
  it('puts the speeds in the tab title while anything moves, and only the screen name when still', () => {
    mount()
    expect(document.title).toBe('Home · Agos')
    const totals = { count: 1, downloading: 1, seeding: 0, stopped: 0, errors: 0, upRate: 2 * 1024 * 1024, downRate: 5 * 1024 * 1024 }
    send(snapshot([torrent('h1')], { totals }))
    expect(document.title).toBe('↓ 5.0 MB/s ↑ 2.0 MB/s · Home · Agos')
    send(snapshot([torrent('h1')], { totals: { ...totals, downRate: 0 } }))
    expect(document.title).toBe('↑ 2.0 MB/s · Home · Agos')
    send(snapshot([torrent('h1')], { totals: { ...totals, downRate: 0, upRate: 0 } }))
    expect(document.title).toBe('Home · Agos')
  })

  it('has the rail, the header and the page', () => {
    mount()
    const nav = screen.getByRole('navigation', { name: 'Main' })
    for (const n of ['Home', 'Torrents', 'Following', 'Activity', 'Settings']) {
      expect(within(nav).getByRole('link', { name: n })).toBeTruthy()
    }
    expect(screen.getByRole('heading', { level: 1, name: 'Home' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Add torrents' })).toBeTruthy()
    expect(screen.getByText('Page body')).toBeTruthy()
  })

  it('marks the current page', () => {
    mount('/')
    expect(screen.getByRole('link', { name: 'Home' }).getAttribute('aria-current')).toBe('page')
    expect(screen.getByRole('link', { name: 'Torrents' }).getAttribute('aria-current')).toBeNull()
  })

  it('keeps Torrents current on a torrent page', () => {
    mount('/torrents/abc')
    expect(screen.getByRole('link', { name: 'Torrents' }).getAttribute('aria-current')).toBe('page')
  })

  it('shows Following as a link between Torrents and Activity', () => {
    mount()
    const links = screen.getAllByRole('link').map((l) => l.textContent)
    expect(links.indexOf('Following')).toBe(links.indexOf('Torrents') + 1)
    expect(links.indexOf('Activity')).toBe(links.indexOf('Following') + 1)
    expect(screen.queryByText('Soon')).toBeNull()
  })

  it('marks Following as the current page on a follow', () => {
    mount('/following/3')
    expect(screen.getByRole('link', { name: 'Following' }).getAttribute('aria-current')).toBe('page')
  })

  it('shows no banner while rtorrent answers', async () => {
    mount()
    await send(snapshot([torrent('a')]))
    expect(screen.queryByText(/hasn't answered/)).toBeNull()
    expect(screen.queryByText(/Reconnecting/)).toBeNull()
    expect(screen.getByRole('status').textContent).toBe('')
  })

  it('says which tracker is not answering, and tells a screen reader without the count', async () => {
    mount()
    const down = (h: string) => torrent(h, { tracker: 'one.example', message: 'Tracker: [Timed out]' })
    await send(snapshot([down('a'), down('b'), down('c'), torrent('d', { tracker: 'two.example' })]))
    const notice = screen.getByText("The tracker one.example isn't answering.", { selector: 'strong' }).closest('.notice')!
    expect(notice.textContent).toContain('3 torrents are waiting for it')
    expect(notice.textContent).toContain("There's nothing you need to do.")
    expect(screen.getByRole('status').textContent).toBe("The tracker one.example isn't answering.")
    await send(snapshot([torrent('a', { tracker: 'one.example' }), torrent('d', { tracker: 'two.example' })]))
    expect(screen.queryByText(/isn't answering/)).toBeNull()
  })

  describe('when rtorrent has not answered', () => {
    beforeEach(() => {
      vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] })
      vi.setSystemTime(new Date(2_000_000 * 1000))
    })
    afterEach(() => vi.useRealTimers())

    it('says for how long and that the state is the last known', async () => {
      mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 2_000_000 - 40 }))
      expect(screen.getByText("rtorrent hasn't answered for 40 s. Showing the last known state.")).toBeTruthy()
    })

    it('says so plainly when rtorrent has never answered', async () => {
      mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 0 }))
      expect(screen.getByText("rtorrent hasn't answered yet.")).toBeTruthy()
    })

    it('shows minutes once it is long', async () => {
      mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 2_000_000 - 200 }))
      expect(screen.getByText(/hasn't answered for 3 min 20 s\./)).toBeTruthy()
    })

    it('announces once: the live region holds a steady sentence while the count ticks', async () => {
      mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 2_000_000 - 40 }))
      const region = screen.getByRole('status')
      const changes: string[] = []
      new MutationObserver(() => changes.push(region.textContent ?? '')).observe(region, {
        childList: true, characterData: true, subtree: true,
      })
      expect(region.textContent).toBe("rtorrent hasn't answered. Showing the last known state.")
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000)
      })
      expect(screen.getByText(/hasn't answered for 45 s\./)).toBeTruthy() // the visible count moved on
      expect(region.textContent).toBe("rtorrent hasn't answered. Showing the last known state.")
      expect(changes).toEqual([]) // and the live region was not touched
      // the ticking banner is not in the live region and is hidden from screen readers
      expect(region.contains(screen.getByText(/for 45 s/))).toBe(false)
      expect(screen.getByText(/for 45 s/).getAttribute('aria-hidden')).toBe('true')
    })

    it('says rtorrent is answering again, then goes quiet', async () => {
      mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 1 }))
      expect(screen.getByRole('status').textContent).not.toBe('')
      act(() => es.emit('patch', { rev: 2, upsert: [], remove: [], rtOK: true, lastOKAt: 2_000_000, totals: snapshot([]).totals }))
      expect(screen.getByRole('status').textContent).toBe('rtorrent is answering again.')
      expect(screen.getAllByText('rtorrent is answering again.')).toHaveLength(2) // the live region and the brief notice
      await act(async () => {
        await vi.advanceTimersByTimeAsync(6100)
      })
      expect(screen.getByRole('status').textContent).toBe('')
      expect(screen.queryByText('rtorrent is answering again.')).toBeNull()
    })

    it('says nothing about recovery when there was never any trouble', async () => {
      mount()
      await send(snapshot([]))
      expect(screen.getByRole('status').textContent).toBe('')
    })
  })

  it('says Reconnecting when the stream drops, instead of the rtorrent banner', async () => {
    mount()
    await send(snapshot([], { rtOK: false, lastOKAt: 5 }))
    act(() => es.fail())
    expect(screen.getByRole('status').textContent).toBe('Reconnecting. Showing the last known state.')
    expect(screen.getByText('Reconnecting. Showing the last known state.', { selector: '.notice' })).toBeTruthy()
    expect(screen.queryByText(/hasn't answered/)).toBeNull()
  })

  it('Tab visits the skip link, rail, speeds, mode toggle and Add torrents in order', async () => {
    const user = userEvent.setup()
    mount()
    const order: string[] = []
    for (let i = 0; i < 9; i++) {
      await user.tab()
      const el = document.activeElement as HTMLElement
      order.push(el.getAttribute('aria-label') ?? el.textContent ?? '')
    }
    expect(order).toEqual([
      'Skip to content', 'Home', 'Torrents', 'Following', 'Activity', 'Settings', 'Download—Upload—', 'Dark mode', 'Add torrents',
    ])
    await user.tab()
    expect(document.activeElement).toBe(document.body) // past the last control, focus leaves the page
  })

  it('the mode toggle switches, stores the choice and reports its state', async () => {
    const user = userEvent.setup()
    document.documentElement.setAttribute('data-mode', 'light')
    mount()
    const toggle = screen.getByRole('button', { name: 'Dark mode' })
    expect(toggle.getAttribute('aria-pressed')).toBe('false')
    await user.click(toggle)
    expect(document.documentElement.getAttribute('data-mode')).toBe('dark')
    expect(localStorage.getItem('agos-mode')).toBe('dark')
    expect(toggle.getAttribute('aria-pressed')).toBe('true')
    await user.keyboard('{Enter}')
    expect(document.documentElement.getAttribute('data-mode')).toBe('light')
  })

  describe.each(['light', 'dark'])('axe in %s mode', (mode) => {
    beforeEach(() => document.documentElement.setAttribute('data-mode', mode))
    it('finds nothing serious in the shell', async () => {
      const { container } = mount()
      await send(snapshot([torrent('a')]))
      expect(await seriousViolations(container)).toEqual([])
    })
    it('finds nothing serious with the rtorrent banner', async () => {
      const { container } = mount()
      await send(snapshot([], { rtOK: false, lastOKAt: 1 }))
      expect(screen.getByRole('status').textContent).toContain("hasn't answered")
      expect(await seriousViolations(container)).toEqual([])
    })
    it('finds nothing serious while reconnecting', async () => {
      const { container } = mount()
      await send(snapshot([]))
      act(() => es.fail())
      expect(await seriousViolations(container)).toEqual([])
    })
  })
})

describe('with qBittorrent', () => {
  const fetchMock = vi.fn()
  const reply = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  let refresh: Mock<() => void>
  beforeEach(() => {
    refresh = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    vi.unstubAllGlobals()
    fetchMock.mockReset()
  })
  function open() {
    const { hook } = memoryLocation({ path: '/' })
    render(
      <Router hook={hook}>
        <ClientProvider info={QBIT} refresh={refresh}>
          <LiveProvider store={store}>
            <Shell title="Home">
              <p>Page body</p>
            </Shell>
          </LiveProvider>
        </ClientProvider>
      </Router>,
    )
    es = FakeEventSource.all[0]
  }
  const refused = () => send(snapshot([torrent('h1')], { rtOK: false, lastOKAt: 0, reason: 'signin_refused' }))
  const retries = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/client/retry')

  it('names qBittorrent when it has not answered', async () => {
    open()
    send(snapshot([torrent('h1')], { rtOK: false, lastOKAt: 0 }))
    expect(await screen.findByText("qBittorrent hasn't answered yet.")).toBeTruthy()
    expect(screen.queryByText(/rtorrent/)).toBeNull()
  })

  it('says when qBittorrent is answering again', async () => {
    open()
    send(snapshot([torrent('h1')], { rtOK: false, lastOKAt: 0 }))
    send(snapshot([torrent('h1')], { rtOK: true, lastOKAt: 100 }))
    expect(await screen.findAllByText('qBittorrent is answering again.')).toHaveLength(2) // the live region and the brief notice
  })

  it('shows the refusal and one Retry button, and not the plain not-answering banner', async () => {
    open()
    await refused()
    const alert = screen.getByRole('alert')
    expect(within(alert).getByText('qBittorrent refused the name or password Agos was given.')).toBeTruthy()
    expect(within(alert).getByRole('button', { name: 'Retry' })).toBeTruthy()
    expect(screen.queryByText(/hasn't answered/)).toBeNull()
  })

  it('posts to retry once, is disabled while it runs, then asks for the capabilities again', async () => {
    let release!: (r: Response) => void
    fetchMock.mockImplementation(() => new Promise<Response>((r) => (release = r)))
    open()
    await refused()
    const button = screen.getByRole('button', { name: 'Retry' })
    await userEvent.click(button)
    await userEvent.click(button)
    expect(retries()).toHaveLength(1)
    expect(retries()[0][1].method).toBe('POST')
    expect((screen.getByRole('button', { name: 'Trying…' }) as HTMLButtonElement).disabled).toBe(true)
    release(reply(null, 204))
    await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1))
    // Accepted: the button stays off, and a line says what is awaited, outside the alert.
    expect((screen.getByRole('button', { name: 'Retry' }) as HTMLButtonElement).disabled).toBe(true)
    const line = screen.getByText('Signed in. Waiting for the next update.')
    expect(line.getAttribute('role')).toBe('status')
    expect(screen.getByRole('alert').contains(line)).toBe(false)
  })

  it('brings the button back when the stream reports the refusal again', async () => {
    fetchMock.mockImplementation(async () => reply(null, 204))
    open()
    await refused()
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await screen.findByText('Signed in. Waiting for the next update.')
    await send(snapshot([torrent('h1')], { rtOK: false, lastOKAt: 7, reason: 'signin_refused' }))
    await waitFor(() => expect((screen.getByRole('button', { name: 'Retry' }) as HTMLButtonElement).disabled).toBe(false))
    expect(screen.queryByText('Signed in. Waiting for the next update.')).toBeNull()
  })

  it("shows the server's sentence when the retry is refused or gets no answer", async () => {
    fetchMock.mockImplementationOnce(async () => reply({ error: 'qBittorrent refused the name or password.' }, 409))
    open()
    await refused()
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('qBittorrent refused the name or password.')).toBeTruthy()
    expect(refresh).not.toHaveBeenCalled()
    fetchMock.mockImplementationOnce(async () => reply({ error: "qBittorrent hasn't answered. Try again in a moment." }, 503))
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText("qBittorrent hasn't answered. Try again in a moment.")).toBeTruthy()
  })

  it('takes the banner away when the stream says the client answers', async () => {
    open()
    await refused()
    send(snapshot([torrent('h1')], { rtOK: true, lastOKAt: 100 }))
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })
})
