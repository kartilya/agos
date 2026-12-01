import { describe, expect, it } from 'vitest'
import { cachedLabelTones, hexToRgb, hslToRgb, labelTones, TILE_CARBON, TILE_FALL, TILE_HIGHLIGHT, TILE_OTHER, TILE_PLAIN, TILE_TONES, tileGradient, whiteContrast } from './tile'

const all = [...TILE_TONES, TILE_OTHER, TILE_PLAIN]
const CARBON = hexToRgb(TILE_CARBON)
const PORCELAIN = hexToRgb('#e8ebed')

/** How far a colour is from the nearest point on the line between two others (0 = on it). */
function offLine(c: number[], a: number[], b: number[]): number {
  const ab = b.map((v, i) => v - a[i])
  const t = Math.max(0, Math.min(1, c.reduce((s, v, i) => s + (v - a[i]) * ab[i], 0) / ab.reduce((s, v) => s + v * v, 0)))
  return Math.hypot(...c.map((v, i) => v - (a[i] + ab[i] * t)))
}

/** Hue (degrees) and saturation (%) of an sRGB colour. */
function hsl([r, g, b]: number[]): [number, number] {
  const [R, G, B] = [r / 255, g / 255, b / 255]
  const max = Math.max(R, G, B)
  const min = Math.min(R, G, B)
  const d = max - min
  const l = (max + min) / 2
  const s = d === 0 ? 0 : d / (1 - Math.abs(2 * l - 1))
  let h = 0
  if (d) h = max === R ? ((G - B) / d) % 6 : max === G ? (B - R) / d + 2 : (R - G) / d + 4
  return [(h * 60 + 360) % 360, s * 100]
}

describe('torrent tile colours', () => {
  it('white text passes 4.5:1 on every tone at its lightest point, highlight included', () => {
    for (const tone of all) expect(whiteContrast(hexToRgb(tone), TILE_HIGHLIGHT), tone).toBeGreaterThanOrEqual(4.5)
  })

  it('the dark end has carbon mixed in, so the whole gradient passes', () => {
    for (const tone of all) {
      const far = hexToRgb(tone).map((v, i) => (v * (100 - TILE_FALL) + CARBON[i] * TILE_FALL) / 100) as [number, number, number]
      expect(whiteContrast(far)).toBeGreaterThan(whiteContrast(hexToRgb(tone), TILE_HIGHLIGHT))
    }
  })

  it('every label tone is a shade of an analogous hue, and none is the accent itself', () => {
    for (const t of TILE_TONES) expect(t).not.toBe('#244cff')
    // Each is darker than the accent, which the main buttons and the logo keep for themselves.
    for (const t of TILE_TONES) expect(whiteContrast(hexToRgb(t))).toBeGreaterThan(whiteContrast(hexToRgb('#244cff')))
    const [h0, s0] = hsl(hexToRgb('#244cff'))
    const hues = TILE_TONES.map((t) => hsl(hexToRgb(t)))
    for (const [h, sat] of hues) {
      expect(Math.abs(h - h0)).toBeLessThanOrEqual(31)
      expect(sat).toBeCloseTo(s0, -1)
    }
    expect(hues.map(([h]) => Math.round(h))).toEqual([259, 199, 214, 244])
    // The shared tone is the accent's hue with the colour taken out, the plain one carbon toward porcelain.
    expect(Math.round(hsl(hexToRgb(TILE_OTHER))[0])).toBe(229)
    expect(offLine(hexToRgb(TILE_PLAIN), CARBON, PORCELAIN)).toBeLessThan(2)
  })

  const torrents = (counts: Record<string, number>) => Object.entries(counts).flatMap(([label, n]) => Array.from({ length: n }, () => ({ label })))

  it('gives the most-used labels the tones in order, whatever their case', () => {
    const tone = labelTones(torrents({ TV: 50, Movies: 30, tv: 5, Books: 2 }))
    expect(tone('TV')).toBe(TILE_TONES[0])
    expect(tone(' tv ')).toBe(TILE_TONES[0])
    expect(tone('Movies')).toBe(TILE_TONES[1])
    expect(tone('Books')).toBe(TILE_TONES[2])
  })

  it('four labels each get their own tone', () => {
    const names = ['Movies', 'TV', 'Books', 'Music']
    const tone = labelTones(torrents(Object.fromEntries(names.map((n, i) => [n, 10 - i]))))
    expect(new Set(names.map(tone)).size).toBe(4)
  })

  it('with 8 or 30 labels the four biggest keep their own tone and the rest share one', () => {
    for (const count of [8, 30]) {
      const names = Array.from({ length: count }, (_, i) => `Label ${String(i).padStart(2, '0')}`)
      const tone = labelTones(torrents(Object.fromEntries(names.map((n, i) => [n, 100 - i]))))
      expect(names.slice(0, 4).map(tone)).toEqual([...TILE_TONES])
      for (const n of names.slice(4)) expect(tone(n)).toBe(TILE_OTHER)
    }
  })

  it('a new label never moves an existing label off its tone', () => {
    const before = labelTones(torrents({ TV: 40, Movies: 20 }))
    const after = labelTones(torrents({ TV: 40, Movies: 20, Anime: 1 }))
    expect(after('TV')).toBe(before('TV'))
    expect(after('Movies')).toBe(before('Movies'))
  })

  it('breaks a tie by name, so the order never depends on the list order', () => {
    const a = labelTones([{ label: 'B' }, { label: 'A' }])
    const b = labelTones([{ label: 'A' }, { label: 'B' }])
    expect(a('A')).toBe(TILE_TONES[0])
    expect(b('A')).toBe(TILE_TONES[0])
  })

  it('gives no label the grey', () => {
    const tone = labelTones(torrents({ TV: 3 }))
    expect(tone('')).toBe(TILE_PLAIN)
    expect(tone('  ')).toBe('#56585b')
  })

  it('keeps one lookup while the top labels stay put, so rows do not redraw', () => {
    const first = cachedLabelTones(torrents({ TV: 5, Movies: 3 }))
    expect(cachedLabelTones(torrents({ TV: 6, Movies: 3 }))).toBe(first)
    const list = torrents({ TV: 1, Movies: 9 })
    const swapped = cachedLabelTones(list)
    expect(swapped).not.toBe(first)
    expect(cachedLabelTones(list)).toBe(swapped)
  })

  it('every tile the screens draw is built from the same tone', () => {
    expect(tileGradient('#244cff')).toBe('linear-gradient(140deg, #244cff, color-mix(in oklab, #244cff 65%, #17191d))')
  })

  it('the check does catch a colour that fails (the old 38% lightness)', () => {
    expect(whiteContrast(hslToRgb(60, 50, 38))).toBeLessThan(4.5)
  })
})
