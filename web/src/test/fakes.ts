import type { ClientInfo } from '../lib/client'
import type { PatchMessage, SnapshotMessage, Torrent } from '../lib/types'

// Stand-ins for the browser's EventSource and for what the server sends.
export class FakeEventSource {
  static all: FakeEventSource[] = []
  readyState = 0
  closed = false
  listeners = new Map<string, ((e: MessageEvent) => void)[]>()
  onerror: (() => void) | null = null
  url: string
  constructor(url: string) {
    this.url = url
    FakeEventSource.all.push(this)
  }
  addEventListener(type: string, fn: (e: MessageEvent) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn])
  }
  close() {
    this.closed = true
  }
  emit(type: string, data: unknown) {
    for (const fn of this.listeners.get(type) ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data) }))
  }
  fail() {
    this.onerror?.()
  }
}

export const torrent = (hash: string, o: Partial<Torrent> = {}): Torrent => ({
  hash, name: `Name ${hash}`, label: '', dir: '/d', basePath: '', message: '', size: 100, done: 50,
  upTotal: 0, upRate: 0, downRate: 10, ratio: 0, added: 1, finished: 0, peers: 1, seeds: 0, multi: false,
  complete: false, active: true, hashing: false, appAdded: true, status: 'downloading', tracker: '', lastActive: 0, ...o,
})
const totals = { count: 0, downloading: 0, seeding: 0, stopped: 0, errors: 0, upRate: 0, downRate: 0 }
export const snapshot = (torrents: Torrent[], o: Partial<SnapshotMessage> = {}): SnapshotMessage => ({
  rev: 1, torrents, rtOK: true, lastOKAt: 1000, totals, pending: [], ...o,
})
export const patch = (rev: number, o: Partial<PatchMessage> = {}): PatchMessage => ({
  rev, upsert: [], remove: [], rtOK: true, lastOKAt: 1000, totals, ...o,
})

/** qBittorrent as /api/me describes it: no mover, no import, no disks, no tracker switch, no .torrent link. */
export const QBIT: ClientInfo = {
  kind: 'qbittorrent',
  name: 'qBittorrent',
  can: { mover: false, unstick: false, rutorrentImport: false, disks: false, trackerToggle: false, torrentFile: false, comment: false },
}
