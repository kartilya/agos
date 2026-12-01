import { describe, expect, it } from 'vitest'
import { torrent } from '../test/fakes'
import { cleanPath, dataPath } from './dataPath'

// The same cases as internal/rt/torrent_test.go: TestDataPathIgnoresAStaleBasePath.
describe('dataPath', () => {
  const t = (o: Parameters<typeof torrent>[1]) => torrent('h', { dir: '', basePath: '', name: '', active: false, multi: false, ...o })
  it.each([
    ['never opened', t({ dir: '/d', name: 'a' }), '/d/a'],
    ['active', t({ dir: '/d', name: 'a', basePath: '/d/a', active: true }), '/d/a'],
    ['active, renamed on disk', t({ dir: '/d', name: 'a', basePath: '/d/b', active: true }), '/d/b'],
    ['closed, directory moved', t({ dir: '/e', name: 'a', basePath: '/d/a' }), '/e/a'],
    ['closed, multi, directory moved', t({ dir: '/e/m', name: 'm', multi: true, basePath: '/d/m' }), '/e/m'],
    ['closed, unchanged', t({ dir: '/d', name: 'a', basePath: '/d/a' }), '/d/a'],
    ['closed, no directory', t({ basePath: '/d/a' }), '/d/a'],
    ['a folder with a trailing slash', t({ dir: '/d/S/', name: 'S', multi: true }), '/d/S'],
    ['unknown', t({ name: 'a' }), ''],
  ])('%s', (_, x, want) => expect(dataPath(x)).toBe(want))
})

describe('cleanPath, as Go path.Clean', () => {
  it.each([
    ['/d/S/', '/d/S'],
    ['/d//S', '/d/S'],
    ['/d/./S', '/d/S'],
    ['/d/x/../S', '/d/S'],
    ['/..', '/'],
    ['/', '/'],
    ['d/../..', '..'],
    ['', '.'],
  ])('%s', (p, want) => expect(cleanPath(p)).toBe(want))
})
