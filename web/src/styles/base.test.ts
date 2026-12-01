/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { expect, it } from 'vitest'

const css = readFileSync(resolve(__dirname, 'base.css'), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

/** The text between the braces of the first @media (max-width: …) block. */
function phoneBlock(): string {
  const start = css.search(/@media \(max-width:\s*\d+px\)\s*\{/)
  let depth = 0
  for (let i = css.indexOf('{', start); i < css.length; i++) {
    if (css[i] === '{') depth++
    if (css[i] === '}' && --depth === 0) return css.slice(css.indexOf('{', start) + 1, i)
  }
  throw new Error('no phone media block')
}

it('the phone layout collapses only the header button, never every .btn (sign-in keeps its text)', () => {
  const selectors = [...phoneBlock().matchAll(/([^{}]+)\{/g)].flatMap((m) => m[1].split(',').map((s) => s.trim()))
  const btn = selectors.filter((s) => /\.btn\b/.test(s))
  expect(btn.length).toBeGreaterThan(0)
  for (const s of btn) expect(s, 'a .btn rule in the phone block must be scoped to .top').toMatch(/^\.top\s/)
})

it('Mona Sans is bundled and loaded from the same origin with a swap fallback', () => {
  for (const file of ['MonaSans-latin', 'MonaSans-latin-ext']) {
    expect(css).toMatch(new RegExp(`@font-face\\s*\\{[^}]*url\\('/fonts/${file}\\.woff2'\\)[^}]*font-display:\\s*swap`))
  }
  expect(css).not.toMatch(/https?:\/\//)
})

it('on touch screens every text field is 16px, so iOS Safari never zooms the page on focus', () => {
  const m = css.match(/@media \(pointer: coarse\)\s*\{([^{}]*)\{([^{}]*)\}/)
  expect(m, 'a (pointer: coarse) block').not.toBeNull()
  for (const tag of ['input', 'select', 'textarea']) expect(m![1]).toContain(tag)
  expect(m![2]).toMatch(/font-size:\s*16px\s*!important/)
})
