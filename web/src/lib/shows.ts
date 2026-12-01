// Follows: the types the server sends (internal/api/shows.go, feeds.go,
// internal/follow/show.go) and the calls to /api/feeds, /api/shows and
// /api/grabs. A feed's address is secret: the server only ever sends it masked.
import { api, json } from './api'

export type MatchMode = 'is' | 'starts' | 'contains'
export type Copies = '' | 'best' | 'first' | 'every'
export type From = '' | 'next' | 'season' | 'everything'
export type Later = '' | 'ignore' | 'also'

export type Kind = 'episodes' | 'any'

/** internal/follow/show.go: Show (the choices a person makes) */
export interface ShowSpec {
  match: { mode: MatchMode; words: string[] }
  /** Feed ids; empty follows every feed. */
  feeds: number[]
  copies: Copies
  /** "2160p", "1080p", "720p"; empty accepts any. */
  quality: string[]
  extras: { hdr: boolean; remux: boolean; surround: boolean }
  /** Seconds to wait for a better copy: 0, 7200, 10800, 21600, 86400. */
  wait: number
  from: From
  later: Later
  label: string
  /** What the follow takes: 'episodes' takes episodes and season packs and skips films, complete-series packs, extras and soundtracks. Absent from an older server, which means 'episodes'. */
  kind?: Kind
  /** Set by the server; ignored on input. */
  since: number
}

/** internal/api/shows.go: showBody */
export interface Show {
  id: number
  name: string
  spec: ShowSpec
  enabled: boolean
  /** "" for a show made here, "rutorrent" for an imported one. */
  source: string
  /** The spec as one sentence. */
  text: string
  /** The best copy the show's series usually comes in, "" when unknown. */
  usual: string
  /** `label` is what the server calls the release ("S03E05", "v2.1"); absent until it sends one. */
  last: { title: string; at: number; label?: string } | null
  /** Releases in a waiting window now. */
  waiting: number
  grabs: number
  /** Why the newest grab failed, "" when none did. */
  problem: string
  /** Series on the feeds this show's name matches; 0 means nothing does. */
  titles: number
}

/** internal/api/feeds.go: feedBody. `url` is masked: scheme and host only. */
export interface Feed {
  id: number
  name: string
  url: string
  label: string
  every: number
  enabled: boolean
  checked: number
  ok: number
  error: string
  items: number
}

export type PreviewDo = 'grab' | 'wait' | 'skip' | 'had'
export interface PreviewRow {
  title: string
  do: PreviewDo
  reason: string
  at: number
  episode: string
  quality: string
}
export interface Preview {
  text: string
  days: number
  grabbed: number
  skipped: number
  rows: PreviewRow[]
}
export interface TitleHit {
  title: string
  key: string
  count: number
  usual: string
}

export interface ShowInput {
  name: string
  enabled?: boolean
  spec: ShowSpec
}

export const WAITS: readonly { value: number; label: string }[] = [
  { value: 0, label: "Don't wait" },
  { value: 7200, label: '2 hours' },
  { value: 10800, label: '3 hours' },
  { value: 21600, label: '6 hours' },
  { value: 86400, label: 'A day' },
]

/** The defaults of a new show (the owner's: best copy, 2160p and 1080p, HDR counts, wait 3 hours, from the next episode). */
export function newSpec(label = ''): ShowSpec {
  return {
    match: { mode: 'starts', words: [] },
    feeds: [],
    copies: 'best',
    quality: ['2160p', '1080p'],
    extras: { hdr: true, remux: false, surround: false },
    wait: 10800,
    from: 'next',
    later: 'ignore',
    label,
    kind: 'episodes',
    since: 0,
  }
}

