// Labels live in rtorrent, which cannot hold some characters safely. The server
// refuses them too (internal/rt/actions.go: checkLabel); checking here only
// saves the round trip and says it in plain words.

const NAMES: Record<string, string> = {
  '"': 'a quote mark', '\\': 'a backslash', ';': 'a semicolon', ',': 'a comma', '{': 'a curly bracket', '}': 'a curly bracket', $: 'a dollar sign',
}

/** Why a label can't be used, in plain words, or null if it can. */
export function labelProblem(label: string): string | null {
  for (const ch of label) {
    const code = ch.codePointAt(0) ?? 0
    if (code < 0x20 || code === 0x7f) return "A label can't contain a line break or other control character."
    if (NAMES[ch]) return `A label can't contain ${NAMES[ch]}. Take out ${ch === '\\' ? 'the backslash' : `the ${ch}`}.`
  }
  return null
}

/** Why a folder can't be used, or null. The server checks the rest. */
export function folderProblem(dir: string): string | null {
  const d = dir.trim()
  if (!d) return 'Type the folder to move them to.'
  if (!d.startsWith('/')) return 'Type the full path, starting with /.'
  if (d === '/') return "Choose a folder, not the top of the disk."
  // eslint-disable-next-line no-control-regex
  if (/[\x00-\x1f\x7f]/.test(d)) return "A folder path can't contain a line break or other control character."
  return null
}

/** The labels in use, most used first. */
export function labelsIn(torrents: readonly { label: string }[]): [string, number][] {
  const n = new Map<string, number>()
  for (const t of torrents) if (t.label) n.set(t.label, (n.get(t.label) ?? 0) + 1)
  return [...n].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
}
