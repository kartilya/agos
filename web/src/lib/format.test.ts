import { beforeAll, describe, expect, it, vi } from 'vitest'
import { ago, bytes, clock, eta, rate, ratio } from './format'
import type { Torrent } from './types'

beforeAll(() => {
  vi.stubEnv('TZ', 'UTC')
})

const GiB = 1024 ** 3

describe('bytes', () => {
  it.each([
    [0, '0 B'],
    [1023, '1023 B'],
    [1024, '1.0 KB'],
    [1536, '1.5 KB'],
    [1024 * 1024 - 1, '1.0 MB'],
    [61.4 * GiB, '61.4 GB'],
    [2 * 1024 * GiB, '2.0 TB'],
    [-1, '—'],
    [Number.NaN, '—'],
  ])('%d is %s', (n, want) => expect(bytes(n)).toBe(want))
})

describe('rate', () => {
  it.each([
    [0, '0 B/s'],
    [1536, '1.5 KB/s'],
    [12 * 1024 * 1024, '12.0 MB/s'],
  ])('%d is %s', (n, want) => expect(rate(n)).toBe(want))
})

describe('ratio', () => {
  it('is a dash for an unfinished torrent', () => expect(ratio(0.4, false)).toBe('—'))
  it('has two decimals for a finished one', () => {
    expect(ratio(3.1, true)).toBe('3.10')
    expect(ratio(0, true)).toBe('0.00')
  })
})

describe('ago', () => {
  const now = 1_764_000_000 // 2025-11-24 16:00:00 UTC
  it.each([
    [now - 5, 'just now'],
    [now - 8 * 60, '8 min ago'],
    [now - 58 * 60, '58 min ago'],
    [now - 3600, '1 h ago'],
    [now - 5 * 3600, '5 h ago'],
    [now - 2 * 86400, '2 d ago'],
    [now - 30 * 86400, 'Oct 25'],
    [0, '—'],
  ])('%d is %s', (t, want) => expect(ago(t, now)).toBe(want))
})

describe('clock', () => {
  it('is a 12-hour time', () => {
    expect(clock(1_764_000_000)).toBe('4:00 PM')
    expect(clock(1_764_000_000 + 9 * 3600 + 120)).toBe('1:02 AM')
  })
})

describe('eta', () => {
  const now = 1_764_000_000
  const t = (o: Partial<Torrent>) => ({ size: 10 * GiB, done: 5 * GiB, downRate: GiB / 100, complete: false, ...o }) as Torrent
  it('is the time the download will finish', () => {
    // 5 GiB left at GiB/100 per second is 500 s
    expect(eta(t({}), now)).toBe(clock(now + 500))
  })
  it('is a dash when nothing is arriving or it is finished', () => {
    expect(eta(t({ downRate: 0 }), now)).toBe('—')
    expect(eta(t({ complete: true }), now)).toBe('—')
  })
  it('counts days when it is more than a day away', () => {
    expect(eta(t({ downRate: 1000 }), now)).toMatch(/^in \d+ d$/)
  })
})
