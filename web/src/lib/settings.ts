// What the Settings screen reads and writes. Pure functions and the request
// shapes; nothing here touches React.
import { api, ApiError, json } from './api'
import { bytes } from './format'

/** internal/api/mover.go: moverBody */
export interface MoverBody {
  enabled: boolean
  base: string
  overrides: Record<string, string> | null
  /** False until Agos knows rtorrent's download folder. */
  ready: boolean
  preview: { count: number; bytes: number }
  /** Names these settings. Every save sends back the one it was built from. */
  revision: number
}

/** internal/api/settings.go: the keys are the server's own. */
export const EXCLUDE_KEY = 'attention.excludeLabel'
export const MINFREE_KEY = 'disk.minFreePercent'
export const HOLD_KEY = 'holdLabel'
export interface SettingsBody {
  'attention.excludeLabel': string
  'disk.minFreePercent': number
  /** No rule ever picks a torrent with this label. */
  holdLabel?: string
  /** Where the client is reached; read-only, and absent when the program does not know. */
  clientAddress?: string
  /** The same address under its old key; present for rtorrent only. */
  rtorrent?: string
  /** qBittorrent files new torrents by label on its own; absent when unknown. */
  autoManagement?: boolean
}

export const getMover = () => api<MoverBody>('/api/mover')
export const getSettings = () => api<SettingsBody>('/api/settings')
export const putSettings = (body: Partial<Pick<SettingsBody, 'attention.excludeLabel' | 'disk.minFreePercent' | 'holdLabel'>>) => api<SettingsBody>('/api/settings', json('PUT', body))

/**
 * Saves the folders and, when `enabled` is given, the switch. Left out, the
 * switch stays as the server has it, so a folder save can never flip it.
 * Turning it on needs the count the person saw. `revision` is the one the
 * settings it was built from carried; if they have changed since, the server
 * refuses it with a 409 that carries the current settings (see staleCurrent).
 */
export type MoverPut = { enabled?: boolean; base: string; overrides: Record<string, string>; confirmCount?: number; revision: number }
export const putMover = (body: MoverPut) =>
  api<MoverBody>('/api/mover', json('PUT', body))

/** The settings a refused save says are saved now, when the refusal is for a stale revision; otherwise null. */
export function staleCurrent(e: unknown): MoverBody | null {
  if (!(e instanceof ApiError) || e.status !== 409) return null
  const b = e.body as { stale?: unknown; current?: unknown } | null
  return b && b.stale === true && b.current && typeof b.current === 'object' ? (b.current as MoverBody) : null
}

export const changePassword = (current: string, next: string) => api<void>('/api/password', json('POST', { current, new: next }))
export const signOut = () => api<void>('/api/logout', { method: 'POST' })

export const MIN_PASSWORD = 10
/** bcrypt ignores everything after byte 72, so the server refuses a longer one. */
export const MAX_PASSWORD_BYTES = 72

/** Why a new password can't be used, in plain words, or null. */
export function passwordProblem(p: string): string | null {
  if ([...p].length < MIN_PASSWORD) return `Use at least ${MIN_PASSWORD} characters.`
  if (new TextEncoder().encode(p).length > MAX_PASSWORD_BYTES) return `That is too long. Use at most ${MAX_PASSWORD_BYTES} bytes: about ${MAX_PASSWORD_BYTES} letters, fewer with accents or emoji.`
  return null
}

/** Why a percentage can't be used, or null. The server allows 0 to 50. */
export function percentProblem(text: string): string | null {
  const t = text.trim()
  if (t === '' || !Number.isFinite(Number(t))) return 'Type a number from 0 to 50.'
  const n = Number(t)
  return n < 0 || n > 50 ? 'Use a number from 0 to 50. 0 turns the warning off.' : null
}

export const torrentsWord = (n: number) => `${n.toLocaleString()} finished ${n === 1 ? 'torrent' : 'torrents'}`

/** "3 finished torrents (4.2 GB) will move now". */
export const willMove = (count: number, size: number) => `${torrentsWord(count)} (${bytes(size)}) will move now`

/** "<base>/<label>", the folder a label moves to when it has no folder of its own. */
export const defaultFolder = (base: string, label: string) => `${base.replace(/\/+$/, '')}/${label}`

const pad = (n: number) => String(n).padStart(2, '0')
/** "3 s", "2 min 5 s", "1 h 2 min": how long ago, to the second. */
export function span(secs: number): string {
  if (secs < 60) return `${secs} s`
  if (secs < 3600) return `${Math.floor(secs / 60)} min ${pad(secs % 60)} s`.replace(' 00 s', '')
  return `${Math.floor(secs / 3600)} h ${Math.floor((secs % 3600) / 60)} min`
}

