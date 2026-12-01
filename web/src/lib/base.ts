// Agos can be served under a path such as /agos behind a reverse proxy. The
// server says which in a <meta name="agos-base"> in the page it sends, so one
// build serves any base and no request is needed to learn it. At the root
// there is no tag and the base is empty.

const SAFE = /^(\/[A-Za-z0-9._~-]+)+$/

let cached: string | null = null

/** The base path: "" at the root, otherwise "/agos" (no trailing slash). */
export function base(): string {
  if (cached === null) {
    const v = document.querySelector('meta[name="agos-base"]')?.getAttribute('content') ?? ''
    cached = SAFE.test(v) && !v.includes('..') ? v : ''
  }
  return cached
}

/** Forget what was read, so the next call reads the page again. For tests. */
export function resetBase(): void {
  cached = null
}

/** An app path such as "/api/me" as the browser must ask for it. */
export function withBase(path: string): string {
  return base() + path
}

/** The app path inside a link address, or null if the address is outside Agos. */
export function fromBase(href: string): string | null {
  const b = base()
  if (!href.startsWith('/') || href.startsWith('//')) return null
  if (!b) return href
  if (href === b) return '/'
  return href.startsWith(b + '/') ? href.slice(b.length) : null
}
