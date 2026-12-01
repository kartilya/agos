// Where a torrent's files are, worked out as the server does it
// (internal/rt/torrent.go: DataPath). The remove dialog shows it, so you see
// the exact path that "delete data" would remove. Change both together;
// dataPath.test.ts holds the Go cases.
import type { Torrent } from './types'

/** Go's path.Clean: the shortest equivalent path, with no trailing slash. */
export function cleanPath(p: string): string {
  if (p === '') return '.'
  const rooted = p.startsWith('/')
  const out: string[] = []
  for (const part of p.split('/')) {
    if (part === '' || part === '.') continue
    if (part === '..') {
      if (out.length > 0 && out[out.length - 1] !== '..') out.pop()
      else if (!rooted) out.push('..')
      continue
    }
    out.push(part)
  }
  const s = out.join('/')
  return rooted ? '/' + s : s || '.'
}

const parent = (p: string) => {
  const c = cleanPath(p)
  const i = c.lastIndexOf('/')
  return i < 0 ? '.' : i === 0 ? '/' : c.slice(0, i)
}

/** internal/rt/torrent.go: DataPathFrom. */
function fromDir(dir: string, name: string, multi: boolean): string {
  if (dir === '') return ''
  if (multi) return cleanPath(dir)
  if (name === '') return ''
  return cleanPath(`${dir}/${name}`)
}

/** internal/rt/torrent.go: DataPath. "" when nothing says where the files are. */
export function dataPath(t: Pick<Torrent, 'dir' | 'basePath' | 'name' | 'multi' | 'active'>): string {
  if (t.basePath !== '') {
    const base = cleanPath(t.basePath)
    // An active download's base_path is live; only a closed one goes stale.
    const agrees = t.dir === '' || (t.multi ? base === cleanPath(t.dir) : parent(base) === cleanPath(t.dir))
    if (t.active || agrees) return base
  }
  const p = fromDir(t.dir, t.name, t.multi)
  if (p !== '') return p
  return t.basePath !== '' ? cleanPath(t.basePath) : ''
}

const folders = new WeakMap<object, string>()
/** internal/rt/torrent.go: ParentDir. The folder the torrent's data sits in; "" when unknown. */
export function folder(t: Pick<Torrent, 'dir' | 'multi'>): string {
  let f = folders.get(t)
  if (f === undefined) {
    f = t.multi && t.dir !== '' ? parent(t.dir) : t.dir
    folders.set(t, f)
  }
  return f
}
