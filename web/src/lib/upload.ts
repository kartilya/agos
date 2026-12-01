// Everything the Add dialog does before and during its one request: reading
// what was dropped, picking out torrents and links, and sending the lot.
// The server side is internal/api/add.go: files and links in one multipart
// POST, one result per item, in the order sent.
import { ApiError, signedOut } from './api'
import { withBase } from './base'
import { bytes } from './format'

/** The server takes 512 MB (MiB) per request, files and text together. */
export const MAX_REQUEST = 512 * 1024 * 1024
/** The server reads the links field up to 1 MiB. */
export const MAX_LINKS_BYTES = 1024 * 1024
/** A .torrent is tiny. One over 128 MiB is something else, and is listed, not sent. */
export const MAX_TORRENT_FILE = 128 * 1024 * 1024
/** Boundary and headers around each part, with room to spare. */
const PART_OVERHEAD = 1024

export const isTorrentName = (name: string): boolean => name.toLowerCase().endsWith('.torrent')

/** The same file dropped twice is one file: name, size and last change. */
export const fileKey = (f: Pick<File, 'name' | 'size' | 'lastModified'>): string => `${f.name}\u0000${f.size}\u0000${f.lastModified}`

export interface Skipped {
  name: string
  reason: string
}

/** What one drop, pick or paste brought. */
export interface Batch {
  files: File[]
  /** Files dropped directly that are not torrents: listed, never sent. */
  skipped: Skipped[]
  /** Other files found inside folders: only counted. */
  otherCount: number
  /** Entries the browser would not let this page read: only counted. */
  unreadable: number
  /** Pasted text, for the links field. */
  links?: string
}

export const NOT_TORRENT = 'Not a .torrent file'

// ---- reading a drop ----

interface EntryLike {
  isFile: boolean
  isDirectory: boolean
  name: string
  file?: (ok: (f: File) => void, fail: (e: unknown) => void) => void
  createReader?: () => { readEntries: (ok: (e: EntryLike[]) => void, fail: (e: unknown) => void) => void }
}
interface ItemLike {
  kind: string
  getAsFile: () => File | null
  webkitGetAsEntry?: () => EntryLike | null
}
export interface DropLike {
  items?: ArrayLike<ItemLike>
  files?: ArrayLike<File>
}

const fileOf = (e: EntryLike) => new Promise<File | null>((ok) => (e.file ? e.file(ok, () => ok(null)) : ok(null)))

/** Every batch from readEntries: it hands back at most 100 at a time, until it returns none or fails. */
async function entriesOf(dir: EntryLike, into: Batch): Promise<EntryLike[]> {
  const reader = dir.createReader?.()
  if (!reader) {
    into.unreadable++
    return []
  }
  const all: EntryLike[] = []
  for (;;) {
    const part = await new Promise<EntryLike[] | null>((ok) => reader.readEntries(ok, () => ok(null)))
    if (part === null) {
      into.unreadable++ // the entries after this point are unknown
      return all
    }
    if (part.length === 0) return all
    all.push(...part)
  }
}

async function walk(dir: EntryLike, into: Batch): Promise<void> {
  const entries = await entriesOf(dir, into)
  const files = await Promise.all(entries.filter((e) => e.isFile).map(fileOf))
  for (const f of files) {
    if (!f) {
      into.unreadable++
      continue
    }
    if (isTorrentName(f.name)) into.files.push(f)
    else into.otherCount++
  }
  for (const e of entries) if (e.isDirectory) await walk(e, into)
}

/**
 * Reads a drop. The browser empties the drop's items once the handler
 * returns, so every entry is taken before the first await.
 */
