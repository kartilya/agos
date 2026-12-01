import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { LiveStore, needsYou } from './live'
import type { AttentionItem } from './types'
import { FakeEventSource, patch, snapshot, torrent } from '../test/fakes'

let store: LiveStore
beforeEach(() => {
  FakeEventSource.all = []
  vi.useFakeTimers()
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
  store.connect()
})
afterEach(() => {
  store.disconnect()
  vi.useRealTimers()
})
const es = () => FakeEventSource.all[FakeEventSource.all.length - 1]

describe('LiveStore', () => {
  it('opens one stream on /api/events', () => {
    expect(FakeEventSource.all).toHaveLength(1)
    expect(es().url).toBe('/api/events')
    store.connect()
    expect(FakeEventSource.all).toHaveLength(1)
  })

  it('applies a snapshot', () => {
    es().emit('snapshot', snapshot([torrent('a'), torrent('b')], { pending: [] }))
    expect(store.getTorrents().map((t) => t.hash)).toEqual(['a', 'b'])
    expect(store.getLive().loaded).toBe(true)
    expect(store.getLive().rtOK).toBe(true)
    expect(store.getLive().connected).toBe(true)
  })

  it('a patch replaces only the changed torrents', () => {
    es().emit('snapshot', snapshot([torrent('a'), torrent('b'), torrent('c')]))
    const [a0, b0] = store.getTorrents()
    es().emit('patch', patch(2, { upsert: [torrent('b', { done: 80 })], remove: ['c'] }))
    const [a1, b1] = store.getTorrents()
    expect(store.getTorrents()).toHaveLength(2)
    expect(a1).toBe(a0) // same object
    expect(b1).not.toBe(b0)
    expect(b1.done).toBe(80)
    expect(store.getTorrent('c')).toBeUndefined()
    expect(store.getTorrent('a')).toBe(a0)
  })

  it('an upsert that changes nothing keeps the old object and the list', () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    const list = store.getTorrents()
    const a = store.getTorrent('a')
    es().emit('patch', patch(2, { upsert: [torrent('a')] }))
    expect(store.getTorrent('a')).toBe(a)
    expect(store.getTorrents()).toBe(list)
  })

  it('adds a new torrent from an upsert', () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    es().emit('patch', patch(2, { upsert: [torrent('z')] }))
    expect(store.getTorrents().map((t) => t.hash)).toEqual(['a', 'z'])
  })

  it('a patch carries the rtorrent state and totals', () => {
    es().emit('snapshot', snapshot([]))
    es().emit('patch', patch(2, { rtOK: false, lastOKAt: 990, totals: { count: 3, downloading: 0, seeding: 0, stopped: 0, errors: 0, upRate: 0, downRate: 0 } }))
    expect(store.getLive().rtOK).toBe(false)
    expect(store.getLive().lastOKAt).toBe(990)
    expect(store.getLive().totals.count).toBe(3)
  })

  it('ignores a patch the snapshot already includes', () => {
    es().emit('snapshot', snapshot([torrent('a')], { rev: 5 }))
    es().emit('patch', patch(5, { remove: ['a'] }))
    expect(store.getTorrents()).toHaveLength(1)
  })

  it('starts over from a new stream when a patch is missed', async () => {
    es().emit('snapshot', snapshot([torrent('a')], { rev: 1 }))
    const first = es()
    first.emit('patch', patch(4, { remove: ['a'] }))
    expect(first.closed).toBe(true)
    expect(store.getTorrents()).toHaveLength(1) // not applied
    await vi.advanceTimersByTimeAsync(1000)
    expect(FakeEventSource.all).toHaveLength(2)
  })

  it('tracks pending actions from the snapshot and action events', () => {
    const act = (id: string, state: 'pending' | 'running' | 'done' | 'failed') =>
      ({ id, kind: 'stop', hash: 'a', label: 'Stop A', state, error: '', attempts: 0, at: 1 }) as const
    es().emit('snapshot', snapshot([], { pending: [act('a1', 'pending')] }))
    expect(store.getLive().pending.map((p) => p.id)).toEqual(['a1'])
    es().emit('action', act('a2', 'pending'))
    es().emit('action', act('a1', 'running'))
    expect(store.getLive().pending.map((p) => `${p.id}:${p.state}`)).toEqual(['a1:running', 'a2:pending'])
    es().emit('action', act('a1', 'done'))
    expect(store.getLive().pending.map((p) => p.id)).toEqual(['a2'])
  })

  it('holds the attention list', () => {
    const item = { kind: 'unfiled', hash: 'a', name: 'A', reason: 'r', since: 1, actions: null }
    es().emit('attention', [item])
    expect(store.getLive().attention).toEqual([item])
    es().emit('attention', null)
    expect(store.getLive().attention).toEqual([])
  })

  it('says Reconnecting after a drop and retries with a growing delay', async () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    es().fail()
    expect(store.getLive().reconnecting).toBe(true)
    expect(store.getLive().connected).toBe(false)
    expect(store.getTorrents()).toHaveLength(1) // the last known state stays
    await vi.advanceTimersByTimeAsync(999)
    expect(FakeEventSource.all).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(FakeEventSource.all).toHaveLength(2)
    es().fail()
    await vi.advanceTimersByTimeAsync(1999)
    expect(FakeEventSource.all).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(FakeEventSource.all).toHaveLength(3)
  })

  it('goes back to a 1 s delay after a snapshot arrives', async () => {
    es().emit('snapshot', snapshot([]))
    es().fail()
    await vi.advanceTimersByTimeAsync(1000) // 1 s, next delay 2 s
    es().fail()
    await vi.advanceTimersByTimeAsync(2000) // 2 s, next delay 4 s
    expect(FakeEventSource.all).toHaveLength(3)
    es().emit('snapshot', snapshot([], { rev: 2 })) // connected again: start over
    es().fail()
    await vi.advanceTimersByTimeAsync(999)
    expect(FakeEventSource.all).toHaveLength(3)
    await vi.advanceTimersByTimeAsync(1)
    expect(FakeEventSource.all).toHaveLength(4)
  })

  it('a fresh snapshot after a drop keeps unchanged torrents and drops vanished ones', () => {
    es().emit('snapshot', snapshot([torrent('a'), torrent('b')], { rev: 3 }))
    const a = store.getTorrent('a')
    es().fail()
    return vi.advanceTimersByTimeAsync(1000).then(() => {
      es().emit('snapshot', snapshot([torrent('a')], { rev: 9 }))
      expect(store.getTorrent('a')).toBe(a)
      expect(store.getTorrent('b')).toBeUndefined()
      expect(store.getLive().reconnecting).toBe(false)
      expect(store.getLive().connected).toBe(true)
    })
  })

  it('stops retrying and reports a sign-out when the session is gone', async () => {
    store.disconnect()
    const onSignedOut = vi.fn()
    const s2 = new LiveStore({
      eventSource: FakeEventSource as unknown as typeof EventSource,
      probe: async () => false,
      onSignedOut,
    })
    s2.connect()
    es().fail()
    await vi.advanceTimersByTimeAsync(1000)
    expect(onSignedOut).toHaveBeenCalledTimes(1)
    const n = FakeEventSource.all.length
    await vi.advanceTimersByTimeAsync(60_000)
    expect(FakeEventSource.all).toHaveLength(n)
    s2.disconnect()
  })

  it('disconnect closes the stream and stops retries', () => {
    const first = es()
    store.disconnect()
    expect(first.closed).toBe(true)
    vi.advanceTimersByTime(60_000)
    expect(FakeEventSource.all).toHaveLength(1)
  })

  it('notifies subscribers once per change', () => {
    const fn = vi.fn()
    const off = store.subscribe(fn)
    es().emit('snapshot', snapshot([torrent('a')]))
    expect(fn).toHaveBeenCalledTimes(1)
    off()
    es().emit('patch', patch(2, { remove: ['a'] }))
    expect(fn).toHaveBeenCalledTimes(1)
  })

  it('a hidden tab closes its stream and a shown one opens a fresh one', () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    const first = es()
    store.pause()
    expect(first.closed).toBe(true)
    store.connect() // nothing opens while hidden
    expect(FakeEventSource.all).toHaveLength(1)
    expect(store.getTorrents()).toHaveLength(1) // what was shown stays
    store.resume()
    expect(FakeEventSource.all).toHaveLength(2)
    es().emit('snapshot', snapshot([torrent('a'), torrent('b')]))
    expect(store.getTorrents()).toHaveLength(2)
    store.resume() // already listening: no second stream
    expect(FakeEventSource.all).toHaveLength(2)
  })

  it('pausing cancels a pending reconnect and resume starts at once', () => {
    es().onerror?.()
    store.pause()
    vi.advanceTimersByTime(60_000)
    expect(FakeEventSource.all).toHaveLength(1)
    store.resume()
    expect(FakeEventSource.all).toHaveLength(2)
  })

  it('disconnect forgets the torrents, so a new sign-in never shows the old ones', () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    const seen = vi.fn()
    store.subscribe(seen)
    store.disconnect()
    expect(store.getTorrents()).toEqual([])
    expect(store.getLive().loaded).toBe(false)
    expect(seen).toHaveBeenCalled()
  })

  it('on return, a banner that was counting the silence gives way to reconnecting until the new snapshot', () => {
    es().emit('snapshot', snapshot([torrent('a')], { rtOK: false, lastOKAt: 5 }))
    store.pause()
    store.resume()
    expect(store.getLive().reconnecting).toBe(true)
    es().emit('snapshot', snapshot([torrent('a')], { rtOK: false, lastOKAt: 5 }))
    expect(store.getLive().reconnecting).toBe(false)
  })

  it('on return with rtorrent answering, nothing flashes', () => {
    es().emit('snapshot', snapshot([torrent('a')]))
    store.pause()
    store.resume()
    expect(store.getLive().reconnecting).toBe(false)
    expect(store.getLive().connected).toBe(true)
  })
})

describe('needsYou', () => {
  const down: AttentionItem = { kind: 'rtorrent_unreachable', hash: '', name: '', reason: 'x', since: 1, actions: null }
  const err: AttentionItem = { kind: 'torrent_error', hash: 'h', name: 'n', reason: 'x', since: 1, actions: ['remove'] }
  it('drops only the not-answering item, and only while the sign-in is refused', () => {
    expect(needsYou([down, err], 'signin_refused')).toEqual([err])
    expect(needsYou([down, err], undefined)).toEqual([down, err])
  })
})

describe('the reason the client is not answering', () => {
  it('is kept from a snapshot and a patch, and gone when a patch has none', () => {
    es().emit('snapshot', snapshot([], { rtOK: false, reason: 'signin_refused' }))
    expect(store.getLive().reason).toBe('signin_refused')
    es().emit('patch', patch(2, { rtOK: false, reason: 'signin_refused' }))
    expect(store.getLive().reason).toBe('signin_refused')
    es().emit('patch', patch(3, { rtOK: true }))
    expect(store.getLive().reason).toBeUndefined()
  })
})
