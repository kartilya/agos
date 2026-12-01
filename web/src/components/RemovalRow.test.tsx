import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LiveProvider, LiveStore } from '../lib/live'
import { clearRemoval, startRemoval } from '../lib/removal'
import { FakeEventSource, snapshot } from '../test/fakes'
import { RemovalRow } from './RemovalRow'

let store: LiveStore
let es: FakeEventSource
const act1 = (id: string, state: 'pending' | 'running' | 'done' | 'failed') => ({ id, kind: 'remove', hash: id, label: id, state, error: '', attempts: 0, at: 1 }) as const

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
  FakeEventSource.all = []
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  render(
    <LiveProvider store={store}>
      <RemovalRow />
    </LiveProvider>,
  )
  es = FakeEventSource.all[0]
})
afterEach(() => {
  act(() => clearRemoval())
  store.disconnect()
  vi.useRealTimers()
})

describe('RemovalRow', () => {
  it('counts finished actions by id, then says what was removed and goes away', () => {
    act(() => es.emit('snapshot', snapshot([], { pending: ['a', 'b', 'c'].map((i) => act1(i, 'pending')) })))
    act(() => startRemoval(['a', 'b', 'c'], 'remove'))
    expect(screen.getByRole('status').textContent).toBe('Removing 3 torrents · 0 done')
    act(() => es.emit('action', act1('a', 'done')))
    expect(screen.getByRole('status').textContent).toBe('Removing 3 torrents · 1 done')
    const bar = screen.getByRole('progressbar')
    expect(bar.getAttribute('aria-valuenow')).toBe('1')
    expect(bar.getAttribute('aria-valuemax')).toBe('3')
    act(() => es.emit('action', act1('b', 'done')))
    act(() => es.emit('action', act1('c', 'done')))
    expect(screen.getByRole('status').textContent).toBe('Removed 3 torrents.')
    expect(screen.queryByRole('progressbar')).toBeNull()
    act(() => {
      vi.advanceTimersByTime(7000)
    })
    expect(screen.getByRole('status').textContent).toBe('')
  })
  it('says how many could not be removed', () => {
    act(() => es.emit('snapshot', snapshot([], { pending: ['a', 'b', 'c'].map((i) => act1(i, 'pending')) })))
    act(() => startRemoval(['a', 'b', 'c'], 'remove'))
    act(() => es.emit('action', act1('a', 'done')))
    act(() => es.emit('action', act1('b', 'failed')))
    act(() => es.emit('action', act1('c', 'failed')))
    expect(screen.getByRole('status').textContent).toBe("Removed 1. 2 couldn't be removed.")
  })
  it('counts an action that finished before the ids came back', () => {
    act(() => es.emit('snapshot', snapshot([])))
    act(() => es.emit('action', act1('a', 'done')))
    act(() => startRemoval(['a', 'b'], 'stop'))
    expect(screen.getByRole('status').textContent).toBe('Stopping 2 torrents · 1 done')
  })
})
