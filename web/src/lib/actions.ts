// What the buttons send. The shapes mirror internal/api/actions.go.
import { api, ApiError, json } from './api'

export type Kind = 'start' | 'stop' | 'recheck' | 'remove' | 'label' | 'moveTo' | 'retry' | 'announce'

/** The server answers 202 with the queued action ids, and for a label change one undo token per torrent. */
export interface ActionResponse {
  ids: string[]
  undoTokens?: Record<string, string>
  undoToken?: string
}

/** internal/api/actions.go: maxActionHashes. */
export const MAX_HASHES = 5000

export interface Extra {
  label?: string
  dir?: string
  withData?: boolean
}

/** What happened across every request of one action: some may have been refused after others were queued. */
export interface ActionOutcome extends ActionResponse {
  /** Torrents in requests the server accepted. */
  done: number
  /** Torrents in requests it refused. */
  failed: number
  /** Why the first refused request was refused. */
  reason: string
}

export const reasonOf = (err: unknown) => (err instanceof ApiError ? err.message : 'Something went wrong.')

/**
 * Send one action for any number of torrents, in requests of at most 5,000
 * hashes. The server checks a whole request and then queues it, so a later
 * request can be refused after an earlier one was queued: every request is
 * tried, and what came back from the ones that worked (ids, undo tokens) is kept.
 */
export async function sendAction(kind: Kind, hashes: readonly string[], extra: Extra = {}): Promise<ActionOutcome> {
  const out: ActionOutcome = { ids: [], undoTokens: {}, done: 0, failed: 0, reason: '' }
  for (let i = 0; i < hashes.length; i += MAX_HASHES) {
    const chunk = hashes.slice(i, i + MAX_HASHES)
    try {
      const res = await api<ActionResponse>('/api/actions', json('POST', { kind, hashes: chunk, ...extra }))
      out.ids.push(...(res.ids ?? []))
      Object.assign(out.undoTokens!, res.undoTokens ?? (res.undoToken && chunk.length === 1 ? { [chunk[0]]: res.undoToken } : {}))
      out.done += chunk.length
    } catch (err) {
      out.failed += chunk.length
      out.reason ||= reasonOf(err)
    }
  }
  return out
}

/** Undo label changes, one request per token, a few at a time. A refused one does not stop the rest. */
export async function undoAll(tokens: readonly string[]): Promise<{ done: number; failed: number; reason: string }> {
  const out = { done: 0, failed: 0, reason: '' }
  for (let i = 0; i < tokens.length; i += 8) {
    const results = await Promise.allSettled(tokens.slice(i, i + 8).map((token) => api('/api/actions', json('POST', { kind: 'undo', token }))))
    for (const r of results) {
      if (r.status === 'fulfilled') out.done++
      else {
        out.failed++
        out.reason ||= reasonOf(r.reason)
      }
    }
  }
  return out
}

/** internal/api/mover.go: moverBody (the part a toast needs). */
export interface MoverInfo {
  enabled: boolean
  base: string
  overrides: Record<string, string> | null
  ready: boolean
}

/** Where a torrent with this label goes when it finishes, or null if nothing will move it. internal/mover/rules.go: Destination. */
export function destinationFor(label: string, m: MoverInfo): string | null {
  const l = label.trim()
  if (!m.enabled || !m.ready || !l || l === '.' || l === '..' || /[\\/]/.test(l)) return null
  const own = m.overrides?.[l]
  if (own) return own
  return m.base ? `${m.base.replace(/\/+$/, '')}/${l}` : null
}
