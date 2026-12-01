// Filtering and sorting the torrent list. Pure functions over the in-memory
// list; nothing here touches React or the network.
import { matchesSentence, type Sentence } from './saved'
import { folder } from './dataPath'
import type { Status, Torrent } from './types'

export type Filter = 'all' | 'arriving' | 'seeding' | 'stopped' | 'needs'

export const FILTERS: { id: Filter; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'arriving', label: 'Arriving' },
  { id: 'seeding', label: 'Seeding' },
  { id: 'stopped', label: 'Stopped' },
  { id: 'needs', label: 'Needs you' },
]

export type SortKey =
  | 'name' | 'label' | 'status' | 'progress' | 'size' | 'ratio' | 'added'
  | 'down' | 'up' | 'uploaded' | 'seeds' | 'peers' | 'finished' | 'lastActive' | 'tracker' | 'folder'
export interface Sort {
  key: SortKey
  dir: 'asc' | 'desc'
}

/** Newest added first. */
export const DEFAULT_SORT: Sort = { key: 'added', dir: 'desc' }

/** The direction a column starts in when it is chosen: words A to Z, numbers and dates biggest first. */
export function firstDir(key: SortKey): Sort['dir'] {
  return key === 'name' || key === 'label' || key === 'status' || key === 'tracker' || key === 'folder' ? 'asc' : 'desc'
}

export const SORT_LABELS: Record<SortKey, string> = {
  name: 'Name', label: 'Label', status: 'Status', progress: 'Progress', size: 'Size', ratio: 'Ratio', added: 'Date added',
  down: 'Download speed', up: 'Upload speed', uploaded: 'Uploaded', seeds: 'Seeds', peers: 'Peers',
  finished: 'Date finished', lastActive: 'Last active', tracker: 'Tracker', folder: 'Folder',
}

/** How far along a torrent is, 0 to 1. */
export function progress(t: Pick<Torrent, 'size' | 'done'>): number {
  return t.size > 0 ? Math.min(1, t.done / t.size) : 0
}

export function matchesFilter(t: Torrent, filter: Filter, needs: ReadonlySet<string>): boolean {
  switch (filter) {
    case 'all': return true
    case 'arriving': return t.status === 'downloading' || t.status === 'checking'
    case 'seeding': return t.status === 'seeding'
    case 'stopped': return t.status === 'stopped'
    case 'needs': return needs.has(t.hash)
  }
}

// Search text per torrent, made once while the torrent object lives. A patch
// replaces only the torrents that changed, so most keep their entry.
const haystacks = new WeakMap<Torrent, string>()
function haystack(t: Torrent): string {
  let h = haystacks.get(t)
  if (h === undefined) {
    h = `${t.name}\n${t.label}`.toLowerCase()
    haystacks.set(t, h)
  }
  return h
}

export function searchWords(query: string): string[] {
  return query.toLowerCase().split(/\s+/).filter(Boolean)
}

const HASH_START = /^[0-9a-f]{8,40}$/

/** Every word must appear in the name or the label, or be the start of the info hash (8 characters or more). */
export function matchesSearch(t: Torrent, words: string[]): boolean {
  if (words.length === 0) return true
  const h = haystack(t)
  return words.every((w) => h.includes(w) || (HASH_START.test(w) && t.hash.toLowerCase().startsWith(w)))
}

// Names compare by a key with every run of digits padded, so "S2" sorts before
// "S10", and plain string comparison stays fast on 6,000 names.
const nameKeys = new WeakMap<Torrent, string>()
function nameKey(t: Torrent): string {
  let k = nameKeys.get(t)
  if (k === undefined) {
    k = t.name.toLowerCase().replace(/\d+/g, (d) => d.padStart(12, '0'))
    nameKeys.set(t, k)
  }
  return k
}

const STATUS_RANK: Record<Status, number> = { error: 0, downloading: 1, checking: 2, moving: 3, seeding: 4, stopped: 5 }

type Compare = (a: Torrent, b: Torrent) => number
const text = (x: string, y: string) => (x < y ? -1 : x > y ? 1 : 0)
const num = (x: number, y: number) => x - y

