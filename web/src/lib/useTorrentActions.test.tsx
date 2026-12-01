import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { ToastProvider } from '../components/Toasts'
import { FakeEventSource, QBIT, snapshot, torrent } from '../test/fakes'
import { ClientProvider } from './client'
import { LiveProvider, LiveStore } from './live'
import { useTorrentActions } from './useTorrentActions'

const fetchMock = vi.fn()
beforeEach(() => {
  vi.useFakeTimers()
  FakeEventSource.all = []
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ ids: ['1'] }), { status: 202, headers: { 'Content-Type': 'application/json' } }))
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

function Probe() {
  const a = useTorrentActions()
  return <button onClick={() => void a.simple('stop', [torrent('h')])}>stop {a.busy.has('h') ? 'busy' : 'idle'}</button>
}

it('the 1.5 s spinner timer is cleared when the screen goes away, so nothing runs after unmount', async () => {
  const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  const view = render(
    <LiveProvider store={store}>
      <ToastProvider>
        <Probe />
      </ToastProvider>
    </LiveProvider>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([torrent('h')])))
  await act(async () => screen.getByText(/^stop /).click())
  expect(screen.getByText(/^stop /).textContent).toBe('stop busy') // accepted: the spinner is held
  const before = vi.getTimerCount()
  view.unmount()
  // the toast's own timer is gone with the provider; the spinner's must be too
  expect(vi.getTimerCount()).toBeLessThan(before)
  expect(vi.getTimerCount()).toBe(0)
  store.disconnect()
})

it('a second request for the same action on the same torrent, while the first is on its way, is not sent', async () => {
  let release: () => void = () => {}
  fetchMock.mockImplementation(
    () => new Promise<Response>((res) => (release = () => res(new Response(JSON.stringify({ ids: ['1'] }), { status: 202, headers: { 'Content-Type': 'application/json' } })))),
  )
  const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  render(
    <LiveProvider store={store}>
      <ToastProvider>
        <Probe />
      </ToastProvider>
    </LiveProvider>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([torrent('h')])))
  const button = screen.getByText(/^stop /)
  await act(async () => {
    button.click()
    button.click()
  })
  expect(fetchMock.mock.calls.filter((c) => c[0] === '/api/actions')).toHaveLength(1)
  await act(async () => release())
  // once it has finished, the same action can be sent again
  fetchMock.mockImplementation(async () => new Response(JSON.stringify({ ids: ['2'] }), { status: 202, headers: { 'Content-Type': 'application/json' } }))
  await act(async () => button.click())
  expect(fetchMock.mock.calls.filter((c) => c[0] === '/api/actions')).toHaveLength(2)
  store.disconnect()
})

it('labelling asks for the mover only when the client has one', async () => {
  vi.useRealTimers()
  const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  function Label() {
    const a = useTorrentActions()
    return <button onClick={() => void a.label('TV', [torrent('h', { complete: true })])}>label</button>
  }
  render(
    <ClientProvider info={QBIT}>
      <LiveProvider store={store}>
        <ToastProvider>
          <Label />
        </ToastProvider>
      </LiveProvider>
    </ClientProvider>,
  )
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot([torrent('h')])))
  await act(async () => screen.getByText('label').click())
  expect(fetchMock.mock.calls.some((c) => c[0] === '/api/actions')).toBe(true)
  expect(fetchMock.mock.calls.some((c) => c[0] === '/api/mover')).toBe(false)
})
