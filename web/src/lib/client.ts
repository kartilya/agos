// Which torrent client Agos is running against, and what it can do. The
// server reports it in /api/me (before sign-in too); a screen reads it with
// useClient() so its sentences name the client and it offers only what exists.
import { createContext, createElement, useContext, type ReactNode } from 'react'

/** internal/client: Capabilities. */
export interface Can {
  mover: boolean
  unstick: boolean
  rutorrentImport: boolean
  disks: boolean
  trackerToggle: boolean
  torrentFile: boolean
  comment: boolean
}

/** internal/api/login.go: the "client" block of /api/me. */
export interface ClientInfo {
  kind: 'rtorrent' | 'qbittorrent'
  /** How the client is called in a sentence. */
  name: string
  can: Can
}

/** What is assumed when the server did not say: rtorrent, with everything on. */
export const RTORRENT: ClientInfo = {
  kind: 'rtorrent',
  name: 'rtorrent',
  can: { mover: true, unstick: true, rutorrentImport: true, disks: true, trackerToggle: true, torrentFile: true, comment: true },
}

/** The client block as the server sent it, or the default when it is missing or not whole. */
export function clientFrom(raw: Partial<ClientInfo> | null | undefined): ClientInfo {
  if (!raw || typeof raw.name !== 'string' || !raw.name || (raw.kind !== 'rtorrent' && raw.kind !== 'qbittorrent')) return RTORRENT
  return { kind: raw.kind, name: raw.name, can: { ...RTORRENT.can, ...raw.can } }
}

interface Held {
  info: ClientInfo
  /** Ask /api/me again: what the client can do may change once it is connected. */
  refresh: () => void
}
const none: Held = { info: RTORRENT, refresh: () => {} }
const ClientContext = createContext<Held>(none)

export function ClientProvider({ info, refresh, children }: { info: ClientInfo; refresh?: () => void; children: ReactNode }) {
  return createElement(ClientContext.Provider, { value: { info, refresh: refresh ?? none.refresh } }, children)
}

export function useClient(): ClientInfo {
  return useContext(ClientContext).info
}

export function useRefreshClient(): () => void {
  return useContext(ClientContext).refresh
}
