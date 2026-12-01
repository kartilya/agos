import { render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { LiveProvider, LiveStore } from './live'
import { FakeEventSource } from '../test/fakes'

function show(state: 'hidden' | 'visible') {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state })
  document.dispatchEvent(new Event('visibilitychange'))
}

describe('LiveProvider follows the tab', () => {
  beforeEach(() => {
    FakeEventSource.all = []
    show('visible')
  })
  afterEach(() => show('visible'))

  it('closes the stream when the tab is hidden and opens a new one when it is shown', () => {
    const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
    const { unmount } = render(<LiveProvider store={store}>x</LiveProvider>)
    expect(FakeEventSource.all).toHaveLength(1)
    show('hidden')
    expect(FakeEventSource.all[0].closed).toBe(true)
    show('visible')
    expect(FakeEventSource.all).toHaveLength(2)
    expect(FakeEventSource.all[1].closed).toBe(false)
    unmount()
    expect(FakeEventSource.all[1].closed).toBe(true)
    show('hidden') // the listener is gone with the provider
    show('visible')
    expect(FakeEventSource.all).toHaveLength(2)
  })

  it('opens no stream for a tab that starts hidden, until it is shown', () => {
    show('hidden')
    const store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
    render(<LiveProvider store={store}>x</LiveProvider>)
    expect(FakeEventSource.all).toHaveLength(0)
    show('visible')
    expect(FakeEventSource.all).toHaveLength(1)
  })
})
