// The half hour of total speeds behind the header's speed button, and the
// shapes its graph draws from them.

/** internal/api/rates.go: one sample. Unix seconds, then bytes a second down and up. */
export type Sample = [at: number, down: number, up: number]

/** internal/state/store.go: rateKeep, in seconds. */
export const WINDOW = 30 * 60
/** The least the graph covers, so the first minute after a start is not one stretched line. */
const WINDOW_MIN = 2 * 60

/** How many seconds the graph covers: from the oldest sample to now, between two minutes and the whole window. */
export function span(samples: Sample[], now: number): number {
  return samples.length ? Math.min(WINDOW, Math.max(WINDOW_MIN, now - samples[0][0])) : WINDOW
}

/** Samples further apart than this had a silence between them: the line breaks there. */
const GAP = 30
const STEPS = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1024]

/** The highest speed either line reaches. */
export function peak(samples: Sample[], which: 1 | 2): number {
  return samples.reduce((m, s) => Math.max(m, s[which]), 0)
}

/** A round number at or above n for the top of the graph: 1, 2, 5, 10… of n's own unit. Never under 1 KB. */
export function ceiling(n: number): number {
  let unit = 1024
  while (n / unit >= 1024) unit *= 1024
  const v = Math.max(1, n / unit)
  return (STEPS.find((s) => s >= v) ?? 1024) * unit
}

export interface Shape {
  /** The line itself. */
  line: string
  /** The same line closed down to the baseline, for a fill. */
  area: string
}

const r = (n: number) => Math.round(n * 10) / 10

/**
 * One speed as SVG paths in a w by h box whose right edge is `now`, whose
 * width is `secs` seconds and whose top is `top` bytes a second.
 */
export function shape(samples: Sample[], which: 1 | 2, now: number, secs: number, top: number, w: number, h: number): Shape {
  const start = now - secs
  const runs: [number, number][][] = []
  let last = -Infinity
  for (const s of samples) {
    if (s[0] < start) continue
    if (s[0] - last > GAP) runs.push([])
    last = s[0]
    runs[runs.length - 1].push([r(((s[0] - start) / secs) * w), r(h - (Math.min(s[which], top) / top) * h)])
  }
  const path = (pts: [number, number][]) => pts.map(([x, y], i) => `${i ? 'L' : 'M'}${x} ${y}`).join('')
  return {
    line: runs.map(path).join(''),
    area: runs.map((pts) => `${path(pts)}L${pts[pts.length - 1][0]} ${h}L${pts[0][0]} ${h}Z`).join(''),
  }
}
