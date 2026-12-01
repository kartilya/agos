/// <reference types="node" />
// Reads tokens.css, works out each colour the way a browser would (color-mix in
// oklab) and checks every text-on-surface pairing for WCAG AA (4.5:1).
import { readFileSync } from 'node:fs'
import { resolve as resolvePath } from 'node:path'
import { describe, expect, it } from 'vitest'
import { contrast, hex, mix, type RGB } from '../test/color'

const css = readFileSync(resolvePath(__dirname, 'tokens.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

function declarations(selector: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const block of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!block[1].split(',').some((sel) => sel.trim() === selector)) continue
    for (const d of block[2].matchAll(/(--[\w-]+)\s*:\s*([^;]+);/g)) out[d[1]] = d[2].trim()
  }
  return out
}

function split(args: string): string[] {
  const parts: string[] = []
  let depth = 0
  let cur = ''
  for (const ch of args) {
    if (ch === '(') depth++
    if (ch === ')') depth--
    if (ch === ',' && depth === 0) {
      parts.push(cur.trim())
      cur = ''
    } else cur += ch
  }
  parts.push(cur.trim())
  return parts
}

function resolve(value: string, vars: Record<string, string>): RGB {
  const v = value.trim()
  if (v.startsWith('#')) return hex(v.length === 4 ? '#' + [...v.slice(1)].map((c) => c + c).join('') : v)
  const ref = v.match(/^var\((--[\w-]+)\)$/)
  if (ref) return resolve(vars[ref[1]], vars)
  const m = v.match(/^color-mix\(in oklab,(.*)\)$/s)
  if (!m) throw new Error(`cannot resolve ${v}`)
  const [a, b] = split(m[1])
  const pa = a.match(/^(.*\S)\s+([\d.]+)%$/)
  const pb = b.match(/^(.*\S)\s+([\d.]+)%$/)
  const pct = pa ? Number(pa[2]) : pb ? 100 - Number(pb[2]) : 50
  return mix(resolve(pa ? pa[1] : a, vars), pct, resolve(pb ? pb[1] : b, vars))
}

const modes = {
  light: declarations(':root'),
  dark: { ...declarations(':root'), ...declarations("[data-mode='dark']") },
}
// Custom properties are resolved lazily, so the dark block's overrides also
// reach the derived tones defined once in :root.
const surfaces = ['--bg', '--card', '--sunk', '--tint', '--warn-wash', '--ok-wash']
const text = ['--ink', '--mut', '--faint', '--ac-ink', '--ok-ink', '--warn-ink', '--bad-ink']

describe.each(Object.keys(modes) as (keyof typeof modes)[])('%s mode', (mode) => {
  const vars = modes[mode]
  for (const t of text) {
    for (const s of surfaces) {
      it(`${t} on ${s} is at least 4.5:1`, () => {
        expect(contrast(resolve(`var(${t})`, vars), resolve(`var(${s})`, vars))).toBeGreaterThanOrEqual(4.5)
      })
    }
  }
  it('button text on the destructive fill is at least 4.5:1, at rest and on hover', () => {
    for (const fill of ['--danger', '--danger-hover']) {
      expect(contrast(resolve('var(--btnink)', vars), resolve(`var(${fill})`, vars))).toBeGreaterThanOrEqual(4.5)
    }
  })
  it('button text on the button fill is at least 4.5:1', () => {
    expect(contrast(resolve('var(--btnink)', vars), resolve('var(--btn)', vars))).toBeGreaterThanOrEqual(4.5)
  })
  // WCAG 1.4.11: a focus indicator is a non-text mark and needs 3:1 against what it sits on.
  for (const s of surfaces) {
    it(`the focus ring is at least 3:1 against ${s}`, () => {
      expect(contrast(resolve('var(--focus)', vars), resolve(`var(${s})`, vars))).toBeGreaterThanOrEqual(3)
    })
  }
  it('the focus ring is at least 3:1 against the sign-in inputs (--sunk on --card)', () => {
    const ring = resolve('var(--focus)', vars)
    expect(contrast(ring, resolve('var(--sunk)', vars))).toBeGreaterThanOrEqual(3)
    expect(contrast(ring, resolve('var(--card)', vars))).toBeGreaterThanOrEqual(3)
  })
})

it('accent as a fill carries white text', () => {
  expect(contrast(hex('#ffffff'), hex('#244cff'))).toBeGreaterThanOrEqual(4.5)
})
