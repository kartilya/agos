import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { LiveProvider, LiveStore } from '../lib/live'
import { clearRemoval, startRemoval } from '../lib/removal'
import { FakeEventSource, snapshot } from '../test/fakes'
import { RemovalToast } from './RemovalToast'
import { ToastProvider } from './Toasts'

let store: LiveStore
let es: FakeEventSource
const act1 = (id: string, state: 'pending' | 'done' | 'failed') => ({ id, kind: 'remove', hash: id, label: id, state, error: '', attempts: 0, at: 1 }) as const

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  FakeEventSource.all = []
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  render(
    <LiveProvider store={store}>
      <ToastProvider>
        <RemovalToast />
      </ToastProvider>
    </LiveProvider>,
  )
  es = FakeEventSource.all[0]
})
afterEach(() => {
  act(() => clearRemoval())
  store.disconnect()
  vi.useRealTimers()
})

it('says nothing while the removal runs, then one toast when the last one finishes', () => {
  act(() => es.emit('snapshot', snapshot([], { pending: ['a', 'b'].map((i) => act1(i, 'pending')) })))
  act(() => startRemoval(['a', 'b'], 'remove'))
  act(() => es.emit('action', act1('a', 'done')))
  expect(screen.queryByText(/Removed/)).toBeNull()
  act(() => es.emit('action', act1('b', 'done')))
  expect(screen.getAllByText('Removed 2 torrents.')).toHaveLength(1)
  act(() => {
    vi.advanceTimersByTime(3000)
  })
  expect(screen.getAllByText('Removed 2 torrents.')).toHaveLength(1)
})

it('a removal with failures says how many, in a toast that stays', () => {
  act(() => es.emit('snapshot', snapshot([], { pending: ['a', 'b'].map((i) => act1(i, 'pending')) })))
  act(() => startRemoval(['a', 'b'], 'remove'))
  act(() => es.emit('action', act1('a', 'done')))
  act(() => es.emit('action', act1('b', 'failed')))
  act(() => {
    vi.advanceTimersByTime(60_000)
  })
  expect(screen.getByText("Removed 1. 1 couldn't be removed.")).toBeTruthy()
})

it('still says so after the stream went quiet (a phone that slept): ids it never heard about count after the grace', () => {
  act(() => es.emit('snapshot', snapshot([])))
  act(() => startRemoval(['a', 'b'], 'remove'))
  expect(screen.queryByText(/Removed/)).toBeNull()
  act(() => {
    vi.advanceTimersByTime(31_000)
  })
  expect(screen.getByText('Removed 2 torrents.')).toBeTruthy()
})
