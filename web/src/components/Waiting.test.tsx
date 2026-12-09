import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Router } from 'wouter'
import { memoryLocation } from 'wouter/memory-location'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientProvider } from '../lib/client'
import { LiveProvider, LiveStore } from '../lib/live'
import type { AttentionItem } from '../lib/types'
import { FakeEventSource, QBIT, snapshot } from '../test/fakes'
import { ToastProvider } from './Toasts'
import { Waiting } from './Waiting'

const fetchMock = vi.fn()
let store: LiveStore
const reply = (body: unknown, status = 200) => new Response(status === 204 ? null : JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const grab: AttentionItem = {
  kind: 'grab', hash: '', name: 'Severance S03E06', reason: 'The tracker refused it three times.', since: Math.floor(Date.now() / 1000) - 600, actions: ['dismissGrab'],
  grab: { id: 12, showId: 3, show: 'Severance' },
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  store.disconnect()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function mount(items: AttentionItem[] = [grab], o: { qbit?: boolean; reason?: 'signin_refused' } = {}) {
  const page = (
    <Router hook={memoryLocation({ path: '/' }).hook}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Waiting />
        </ToastProvider>
      </LiveProvider>
    </Router>
  )
  render(o.qbit ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
  const es = FakeEventSource.all[0]
  act(() => es.emit('snapshot', snapshot([], { reason: o.reason })))
  act(() => es.emit('attention', items))
}

describe('a failed grab on the Waiting card', () => {
  it("says what couldn't be got and why, and links to the follow", () => {
    mount()
    expect(screen.getByText("Couldn't get Severance S03E06")).toBeTruthy()
    expect(screen.getByText('The tracker refused it three times.')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Open the follow' }).getAttribute('href')).toBe('/following/3')
  })

  it('hides the card at once on Dismiss and calls DELETE /api/grabs/12', async () => {
    fetchMock.mockImplementation(async () => reply(null, 204))
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByText("Couldn't get Severance S03E06")).toBeNull()
    const call = fetchMock.mock.calls.find((c) => c[0] === '/api/grabs/12')
    expect(call?.[1]?.method).toBe('DELETE')
  })

  it('puts the card back, with a toast, when the server refuses', async () => {
    fetchMock.mockImplementation(async () => reply({ error: 'Only a failed grab can be dismissed.' }, 409))
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Dismiss' }))
    await waitFor(() => expect(screen.getByText("Couldn't get Severance S03E06")).toBeTruthy())
    expect(screen.getByText(/Couldn't dismiss Severance S03E06/)).toBeTruthy()
  })
})

describe('a check that stays queued', () => {
  it('says the torrent is stuck at checking, with the reason the server gives', () => {
    mount([{ kind: 'check_stuck', hash: 's1', name: 'Batwheels.S03.1080p.WEB.H264-SCENE', reason: 'rtorrent queued its check and never ran it. Agos restarted the check 3 times.', since: 0, actions: ['recheck', 'remove'] }])
    expect(screen.getByText('Batwheels.S03.1080p.WEB.H264-SCENE is stuck at checking')).toBeTruthy()
    expect(screen.getByText('rtorrent queued its check and never ran it. Agos restarted the check 3 times.')).toBeTruthy()
  })
})

describe('an error card and what covers it', () => {
  const err = (cover?: AttentionItem['cover']): AttentionItem => ({
    kind: 'torrent_error', hash: 'e1', name: 'Zephyr.Harbour.S02E05.1080p.WEB-GRP', reason: 'The tracker no longer lists this torrent.', since: 0, actions: ['remove', 'removeData'],
    ...(cover ? { cover } : {}),
  })
  const mountErr = (cover?: AttentionItem['cover']) => {
    mount([err(cover)])
  }
  it('names the season pack, linked to its page', () => {
    mountErr({ kind: 'pack', hash: 'p1', name: 'Zephyr.Harbour.S02.1080p.WEB-GRP', more: 0 })
    expect(screen.getByText(/You have the season pack:/)).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Zephyr.Harbour.S02.1080p.WEB-GRP' }).getAttribute('href')).toBe('/torrents/p1')
  })
  it('says how many more when there are several', () => {
    mountErr({ kind: 'pack', hash: 'p1', name: 'Pack', more: 2 })
    expect(screen.getByText(/and 2 more/)).toBeTruthy()
  })
  it('names another copy of the episode', () => {
    mountErr({ kind: 'episode', hash: 'c9', name: 'Zephyr.Harbour.S02E05.2160p.WEB-OTHER', more: 0 })
    expect(screen.getByText(/You have another copy of this episode:/)).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Zephyr.Harbour.S02E05.2160p.WEB-OTHER' }).getAttribute('href')).toBe('/torrents/c9')
    expect(screen.queryByText(/more/)).toBeNull()
  })
  it('offers a name that differs by a year as one to check, never as a copy you have', () => {
    mountErr({ kind: 'similar', hash: 's4', name: 'Zephyr.Harbour.2026.S02.2160p.WEB-GRP', more: 1 })
    expect(screen.getByText(/This may be the same episode:/)).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Zephyr.Harbour.2026.S02.2160p.WEB-GRP' }).getAttribute('href')).toBe('/torrents/s4')
    expect(screen.getByText(/and 1 more\. The names differ by a year, so check it is the same show before you delete files\./)).toBeTruthy()
    expect(screen.queryByText(/You have/)).toBeNull()
    expect(screen.queryByText(/No season pack/)).toBeNull()
  })
  it('says when nothing else covers it', () => {
    mountErr({ kind: 'none', hash: '', name: '', more: 0 })
    expect(screen.getByText('No season pack or other copy of this episode in rtorrent.')).toBeTruthy()
  })
  it('flips from none to the season pack when the next attention update carries it, with no reload', () => {
    mountErr({ kind: 'none', hash: '', name: '', more: 0 })
    expect(screen.getByText('No season pack or other copy of this episode in rtorrent.')).toBeTruthy()
    act(() => FakeEventSource.all[0].emit('attention', [err({ kind: 'pack', hash: 'p1', name: 'Zephyr.Harbour.S02.1080p.WEB-GRP', more: 0 })]))
    expect(screen.queryByText(/No season pack/)).toBeNull()
    expect(screen.getByRole('link', { name: 'Zephyr.Harbour.S02.1080p.WEB-GRP' }).getAttribute('href')).toBe('/torrents/p1')
  })
  it('adds nothing when the name is not one episode', () => {
    mountErr()
    expect(screen.queryByText(/season pack|another copy|other copy/)).toBeNull()
  })
})

describe('with qBittorrent', () => {
  const since = Math.floor(Date.now() / 1000) - 60
  it("names it on an error card with no message and on a card for a torrent it no longer has", () => {
    mount([{ kind: 'torrent_error', hash: 'e1', name: 'Gone.S01', reason: 'Has an error:', since, actions: ['remove'] }], { qbit: true })
    expect(screen.getByText('qBittorrent reports a problem with it.')).toBeTruthy()
    expect(screen.getByText('It is no longer in qBittorrent.')).toBeTruthy()
  })
  it("says the copy of the episode is not in qBittorrent", () => {
    mount([{ kind: 'torrent_error', hash: 'e1', name: 'Gone.S01E01', reason: 'x', since, actions: [], cover: { kind: 'none', hash: '', name: '', more: 0 } }], { qbit: true })
    expect(screen.getByText('No season pack or other copy of this episode in qBittorrent.')).toBeTruthy()
  })
  it("names it when it isn't answering, unless it refused the sign-in (the banner says that)", () => {
    const down: AttentionItem = { kind: 'rtorrent_unreachable', hash: '', name: '', reason: "qBittorrent hasn't answered for 5 min.", since, actions: null }
    mount([down], { qbit: true })
    expect(screen.getByText("qBittorrent isn't answering")).toBeTruthy()
    cleanup()
    mount([down], { qbit: true, reason: 'signin_refused' })
    expect(screen.queryByText("qBittorrent isn't answering")).toBeNull()
  })
})
