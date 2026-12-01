import { afterEach, describe, expect, it } from 'vitest'
import { base, fromBase, resetBase, withBase } from './base'

function setMeta(v: string | null) {
  document.head.querySelector('meta[name="agos-base"]')?.remove()
  if (v !== null) {
    const m = document.createElement('meta')
    m.name = 'agos-base'
    m.content = v
    document.head.append(m)
  }
  resetBase()
}
afterEach(() => setMeta(null))

describe('base', () => {
  it('is empty at the root', () => {
    setMeta(null)
    expect(base()).toBe('')
    expect(withBase('/api/me')).toBe('/api/me')
    expect(fromBase('/torrents/x')).toBe('/torrents/x')
  })
  it('is what the page says', () => {
    setMeta('/agos')
    expect(withBase('/api/me')).toBe('/agos/api/me')
    setMeta('/apps/agos')
    expect(withBase('/api/events')).toBe('/apps/agos/api/events')
  })
  it('ignores a value that is not a plain path', () => {
    for (const v of ['agos', '//evil.example', '/a/../b', 'http://x', '/a b', '/']) {
      setMeta(v)
      expect(base()).toBe('')
    }
  })
  it('maps a link address back to an app path', () => {
    setMeta('/agos')
    expect(fromBase('/agos/torrents/abc')).toBe('/torrents/abc')
    expect(fromBase('/agos')).toBe('/')
    expect(fromBase('/agos/')).toBe('/')
    expect(fromBase('/agosx/y')).toBeNull()
    expect(fromBase('/other/app')).toBeNull()
    expect(fromBase('//evil/agos/x')).toBeNull()
    expect(fromBase('#main')).toBeNull()
  })
})
