import { describe, expect, it } from 'vitest'
import { torrent } from '../test/fakes'
import { subline, swarm } from './status'

describe('swarm', () => {
  it('splits the connected peers into seeds and leechers', () => {
    expect(swarm({ peers: 5, seeds: 3 })).toBe('3 seeds, 2 leechers')
    expect(swarm({ peers: 2, seeds: 1 })).toBe('1 seed, 1 leecher')
    expect(swarm({ peers: 0, seeds: 0 })).toBe('0 seeds, 0 leechers')
  })
  it('never shows more seeds than peers, or a negative number', () => {
    expect(swarm({ peers: 2, seeds: 9 })).toBe('2 seeds, 0 leechers')
  })
})

describe('subline', () => {
  it('an arriving torrent says who it is connected to, moving or not', () => {
    expect(subline(torrent('a', { status: 'downloading', downRate: 0, peers: 4, seeds: 0 }))).toBe('Waiting for peers · 0 seeds, 4 leechers')
    expect(subline(torrent('a', { status: 'downloading', downRate: 1 << 20, size: 100, done: 100, peers: 3, seeds: 2 }))).toMatch(/· 2 seeds, 1 leecher$/)
  })
  it('a seeding torrent does not', () => {
    expect(subline(torrent('a', { status: 'seeding', complete: true, upRate: 0 }))).toBe('')
  })
})