function byKey(key: SortKey): Compare {
  switch (key) {
    case 'name': return (a, b) => text(nameKey(a), nameKey(b))
    case 'label': return (a, b) => text(a.label.toLowerCase(), b.label.toLowerCase())
    case 'status': return (a, b) => num(STATUS_RANK[a.status] ?? 9, STATUS_RANK[b.status] ?? 9)
    case 'progress': return (a, b) => num(progress(a), progress(b))
    case 'size': return (a, b) => num(a.size, b.size)
    case 'ratio': return (a, b) => num(a.ratio, b.ratio)
    case 'added': return (a, b) => num(a.added, b.added)
    case 'down': return (a, b) => num(a.downRate, b.downRate)
    case 'up': return (a, b) => num(a.upRate, b.upRate)
    case 'uploaded': return (a, b) => num(a.upTotal, b.upTotal)
    case 'seeds': return (a, b) => num(a.seeds, b.seeds)
    case 'peers': return (a, b) => num(a.peers, b.peers)
    case 'finished': return (a, b) => num(a.finished, b.finished)
    case 'lastActive': return (a, b) => num(a.lastActive ?? 0, b.lastActive ?? 0)
    case 'tracker': return (a, b) => text(a.tracker ?? '', b.tracker ?? '')
    case 'folder': return (a, b) => text(folder(a), folder(b))
  }
}

export interface View {
  filter: Filter
  query: string
  /** Hashes the server says need the person. */
  needs: ReadonlySet<string>
  sort: Sort
  /** Only torrents with this label; '' means only those with none. Left out or null: any label. */
  label?: string | null
  /** Only torrents on this tracker (its host name); '' means only those with none. Left out or null: any tracker. */
  tracker?: string | null
  /** Only torrents this saved filter matches. Left out or null: no condition. */
  sentence?: Sentence | null
  /** Unix seconds the sentence's ages count from. Left out: the clock now. */
  now?: number
}

/** How many torrents each label has, and how much they hold, most used first. '' is "no label" and comes before the rest. */
export function labelTotals(list: readonly Torrent[]): { label: string; count: number; size: number }[] {
  const m = new Map<string, { label: string; count: number; size: number }>()
  for (const t of list) {
    let e = m.get(t.label)
    if (!e) m.set(t.label, (e = { label: t.label, count: 0, size: 0 }))
    e.count++
    e.size += t.size
  }
  return [...m.values()].sort((a, b) => Number(b.label === '') - Number(a.label === '') || b.count - a.count || text(a.label, b.label))
}

/** How many torrents each tracker has, and how much they hold, most used first. '' is "no tracker" and comes last. */
export function trackerTotals(list: readonly Torrent[]): { tracker: string; count: number; size: number }[] {
  const m = new Map<string, { tracker: string; count: number; size: number }>()
  for (const t of list) {
    const k = t.tracker ?? ''
    let e = m.get(k)
    if (!e) m.set(k, (e = { tracker: k, count: 0, size: 0 }))
    e.count++
    e.size += t.size
  }
  return [...m.values()].sort((a, b) => Number(a.tracker === '') - Number(b.tracker === '') || b.count - a.count || text(a.tracker, b.tracker))
}

/** The list to show. Returns a new array; the input is left alone. */
export function filterAndSort(list: readonly Torrent[], v: View): Torrent[] {
  const words = searchWords(v.query)
  const label = v.label ?? null
  const tracker = v.tracker ?? null
  const sentence = v.sentence ?? null
  const now = v.now ?? Math.floor(Date.now() / 1000)
  const out = list.filter(
    (t) => (label === null || t.label === label) && (tracker === null || (t.tracker ?? '') === tracker) && matchesFilter(t, v.filter, v.needs) && matchesSearch(t, words) && (sentence === null || matchesSentence(sentence, t, now)),
  )
  const main = byKey(v.sort.key)
  const sign = v.sort.dir === 'asc' ? 1 : -1
  // Ties go newest first, then by hash, so the order never shuffles between updates.
  return out.sort((a, b) => sign * main(a, b) || b.added - a.added || text(a.hash, b.hash))
}
