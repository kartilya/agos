// Shapes the server sends. Each mirrors one Go type; change them together.
import type { ClientInfo } from './client'

/** internal/rt/torrent.go: Status */
export type Status = 'downloading' | 'seeding' | 'stopped' | 'checking' | 'error' | 'moving'

/** internal/rt/torrent.go: Torrent. Sizes are bytes, times Unix seconds. */
export interface Torrent {
  hash: string
  name: string
  label: string
  dir: string
  basePath: string
  message: string
  size: number
  done: number
  upTotal: number
  upRate: number
  downRate: number
  ratio: number
  added: number
  finished: number
  peers: number
  /** How many of the connected peers have the whole torrent. */
  seeds: number
  multi: boolean
  complete: boolean
  active: boolean
  hashing: boolean
  appAdded: boolean
  status: Status
  /** The tracker's host name; '' for none, and until the server has learned it. */
  tracker: string
  /** When the server last saw it moving data (unix seconds); 0 if it never has. */
  lastActive: number
}

/** internal/state/store.go: Totals */
export interface Totals {
  count: number
  downloading: number
  seeding: number
  stopped: number
  errors: number
  upRate: number
  downRate: number
}

/** internal/queue/queue.go: Update. State is pending, running, done or failed. */
export interface Action {
  id: string
  kind: string
  hash: string
  label: string
  state: 'pending' | 'running' | 'done' | 'failed'
  error: string
  attempts: number
  at: number
}

/** internal/attention/attention.go: Item */
export interface AttentionItem {
  kind: string
  hash: string
  name: string
  reason: string
  since: number
  actions: string[] | null
  /** Only on a rule's card (internal/attention: RuleInfo). */
  /** Only on a failed followed-show grab's card (internal/attention: GrabInfo). */
  grab?: { id: number; showId?: number; show: string }
  rule?: { id: number; action: string; count: number; size: number; diskFrom: number; diskTo: number; fingerprint: string }
  /** Only on a torrent_error card for a single episode: whether another torrent already covers it. */
  cover?: { kind: 'pack' | 'episode' | 'similar' | 'none'; hash: string; name: string; more: number }
}

/** internal/api/events.go: snapshotMessage (event "snapshot") */
export interface SnapshotMessage {
  rev: number
  torrents: Torrent[]
  rtOK: boolean
  lastOKAt: number
  totals: Totals
  pending: Action[]
  /** Why the client is not answering, when it is not a plain failure. */
  reason?: 'signin_refused'
}

/** internal/state/store.go: Event (event "patch") */
export interface PatchMessage {
  rev: number
  upsert: Torrent[]
  remove: string[]
  rtOK: boolean
  lastOKAt: number
  totals: Totals
  reason?: 'signin_refused'
}

/** internal/api/login.go: me. user is null when nobody is signed in. */
export interface Me {
  setupNeeded: boolean
  user: string | null
  /** Present before sign-in too; missing from an older server, which is rtorrent. */
  client?: ClientInfo
}

/** internal/db/queries.go: Activity. Detail depends on Kind; see lib/story.ts. */
export interface ActivityRow {
  id: number
  at: number
  kind: string
  hash: string
  name: string
  detail: string
}

/** internal/rt/detail.go: File, Peer, Tracker. */
export interface FileRow {
  path: string
  size: number
  done: number
  /** 0 skipped, 1 normal, 2 high. */
  priority: number
}
export interface PeerRow {
  address: string
  client: string
  downRate: number
  upRate: number
  /** A percentage. */
  progress: number
  encrypted: boolean
  /** The peer connected to us. */
  incoming: boolean
}
/** What rtorrent knows about a torrent beyond its row in the list. */
export interface TorrentInfo {
  /** The .torrent file's comment, where ruTorrent recorded one. */
  comment: string
  private: boolean
  /** When the .torrent file was made (unix seconds); 0 if it does not say. */
  created: number
  /** Every byte received, so it can pass the size. */
  downloaded: number
}
export interface TrackerRow {
  url: string
  enabled: boolean
  seeders: number
  leechers: number
  lastAnnounce: number
  message: string
}

/** internal/attention/attention.go: DiskView (the part of /api/home the detail screen reads). */
export interface DiskView {
  path: string
  /** Every watched folder on this disk (the server lists one reading per disk). */
  paths?: string[]
  total: number
  free: number
  checkedAt: number
  usedPercent: number
  /** ok, low or unknown. */
  state: 'ok' | 'low' | 'unknown'
}
