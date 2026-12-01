import { describe, expect, it } from 'vitest'
import { torrent } from '../test/fakes'
import { DEFAULT_SORT, filterAndSort, matchesSearch, searchWords, trackerTotals, type Filter, type Sort } from './filter'

const set = (...h: string[]) => new Set(h)
const names = (l: { name: string }[]) => l.map((t) => t.name)

const list = [
  torrent('a', { name: 'Slow Horses S05E02', label: 'TV', status: 'seeding', added: 30, size: 300, done: 300, ratio: 1.5, complete: true }),
  torrent('b', { name: 'Severance S03E04', label: 'TV', status: 'downloading', added: 40, size: 1000, done: 250 }),
  torrent('c', { name: 'the.matrix.1999', label: 'Movies', status: 'stopped', added: 10, size: 5000, done: 5000, ratio: 0.2, complete: true }),
  torrent('d', { name: 'Fallout S02E01', label: '', status: 'checking', added: 20, size: 800, done: 800 }),
  torrent('e', { name: 'Broken Thing', label: 'Movies', status: 'error', added: 50, size: 100, done: 0 }),
]
const run = (filter: Filter, query = '', sort: Sort = DEFAULT_SORT, needs = set()) =>
  names(filterAndSort(list, { filter, query, needs, sort }))

describe('filters', () => {
  it.each([
    ['all', ['Broken Thing', 'Severance S03E04', 'Slow Horses S05E02', 'Fallout S02E01', 'the.matrix.1999']],
    ['arriving', ['Severance S03E04', 'Fallout S02E01']],
    ['seeding', ['Slow Horses S05E02']],
    ['stopped', ['the.matrix.1999']],
  ] as const)('%s', (f, want) => expect(run(f)).toEqual(want))

  it('needs you takes the hashes the server lists', () => {
    expect(run('needs', '', DEFAULT_SORT, set('c', 'e'))).toEqual(['Broken Thing', 'the.matrix.1999'])
    expect(run('needs')).toEqual([])
  })
  it('a hash that is not in the list is ignored', () => {
    expect(run('needs', '', DEFAULT_SORT, set('zzz'))).toEqual([])
  })
})

describe('search', () => {
  it('matches the name, ignoring case', () => expect(run('all', 'SEVERANCE')).toEqual(['Severance S03E04']))
  it('matches the label', () => expect(run('all', 'movies')).toEqual(['Broken Thing', 'the.matrix.1999']))
  it('needs every word, in any order and in name or label', () => {
    expect(run('all', 'tv s05e02')).toEqual(['Slow Horses S05E02'])
    expect(run('all', 's05e02 tv')).toEqual(['Slow Horses S05E02'])
    expect(run('all', 'tv matrix')).toEqual([])
  })
  it('ignores extra spaces and an empty query', () => {
    expect(run('all', '  slow   horses ')).toEqual(['Slow Horses S05E02'])
    expect(run('all', '   ')).toHaveLength(5)
  })
  it('combines with a filter', () => expect(run('arriving', 'tv')).toEqual(['Severance S03E04']))
})

describe('sort', () => {
  it('defaults to newest added', () => expect(DEFAULT_SORT).toEqual({ key: 'added', dir: 'desc' }))
  it.each([
    [{ key: 'added', dir: 'asc' }, ['the.matrix.1999', 'Fallout S02E01', 'Slow Horses S05E02', 'Severance S03E04', 'Broken Thing']],
    [{ key: 'name', dir: 'asc' }, ['Broken Thing', 'Fallout S02E01', 'Severance S03E04', 'Slow Horses S05E02', 'the.matrix.1999']],
    [{ key: 'name', dir: 'desc' }, ['the.matrix.1999', 'Slow Horses S05E02', 'Severance S03E04', 'Fallout S02E01', 'Broken Thing']],
    [{ key: 'size', dir: 'desc' }, ['the.matrix.1999', 'Severance S03E04', 'Fallout S02E01', 'Slow Horses S05E02', 'Broken Thing']],
    [{ key: 'progress', dir: 'asc' }, ['Broken Thing', 'Severance S03E04', 'Slow Horses S05E02', 'Fallout S02E01', 'the.matrix.1999']],
    [{ key: 'ratio', dir: 'desc' }, ['Slow Horses S05E02', 'the.matrix.1999', 'Broken Thing', 'Severance S03E04', 'Fallout S02E01']],
    [{ key: 'label', dir: 'asc' }, ['Fallout S02E01', 'Broken Thing', 'the.matrix.1999', 'Severance S03E04', 'Slow Horses S05E02']],
    [{ key: 'status', dir: 'asc' }, ['Broken Thing', 'Severance S03E04', 'Fallout S02E01', 'Slow Horses S05E02', 'the.matrix.1999']],
  ] as [Sort, string[]][])('by %j', (sort, want) => expect(run('all', '', sort)).toEqual(want))

  it('sorts names with numbers the way a person would', () => {
    const l = [torrent('x', { name: 'Show S10' }), torrent('y', { name: 'Show S2' })]
    const got = filterAndSort(l, { filter: 'all', query: '', needs: set(), sort: { key: 'name', dir: 'asc' } })
    expect(names(got)).toEqual(['Show S2', 'Show S10'])
  })
  it('breaks ties the same way every time', () => {
    const l = ['q', 'p', 'r'].map((h) => torrent(h, { added: 5 }))
    const a = filterAndSort(l, { filter: 'all', query: '', needs: set(), sort: DEFAULT_SORT })
    const b = filterAndSort([...l].reverse(), { filter: 'all', query: '', needs: set(), sort: DEFAULT_SORT })
    expect(a.map((t) => t.hash)).toEqual(b.map((t) => t.hash))
  })
  it('does not change the list it was given', () => {
    const before = names(list)
    run('all', '', { key: 'name', dir: 'asc' })
    expect(names(list)).toEqual(before)
  })
})

