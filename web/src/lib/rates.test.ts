import { describe, expect, it } from 'vitest'
import { ceiling, peak, shape, span, WINDOW, type Sample } from './rates'

describe('ceiling', () => {
  it('rounds up to 1, 2, 5, 10… of the number’s own unit', () => {
    expect(ceiling(0)).toBe(1024)
    expect(ceiling(700)).toBe(1024)
    expect(ceiling(3 * 1024)).toBe(5 * 1024)
    expect(ceiling(12.3 * 1024 * 1024)).toBe(20 * 1024 * 1024)
    expect(ceiling(600 * 1024)).toBe(1024 * 1024)
    expect(ceiling(5 * 1024 * 1024)).toBe(5 * 1024 * 1024)
  })
})

describe('peak', () => {
  it('is the highest value of one speed', () => {
    const s: Sample[] = [[1, 5, 90], [2, 70, 3]]
    expect(peak(s, 1)).toBe(70)
    expect(peak(s, 2)).toBe(90)
    expect(peak([], 1)).toBe(0)
  })
})

describe('span', () => {
  it('runs from the oldest sample to now, between two minutes and half an hour', () => {
    expect(span([], 5000)).toBe(WINDOW)
    expect(span([[4990, 0, 0]], 5000)).toBe(120)
    expect(span([[4400, 0, 0]], 5000)).toBe(600)
    expect(span([[1, 0, 0]], 5000)).toBe(WINDOW)
  })
})

describe('shape', () => {
  const now = 10_000
  it('puts now at the right edge and the top speed at the top', () => {
    const s: Sample[] = [[now - WINDOW, 0, 0], [now - WINDOW / 2, 50, 0], [now - WINDOW / 2 + 5, 100, 0]]
    // the first two are over the gap apart, so the line starts again
    expect(shape(s, 1, now, WINDOW, 100, 300, 80).line).toBe('M0 80M150 40L150.8 0')
  })
  it('leaves out what is older than the window and never draws above the top', () => {
    const s: Sample[] = [[now - WINDOW - 1, 9, 9], [now - 5, 400, 0], [now, 100, 0]]
    expect(shape(s, 1, now, WINDOW, 200, 300, 80).line).toBe('M299.2 0L300 40')
  })
  it('closes each run down to the baseline for the fill', () => {
    const s: Sample[] = [[now - 10, 50, 0], [now, 100, 0]]
    expect(shape(s, 1, now, WINDOW, 100, 300, 80).area).toBe('M298.3 40L300 0L300 80L298.3 80Z')
  })
  it('is empty with no samples', () => {
    expect(shape([], 2, now, WINDOW, 100, 300, 80)).toEqual({ line: '', area: '' })
  })
})
