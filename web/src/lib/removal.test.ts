import { describe, expect, it } from 'vitest'
import { countRemoval, UNSEEN_GRACE_MS } from './removal'

const r = { ids: ['a', 'b', 'c', 'd'], at: 1000 }
const settled = (o: Record<string, 'done' | 'failed'>) => new Map(Object.entries(o))

describe('countRemoval', () => {
  it('counts what has settled, and tells failed from done', () => {
    expect(countRemoval(r, [{ id: 'c' }, { id: 'd' }], settled({ a: 'done', b: 'failed' }), 2000)).toEqual({ total: 4, finished: 2, failed: 1 })
  })
  it('counts an id that is still queued as waiting, however long it takes', () => {
    expect(countRemoval(r, r.ids.map((id) => ({ id })), settled({}), 1000 + UNSEEN_GRACE_MS * 10)).toEqual({ total: 4, finished: 0, failed: 0 })
  })
  it('keeps an id the stream has not mentioned waiting at first, then counts it as done', () => {
    expect(countRemoval(r, [], settled({}), 1000 + UNSEEN_GRACE_MS - 1).finished).toBe(0)
    expect(countRemoval(r, [], settled({}), 1000 + UNSEEN_GRACE_MS)).toEqual({ total: 4, finished: 4, failed: 0 })
  })
})