/** What a person typed, as the server matches it: lower case, apostrophes gone, other punctuation a space, "&" as "and". */
export function wordsOf(text: string): string[] {
  return text
    .toLowerCase()
    .replace(/&/g, ' and ')
    .replace(/['’`]/g, '')
    .replace(/[^\p{L}\p{N}]+/gu, ' ')
    .split(' ')
    .filter(Boolean)
}

export const COPIES_TEXT: Record<string, string> = {
  best: 'Best copy only',
  first: 'First to arrive',
  every: 'Every copy',
}
export const copiesText = (c: Copies): string => COPIES_TEXT[c] ?? COPIES_TEXT.best
export const qualityText = (q: readonly string[]): string => (q.length ? q.join(' or ') : 'Any quality')

export const listFeeds = async (): Promise<Feed[]> => (await api<{ feeds: Feed[] }>('/api/feeds')).feeds
export const createFeed = (b: { name: string; url: string; label: string; every: number }) => api<Feed>('/api/feeds', json('POST', b))
export const updateFeed = (
  id: number,
  b: {
    name: string
    label: string
    every: number
    enabled: boolean
    url?: string
  },
) => api<Feed>(`/api/feeds/${id}`, json('PUT', b))
/** Answers how many shows followed only this feed and were paused. */
export const deleteFeed = async (id: number): Promise<{ paused: number }> => {
  const r = await api<{ paused?: number } | undefined>(`/api/feeds/${id}`, {
    method: 'DELETE',
  })
  return { paused: r?.paused ?? 0 }
}
export const checkFeed = (id: number) => api<Feed>(`/api/feeds/${id}/check`, json('POST', {}))
/** One thing a feed lists. Never its link: that carries the passkey and stays on the server. */
export interface FeedItem {
  id: number
  title: string
  /** The feed's date for it, or when Agos first saw it. */
  at: number
  /** A torrent from this item was loaded before. */
  taken: boolean
}
export interface FeedItemPage {
  items: FeedItem[]
  /** How many match in all; `items` holds the newest of them. */
  total: number
}
export const feedItems = (id: number, q: string, signal?: AbortSignal) =>
  api<FeedItemPage>(`/api/feeds/${id}/items${q ? `?q=${encodeURIComponent(q)}` : ''}`, { signal })
/** Loads one feed item's torrent. `outcome` is "added" or "already_here". */
export const takeFeedItem = (itemId: number) => api<{ outcome: string; hash: string; name: string }>(`/api/feed-items/${itemId}/grab`, json('POST', {}))

export const listShows = async (): Promise<Show[]> => (await api<{ shows: Show[] }>('/api/shows')).shows
/** One torrent a follow took. `hash` is set only while the torrent is still in rtorrent. */
export interface GrabRow {
  id: number
  name: string
  title: string
  at: number
  state: 'grabbed' | 'retry' | 'failed'
  reason: string
  source: string
  hash: string
}
export interface GrabPage {
  total: number
  page: number
  pages: number
  per: number
  grabs: GrabRow[]
}
export const showGrabs = (id: number, page: number, signal?: AbortSignal) => api<GrabPage>(`/api/shows/${id}/grabs?page=${page}`, { signal })
export const createShow = (b: ShowInput) => api<Show>('/api/shows', json('POST', b))
export const updateShow = (id: number, b: ShowInput) => api<Show>(`/api/shows/${id}`, json('PUT', b))
export const deleteShow = (id: number) => api<void>(`/api/shows/${id}`, { method: 'DELETE' })
export const setShowsEnabled = (ids: number[], enabled: boolean) => api<void>('/api/shows/enabled', json('POST', { ids, enabled }))
export const previewShow = (b: { name: string; spec: ShowSpec; id?: number }, signal?: AbortSignal) => api<Preview>('/api/shows/preview', { ...json('POST', b), signal })
export const showTitles = async (q: string, signal?: AbortSignal): Promise<TitleHit[]> =>
  (await api<{ titles: TitleHit[] }>(`/api/shows/titles?q=${encodeURIComponent(q)}`, { signal })).titles
/** Dismiss a failed grab. */
export const dismissGrab = (id: number) => api<void>(`/api/grabs/${id}`, { method: 'DELETE' })

/** internal/api/import.go: what reading ruTorrent's RSS settings found. Addresses are masked. */
export interface ImportFeed {
  name: string
  url: string
  known: boolean
}
export interface ImportShow {
  name: string
  /** The show as the sentence it would read as. */
  text: string
  /** A show with this name is already followed. */
  known: boolean
  enabledInRutorrent: boolean
  note: string
  /** An earlier import's paused follow of this name will be corrected to match from the start of the name. Only if the run names it in `only`. */
  willUpdate?: boolean
}
export interface ImportByHand {
  name: string
  pattern: string
  why: string
}
export interface ImportRead {
  feeds: ImportFeed[]
  shows: ImportShow[]
  byHand: ImportByHand[]
  /** Past downloads an import would add. */
  history: number
  /** Why an import would be refused (a cap), "" when none. */
  problem: string
}
export interface ImportResult {
  feeds: number
  shows: number
  history: number
  byHand: number
  /** Paused follows from an earlier import corrected to "starts with". Absent from an older server. */
  updated?: number
}

/** Reads ruTorrent's RSS settings folder; changes nothing. */
export const readImport = (path: string) => api<ImportRead>('/api/import/rutorrent/read', json('POST', { path }))
/**
 * Brings the feeds, filters and past downloads over; imported shows start paused.
 * `only` is the `name` of each ticked filter as the read returned it: omitted
 * brings all, an empty list brings no shows.
 */
export const runImport = (path: string, only?: readonly string[]) => api<ImportResult>('/api/import/rutorrent', json('POST', only ? { path, only } : { path }))

/** internal/api/shows.go: what POST /api/shows/from-name read out of a pasted torrent name. */
export interface NameRead {
  name: string
  spec: ShowSpec
  read: { title: string; resolution: string; hdr: string; kind: 'episode' | 'film' | 'other'; known: boolean }
}
export const readName = (text: string, signal?: AbortSignal) => api<NameRead>('/api/shows/from-name', { ...json('POST', { text }), signal })

/**
 * Text that is a release's name rather than a title being typed: a .torrent file name, a path, or
 * dotted words with a token only a release has (S01E02, a size, a year).
 */
export function looksLikeRelease(text: string): boolean {
  const t = text.trim()
  if (/\.torrent$/i.test(t) || /[\\/]/.test(t)) return true
  return (t.match(/\./g) ?? []).length >= 2 && /\b(?:S\d{1,3}E\d{1,3}|(?:720|1080|2160)p|(?:19|20)\d{2})\b/i.test(t)
}
