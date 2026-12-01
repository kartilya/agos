import { describe, expect, it } from 'vitest'
import { defaultFolder, passwordProblem, percentProblem, span, willMove } from './settings'

describe('settings checks', () => {
  it('states the count and size the way the dialog says it', () => {
    expect(willMove(3, 4.5 * 1024 ** 3)).toBe('3 finished torrents (4.5 GB) will move now')
    expect(willMove(1, 1024)).toBe('1 finished torrent (1.0 KB) will move now')
  })
  it('names the default folder of a label', () => {
    expect(defaultFolder('/media/', 'Movies')).toBe('/media/Movies')
  })
  it('refuses a short or over-long password in words', () => {
    expect(passwordProblem('short')).toMatch(/at least 10/)
    expect(passwordProblem('a'.repeat(10))).toBeNull()
    expect(passwordProblem('é'.repeat(40))).toMatch(/at most 72 bytes/)
  })
  it('wants a percentage from 0 to 50', () => {
    for (const bad of ['', 'x', '-1', '51']) expect(percentProblem(bad), bad).not.toBeNull()
    for (const ok of ['0', '7.5', '50']) expect(percentProblem(ok), ok).toBeNull()
  })
  it('counts how long ago to the second', () => {
    expect([span(3), span(125), span(120), span(3700)]).toEqual(['3 s', '2 min 05 s', '2 min', '1 h 1 min'])
  })
})