describe('speed', () => {
  const big = Array.from({ length: 6000 }, (_, i) =>
    torrent(`h${i}`, { name: `Show ${i % 97} S0${i % 9}E${i % 40} 1080p`, label: i % 3 ? 'TV' : 'Movies', added: (i * 7919) % 100000, size: i * 1000, done: i * 400, status: i % 50 ? 'seeding' : 'downloading' }),
  )
  const time = (sort: Sort, query: string, filter: Filter = 'all') => {
    filterAndSort(big, { filter, query, needs: set(), sort }) // warm up
    const t0 = performance.now()
    filterAndSort(big, { filter, query, needs: set(), sort })
    return performance.now() - t0
  }
  it.each([
    [{ key: 'added', dir: 'desc' }, ''],
    [{ key: 'name', dir: 'asc' }, ''],
    [{ key: 'progress', dir: 'desc' }, 'show 1'],
    [{ key: 'size', dir: 'asc' }, 'tv 1080p'],
  ] as [Sort, string][])('filter+sort of 6,000 under 16 ms: %j %j', (sort, q) => {
    const ms = time(sort, q, 'seeding')
    expect(ms).toBeLessThan(16)
  })
})

describe('a saved filter', () => {
  it('keeps only the torrents its sentence matches', () => {
    const now = 1_800_000_000
    const l = [
      torrent('old', { label: 'TV', complete: true, status: 'seeding', finished: now - 30 * 86400 }),
      torrent('new', { label: 'TV', complete: true, status: 'seeding', finished: now - 86400 }),
      torrent('movie', { label: 'Movies', complete: true, status: 'seeding', finished: now - 30 * 86400 }),
    ]
    const sentence = { label: 'TV', state: 'finished', age: { clock: 'finished', op: 'more', n: 3, unit: 'weeks' }, ratio: null, name: '' } as const
    const got = filterAndSort(l, { filter: 'all', query: '', needs: set(), sort: DEFAULT_SORT, sentence, now })
    expect(got.map((t) => t.hash)).toEqual(['old'])
  })
})

describe('trackers', () => {
  const t = (hash: string, tracker: string, size: number) => ({ ...list[0], hash, tracker, size })
  const some = [t('1', 'b.example', 10), t('2', 'a.example', 5), t('3', '', 1), t('4', 'a.example', 7), t('5', 'c.example', 2)]
  it('totals each tracker, most used first, with no tracker last', () => {
    expect(trackerTotals(some)).toEqual([
      { tracker: 'a.example', count: 2, size: 12 },
      { tracker: 'b.example', count: 1, size: 10 },
      { tracker: 'c.example', count: 1, size: 2 },
      { tracker: '', count: 1, size: 1 },
    ])
  })
  it('keeps only the chosen tracker; the empty name means none', () => {
    const view = { filter: 'all' as const, query: '', needs: new Set<string>(), sort: DEFAULT_SORT }
    expect(filterAndSort(some, { ...view, tracker: 'a.example' }).map((x) => x.hash).sort()).toEqual(['2', '4'])
    expect(filterAndSort(some, { ...view, tracker: '' }).map((x) => x.hash)).toEqual(['3'])
    expect(filterAndSort(some, { ...view, tracker: null })).toHaveLength(5)
  })

describe('search by info hash', () => {
  const a = torrent('ABCDEF0123456789ABCDEF0123456789ABCDEF01', { name: 'Show.S01', label: 'TV' })
  it('finds a torrent by the start of its hash, eight characters or more, in either case', () => {
    expect(matchesSearch(a, searchWords('abcdef01'))).toBe(true)
    expect(matchesSearch(a, searchWords('ABCDEF0123456789ABCDEF0123456789ABCDEF01'))).toBe(true)
    expect(matchesSearch(a, searchWords('show abcdef0123'))).toBe(true)
  })
  it('does not match a short run of hex, the middle of a hash, or another hash', () => {
    expect(matchesSearch(a, searchWords('abcdef0'))).toBe(false)
    expect(matchesSearch(a, searchWords('0123456789'))).toBe(false)
    expect(matchesSearch(a, searchWords('abcdef02'))).toBe(false)
  })
})
})
