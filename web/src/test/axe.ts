import { configureAxe } from 'vitest-axe'

// jsdom has no layout or canvas, so axe's color-contrast rule cannot run
// (it would only print "Not implemented"). Contrast is checked where it can be
// worked out exactly: src/styles/tokens.test.ts.
const axe = configureAxe({ rules: { 'color-contrast': { enabled: false } } })

/** Violations an audit would call serious or critical. */
export async function seriousViolations(el: Element): Promise<string[]> {
  const r = await axe(el)
  return r.violations.filter((v) => v.impact === 'serious' || v.impact === 'critical').map((v) => `${v.id}: ${v.help}`)
}
