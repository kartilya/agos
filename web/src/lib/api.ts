// Every request to the server goes through api(). It adds the header the
// server demands on anything that changes state, reads JSON errors, and tells
// the app when the session has ended.

import { withBase } from './base'

export class ApiError extends Error {
  readonly status: number
  /** What the server sent with the error, when it was JSON (a 409 carries the current count). */
  readonly body: unknown
  constructor(status: number, message: string, body: unknown = null) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.body = body
  }
}

let onUnauthorized: (() => void) | null = null

/** The app registers what happens on a 401: show the sign-in page. */
export function setUnauthorizedHandler(fn: (() => void) | null): void {
  onUnauthorized = fn
}

/** For the one request that cannot go through api(): the upload, which needs progress. */
export function signedOut(): void {
  onUnauthorized?.()
}

export async function api<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('X-Agos', '1')
  headers.set('Accept', 'application/json')
  if (init.body != null && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json')

  let res: Response
  try {
    res = await fetch(withBase(path), { ...init, headers, credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, "Couldn't reach Agos. Check the connection and try again.")
  }
  if (res.status === 204) return undefined as T

  let body: unknown = null
  try {
    body = await res.json()
  } catch {
    // not JSON; handled below
  }
  if (!res.ok) {
    if (res.status === 401) onUnauthorized?.()
    const msg = (body as { error?: string } | null)?.error
    throw new ApiError(res.status, msg ?? 'Something went wrong.', body)
  }
  return body as T
}

/** JSON body helper: api('/api/x', json('POST', {…})). */
export function json(method: string, body: unknown): RequestInit {
  return { method, body: JSON.stringify(body) }
}
