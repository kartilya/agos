import { afterEach, describe, expect, it, vi } from 'vitest'
import { canHandleMagnets, handleMagnets, keepAddLink, magnetFrom, takeAddLink } from './install'

afterEach(() => {
  vi.unstubAllGlobals()
  sessionStorage.clear()
})

describe('magnetFrom', () => {
  it('takes one magnet link from the query', () => {
    const m = 'magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567&dn=A+name'
    expect(magnetFrom(`?magnet=${encodeURIComponent(m)}`)).toBe(m)
  })
  it('takes nothing else', () => {
    expect(magnetFrom('')).toBeNull()
    expect(magnetFrom('?magnet=https%3A%2F%2Fexample.org%2Fa.torrent')).toBeNull()
    expect(magnetFrom('?magnet=javascript%3Aalert(1)')).toBeNull()
    expect(magnetFrom(`?magnet=${encodeURIComponent('magnet:?xt=a magnet:?xt=b')}`)).toBeNull()
  })
})

describe('a magnet that arrives signed out', () => {
  it('is kept for after sign-in, once', () => {
    keepAddLink('/add', 'magnet=magnet%3A%3Fxt%3Da')
    expect(takeAddLink()).toBe('/add?magnet=magnet%3A%3Fxt%3Da')
    expect(takeAddLink()).toBeNull()
  })
  it('keeps nothing for any other page', () => {
    keepAddLink('/settings', 'x=1')
    expect(takeAddLink()).toBeNull()
  })
})

describe('opening magnet links', () => {
  it('asks the browser with an address under the base', () => {
    const register = vi.fn()
    vi.stubGlobal('navigator', { registerProtocolHandler: register })
    expect(canHandleMagnets()).toBe(true)
    expect(handleMagnets()).toBe(true)
    expect(register).toHaveBeenCalledWith('magnet', `${location.origin}/add?magnet=%s`)
  })
  it('says so when the browser refuses or cannot', () => {
    vi.stubGlobal('navigator', { registerProtocolHandler: () => { throw new Error('no') } })
    expect(handleMagnets()).toBe(false)
    vi.stubGlobal('navigator', {})
    expect(canHandleMagnets()).toBe(false)
  })
})