export function collectDrop(dt: DropLike): Promise<Batch> {
  const batch: Batch = { files: [], skipped: [], otherCount: 0, unreadable: 0 }
  const dirs: EntryLike[] = []
  const direct: File[] = []
  const items = Array.from(dt.items ?? [])
  if (items.length > 0) {
    for (const it of items) {
      if (it.kind !== 'file') continue
      const entry = it.webkitGetAsEntry?.() ?? null
      if (entry?.isDirectory) dirs.push(entry)
      else {
        const f = it.getAsFile()
        if (f) direct.push(f)
        else batch.unreadable++
      }
    }
  } else direct.push(...Array.from(dt.files ?? []))
  for (const f of direct) {
    if (isTorrentName(f.name)) batch.files.push(f)
    else batch.skipped.push({ name: f.name, reason: NOT_TORRENT })
  }
  return (async () => {
    for (const d of dirs) await walk(d, batch)
    return batch
  })()
}

/** What a file picker or folder picker returned. A folder pick's files all carry a path. */
export function fromPicker(list: ArrayLike<File>, folder: boolean): Batch {
  const batch: Batch = { files: [], skipped: [], otherCount: 0, unreadable: 0 }
  for (const f of Array.from(list)) {
    if (isTorrentName(f.name)) batch.files.push(f)
    else if (folder) batch.otherCount++
    else batch.skipped.push({ name: f.name, reason: NOT_TORRENT })
  }
  return batch
}

/** Torrent files over MAX_TORRENT_FILE move from the files to the skipped, with the reason. */
export function screenBatch(b: Batch): Batch {
  const big = b.files.filter((f) => f.size > MAX_TORRENT_FILE)
  if (big.length === 0) return b
  const reason = `Too big: over ${bytes(MAX_TORRENT_FILE)}`
  return { ...b, files: b.files.filter((f) => f.size <= MAX_TORRENT_FILE), skipped: [...b.skipped, ...big.map((f) => ({ name: f.name, reason }))] }
}

/** Adds skipped files to a list, leaving out any name already on it. */
export function mergeSkipped(have: readonly Skipped[], more: readonly Skipped[]): Skipped[] {
  const seen = new Set(have.map((s) => s.name))
  const list = [...have]
  for (const s of more) {
    if (!seen.has(s.name)) {
      seen.add(s.name)
      list.push(s)
    }
  }
  return list
}

/** Adds files to a list, leaving out any already in it. */
export function mergeFiles(have: readonly File[], more: readonly File[]): { list: File[]; repeats: number } {
  const seen = new Set(have.map(fileKey))
  const list = [...have]
  let repeats = 0
  for (const f of more) {
    const k = fileKey(f)
    if (seen.has(k)) repeats++
    else {
      seen.add(k)
      list.push(f)
    }
  }
  return { list, repeats }
}

// ---- links ----

const LINK = /^(magnet:|https?:\/\/)/i

/** Whitespace-separated pieces that are magnets or web links, without repeats, and how many pieces were something else. */
export function parseLinks(text: string): { links: string[]; ignored: number } {
  const links: string[] = []
  const seen = new Set<string>()
  let ignored = 0
  for (const piece of text.split(/\s+/)) {
    if (!piece) continue
    if (!LINK.test(piece)) ignored++
    else if (!seen.has(piece)) {
      seen.add(piece)
      links.push(piece)
    }
  }
  return { links, ignored }
}

// ---- the request ----

/** Why this set cannot go in one request, or null. Said before sending. */
export function sizeProblem(files: readonly File[], links: readonly string[], fmt: (n: number) => string): string | null {
  const text = links.join('\n')
  if (new TextEncoder().encode(text).length > MAX_LINKS_BYTES) {
    return 'Those links add up to more than Agos can take at once. Remove some and add them in a second round.'
  }
  const total = files.reduce((n, f) => n + f.size + PART_OVERHEAD, 0) + new TextEncoder().encode(text).length
  if (total > MAX_REQUEST) {
    return `These files add up to ${fmt(total)}, and Agos takes ${fmt(MAX_REQUEST)} at a time. Remove some and add them in a second round.`
  }
  return null
}

export type Outcome = 'added' | 'already_here' | 'failed'
export interface AddResult {
  name: string
  hash: string
  outcome: Outcome
  reason: string
}

