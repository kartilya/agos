import { afterEach, describe, expect, it, vi } from 'vitest'
import { aroundNav, chooseSeg, kindOf, move } from './transition'

type Doc = { startViewTransition?: (arg: unknown) => unknown }
const doc = document as unknown as Doc
afterEach(() => {
  delete doc.startViewTransition
  document.body.innerHTML = ''
})
/** A browser with view transitions: draws the new screen at once and is finished. */
const withTransitions = () => {
  const start = vi.fn((arg: unknown) => {
    void (typeof arg === 'function' ? arg : (arg as { update: () => void }).update)()
    return { finished: Promise.resolve() }
  })
  doc.startViewTransition = start
  return start
}

describe('kindOf', () => {
  it('follows the order of the rail between sections', () => {
    expect(kindOf('/', '/torrents')).toEqual(['tab-fwd'])
    expect(kindOf('/settings', '/following')).toEqual(['tab-back'])
    expect(kindOf('/torrents/ABC', '/')).toEqual(['tab-back'])
    expect(kindOf('/', '/torrents?added=today')).toEqual(['tab-fwd'])
  })
  it('goes deeper and back inside a section', () => {
    expect(kindOf('/following', '/following/3')).toEqual(['deeper'])
    expect(kindOf('/torrents/ABC', '/torrents')).toEqual(['shallower'])
    expect(kindOf('/following/new', '/following/3')).toEqual([])
  })
  it('is no move when only the query changes', () => {
    expect(kindOf('/activity', '/activity?show=grabs')).toBeNull()
    expect(kindOf('/torrents/', '/torrents')).toBeNull()
  })
})

describe('move', () => {
  it('makes the change at once where the browser has no view transitions', () => {
    const update = vi.fn()
    const after = vi.fn()
    move(update, ['tab-fwd'], after)
    expect(update).toHaveBeenCalledTimes(1)
    expect(after).toHaveBeenCalledTimes(1)
  })
  it('goes through the browser where it has them, and makes the change once', async () => {
    const start = withTransitions()
    const update = vi.fn()
    const after = vi.fn()
    move(update, ['tab-fwd'], after)
    expect(start).toHaveBeenCalledTimes(1)
    expect(update).toHaveBeenCalledTimes(1)
    await Promise.resolve()
    expect(after).toHaveBeenCalledTimes(1)
  })
  it('does not start a second one for a change made while drawing the first', () => {
    const start = withTransitions()
    const inner = vi.fn()
    move(() => move(inner))
    expect(start).toHaveBeenCalledTimes(1)
    expect(inner).toHaveBeenCalledTimes(1)
  })
  it('still makes the change if the browser refuses', () => {
    doc.startViewTransition = () => {
      throw new Error('no')
    }
    const update = vi.fn()
    move(update)
    expect(update).toHaveBeenCalledTimes(1)
  })
})

describe('aroundNav', () => {
  it('animates a move to another screen, and leaves a replace or a query change alone', () => {
    const start = withTransitions()
    const navigate = vi.fn()
    aroundNav(navigate, '/torrents')
    expect(start).toHaveBeenCalledTimes(1)
    expect(navigate).toHaveBeenLastCalledWith('/torrents', undefined)
    aroundNav(navigate, '/following', { replace: true })
    aroundNav(navigate, '/?x=1')
    expect(start).toHaveBeenCalledTimes(1)
    expect(navigate).toHaveBeenCalledTimes(3)
  })
})

describe('chooseSeg', () => {
  it('names the pressed segment only while the move runs', async () => {
    withTransitions()
    document.body.innerHTML = '<div class="seg"><button id="a" aria-pressed="true"></button><button id="b" aria-pressed="false"></button></div>'
    const a = document.getElementById('a')!
    const b = document.getElementById('b')!
    chooseSeg(b, () => {
      expect(a.style.viewTransitionName).toBe('seg-on')
      a.setAttribute('aria-pressed', 'false')
      b.setAttribute('aria-pressed', 'true')
    })
    await new Promise((r) => setTimeout(r, 0))
    expect(a.style.viewTransitionName).toBe('')
    expect(b.style.viewTransitionName).toBe('')
  })
})
