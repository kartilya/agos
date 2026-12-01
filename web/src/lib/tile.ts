// The coloured tile behind a torrent's name (list cards, list rows, detail hero).
// Its colour says which label the torrent has.
//
// The tones are shades of the analogous harmony of the accent (ultramarine
// #244cff, hue 229): hue +30, -30, -15 and +15.
// The accent itself is kept for the main buttons and the logo, so no label gets
// it: every tone is a shade (lightness 26-45%, saturation unchanged) that sits
// clearly darker than the accent and keeps white text above 4.5:1.
//
// A 60 degree band holds about four tones the eye can tell apart, so the tones go
// to the most-used labels, most used first: with 30 labels, the four biggest keep
// their own colour and every other label shares one quiet slate. The label's name
// on the row is what tells those apart. A new label starts small, so adding one
// never moves an existing label's colour.
//
// No label, or a torrent that is gone, gets carbon lifted toward porcelain.
// lib/tile.test.ts checks every tone's contrast.

/** The label tones, given out in this order to the most-used labels. */
export const TILE_TONES: readonly string[] = [
  '#4900e6', // hue 259 (+30), lightness 45
  '#005b85', // hue 199 (-30), lightness 26
  '#0054c2', // hue 214 (-15), lightness 38
  '#0d00c2', // hue 244 (+15), lightness 38
]
/** Every label past the first four: the accent's hue at saturation 25%, lightness 42%. */
export const TILE_OTHER = '#505a86'
/** No label: carbon 70%, porcelain 30%. */
export const TILE_PLAIN = '#56585b'
/** The far end of the gradient: the tone with this much carbon mixed in. */
export const TILE_FALL = 35
export const TILE_CARBON = '#17191d'
/** The white the hero's highlight (styles/detail.css, .tile::after) adds; the page passes it as --tile-highlight. */
export const TILE_HIGHLIGHT = 0.12

/** Maps a label to its tone. Case and outer spaces are ignored, so "TV" and "tv" match. */
export type LabelTone = (label: string) => string

const keyOf = (label: string) => label.trim().toLowerCase()

/** The tones for the labels on these torrents: the most-used label first, ties by name. */
export function labelTones(torrents: readonly { label: string }[]): LabelTone {
  const n = new Map<string, number>()
  for (const t of torrents) {
    const k = keyOf(t.label)
    if (k) n.set(k, (n.get(k) ?? 0) + 1)
  }
  const ranked = [...n].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
  const tone = new Map(ranked.slice(0, TILE_TONES.length).map(([k], i) => [k, TILE_TONES[i]]))
  return (label) => {
    const k = keyOf(label)
    return k ? (tone.get(k) ?? TILE_OTHER) : TILE_PLAIN
  }
}

// One lookup per list the server sends, and the same function while the top
// labels stay the same, so memoised rows don't redraw on every poll.
const byList = new WeakMap<readonly { label: string }[], LabelTone>()
let last: { key: string; tone: LabelTone } | null = null

/** labelTones, cached for the live store's snapshot (lib/live.ts: useLabelTone). */
export function cachedLabelTones(torrents: readonly { label: string }[]): LabelTone {
  const hit = byList.get(torrents)
  if (hit) return hit
  const fresh = labelTones(torrents)
  const seen = new Set<string>()
  const top: string[] = []
  for (const t of torrents) {
    const k = keyOf(t.label)
    if (k && !seen.has(k)) {
      seen.add(k)
      if (fresh(k) !== TILE_OTHER) top.push(`${k}=${fresh(k)}`)
    }
  }
  const key = top.sort().join('|')
  if (!last || last.key !== key) last = { key, tone: fresh }
  byList.set(torrents, last.tone)
  return last.tone
}

export const tileGradient = (tone: string): string =>
  `linear-gradient(140deg, ${tone}, color-mix(in oklab, ${tone} ${100 - TILE_FALL}%, ${TILE_CARBON}))`

/** sRGB (0-255) of a #rrggbb colour. */
export function hexToRgb(hex: string): [number, number, number] {
  return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as [number, number, number]
}

/** sRGB (0-255) of an HSL colour. */
export function hslToRgb(h: number, s: number, l: number): [number, number, number] {
  const sat = s / 100
  const lig = l / 100
  const a = sat * Math.min(lig, 1 - lig)
  const f = (n: number) => {
    const k = (n + h / 30) % 12
    return (lig - a * Math.max(-1, Math.min(k - 3, 9 - k, 1))) * 255
  }
  return [f(0), f(8), f(4)]
}

const channel = (c: number) => {
  const v = c / 255
  return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4
}
const luminance = ([r, g, b]: [number, number, number]) => 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)

/** WCAG contrast of white text on a colour, optionally with `white` (0-1) mixed in on top of it. */
export function whiteContrast(rgb: [number, number, number], white = 0): number {
  const mixed = rgb.map((c) => c * (1 - white) + 255 * white) as [number, number, number]
  return 1.05 / (luminance(mixed) + 0.05)
}
