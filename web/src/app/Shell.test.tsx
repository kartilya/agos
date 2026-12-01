import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, snapshot, torrent } from '../test/fakes'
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