export function buildForm(o: { files: readonly File[]; links: readonly string[]; label: string; start: boolean }): FormData {
  const form = new FormData()
  for (const f of o.files) form.append('files', f, f.name)
  if (o.links.length > 0) form.append('links', o.links.join('\n'))
  form.append('label', o.label.trim())
  form.append('start', String(o.start))
  return form
}

/** The reason in a plain sentence: the server's own for most, reworded where it names an internal. */
export function reasonText(r: AddResult): string {
  if (r.outcome === 'added') return 'Added'
  if (r.outcome === 'already_here') return 'Already here'
  // The server names the client it was meant for: "Too large for rtorrent".
  const big = /^Too large for (.+)$/.exec(r.reason)
  if (big) return `Too big for ${big[1]} to load`
  switch (r.reason) {
    case '':
      return "Couldn't be added"
    default:
      return r.reason
  }
}

export interface NamedResult {
  /** What the person sent: the dropped file's name, or the link. The server's name when the two cannot be matched. */
  main: string
  /** The torrent's own name, when it differs from main. */
  detail?: string
  result: AddResult
}

const bare = (n: string) => n.replace(/\.torrent$/i, '').trim().toLowerCase()

/**
 * Pairs each result with what was sent. The server answers in the order it
 * was sent (files first, then links); that is trusted only when the counts
 * agree. Otherwise the server's names are shown as given, never guessed at.
 */
export function nameResults(sent: readonly string[], results: readonly AddResult[]): { rows: NamedResult[]; matched: boolean } {
  const matched = sent.length === results.length
  const rows = results.map((result, i) => {
    if (!matched) return { main: result.name || 'Unnamed item', result }
    const main = sent[i]
    const own = result.name?.trim()
    return own && bare(own) !== bare(main) ? { main, detail: own, result } : { main, result }
  })
  return { rows, matched }
}

export function countOutcomes(results: readonly AddResult[]): Record<Outcome, number> {
  const n: Record<Outcome, number> = { added: 0, already_here: 0, failed: 0 }
  for (const r of results) n[r.outcome] = (n[r.outcome] ?? 0) + 1
  return n
}

export interface SendOptions {
  onProgress?: (loaded: number, total: number) => void
  /** Fires when the whole request is on its way and only the answer is awaited. */
  onSent?: () => void
  signal?: AbortSignal
}

/** One POST for any number of items. XMLHttpRequest, for the upload progress fetch cannot give. */
export function sendAdd(form: FormData, o: SendOptions = {}): Promise<AddResult[]> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest()
    x.open('POST', withBase('/api/torrents'))
    x.setRequestHeader('X-Agos', '1')
    x.setRequestHeader('Accept', 'application/json')
    x.withCredentials = true
    x.upload.onprogress = (e) => {
      if (e.lengthComputable) o.onProgress?.(e.loaded, e.total)
    }
    x.upload.onload = () => o.onSent?.()
    x.onerror = () => reject(new ApiError(0, "Couldn't reach Agos. Check the connection and try again."))
    x.onabort = () => reject(new DOMException('Stopped', 'AbortError'))
    x.onload = () => {
      let body: unknown = null
      try {
        body = JSON.parse(x.responseText)
      } catch {
        // not JSON
      }
      if (x.status >= 200 && x.status < 300) {
        const results = (body as { results?: AddResult[] } | null)?.results
        if (Array.isArray(results)) return resolve(results)
        return reject(new ApiError(x.status, 'Agos answered in a way this page could not read.'))
      }
      if (x.status === 401) signedOut()
      reject(new ApiError(x.status, (body as { error?: string } | null)?.error ?? 'Something went wrong.'))
    }
    if (o.signal) {
      if (o.signal.aborted) return reject(new DOMException('Stopped', 'AbortError'))
      o.signal.addEventListener('abort', () => x.abort(), { once: true })
    }
    x.send(form)
  })
}
