import { describe, expect, it } from 'vitest'
import { arrivingOrder, countToday, dialPoint, fullestDisk, greeting, landsAt, startOfDay, todayEntries, weekdayOf } from './home'
import type { ActivityRow, DiskView } from './types'
import { torrent } from '../test/fakes'

const at = (h: number, m = 0) => new Date(2026, 10, 25, h, m)

describe('greeting', () => {
  it.each([
    [0, 0, 'Good evening'],
    [4, 59, 'Good evening'],
    [5, 0, 'Good morning'],
    [11, 59, 'Good morning'],
    [12, 0, 'Good afternoon'],
    [17, 59, 'Good afternoon'],
    [18, 0, 'Good evening'],
    [23, 59, 'Good evening'],
  ])('%d:%d is %s', (h, m, want) => expect(greeting(at(h, m))).toBe(want))
})

describe('dialPoint', () => {
  const c = 115
  it('puts midnight at the top, 06:00 right, 12:00 bottom, 18:00 left', () => {
    const top = dialPoint(0, 50)
    const right = dialPoint(6 * 3600, 50)
    const bottom = dialPoint(12 * 3600, 50)
    const left = dialPoint(18 * 3600, 50)
    expect(top.x).toBeCloseTo(c)
    expect(top.y).toBeCloseTo(c - 50)
    expect(right.x).toBeCloseTo(c + 50)
    expect(right.y).toBeCloseTo(c)
    expect(bottom.x).toBeCloseTo(c)
    expect(bottom.y).toBeCloseTo(c + 50)
    expect(left.x).toBeCloseTo(c - 50)
    expect(left.y).toBeCloseTo(c)
  })
  it('runs clockwise: 03:00 is up and to the right', () => {
    const p = dialPoint(3 * 3600, 50)
    expect(p.x).toBeGreaterThan(c)
    expect(p.y).toBeLessThan(c)
  })
})

describe('today', () => {
  const row = (id: number, when: Date, kind: string): ActivityRow => ({ id, at: when.getTime() / 1000, kind, hash: 'h', name: 'n', detail: '' })
  it('keeps only today (local) and only the dial kinds, then counts', () => {
    const now = at(15)
    const rows = [
      row(5, at(14), 'finished'),
      row(4, at(9), 'added'),
      row(3, at(8), 'labelled'),
      row(2, at(1), 'move_failed'),
      row(1, new Date(startOfDay(now).getTime() - 1000), 'added'),
    ]
    const got = todayEntries(rows, now)
    expect(got.map((e) => e.id)).toEqual([5, 4, 2])
    expect(countToday(got)).toEqual({ added: 1, finished: 1 })
  })
})

describe('arriving', () => {
  it('orders by landing time and puts torrents with no rate last, never inventing a time', () => {
    const t = [
      torrent('a', { name: 'A', size: 1000, done: 0, downRate: 1 }),
      torrent('b', { name: 'B', size: 1000, done: 900, downRate: 10 }),
      torrent('c', { name: 'C', size: 1000, done: 10, downRate: 0 }),
      torrent('d', { name: 'D', status: 'seeding', complete: true }),
    ]
    const out = arrivingOrder(t, 1000)
    expect(out.map((x) => x.t.hash)).toEqual(['b', 'a', 'c'])
    expect(out[0].lands).toBe(1010)
    expect(out[2].lands).toBeNull()
  })
  it('landsAt is null without a rate or when nothing is left', () => {
    expect(landsAt({ size: 10, done: 5, downRate: 0, complete: false }, 0)).toBeNull()
    expect(landsAt({ size: 10, done: 10, downRate: 5, complete: false }, 0)).toBeNull()
  })
})

describe('fullestDisk and weekdayOf', () => {
  const d = (path: string, usedPercent: number, state: DiskView['state'] = 'ok'): DiskView => ({ path, total: 100, free: 100 - usedPercent, checkedAt: 1, usedPercent, state })
  it('takes the fullest measured disk', () => {
    expect(fullestDisk([d('/a', 40), d('/b', 90), d('/c', 99, 'unknown')])?.path).toBe('/b')
    expect(fullestDisk([d('/a', 99, 'unknown')])?.path).toBe('/a')
    expect(fullestDisk([])).toBeUndefined()
  })
  it('reads a day as a calendar day', () => {
    expect(weekdayOf('2026-11-25')).toBe('Wed')
  })
})
