// The Activity screen's list: pages loaded as the person nears the end, and the
// newest entries fetched again every few seconds. A retry keeps what is loaded.
import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, api } from './api'
import { mergeRows, newerThan, PAGE } from './activity'
import type { ActivityRow } from './types'

interface Page {
  items: ActivityRow[] | null
  next: number
}

export interface ActivityList {
  rows: ActivityRow[]
  /** The first page has not arrived. */
  loading: boolean
  /** The next page is on its way. */
  loadingMore: boolean
  /** More history exists than is loaded. */
  more: boolean
  /** Why the last request failed, in words; null when it did not. */
  error: string | null
  /** Entries that arrived after the person scrolled down; they wait until asked for. */
  waiting: ActivityRow[]
  loadMore: () => void
  retry: () => void
  /** Put the waiting entries at the top. */
  showWaiting: () => void
}

const FRESH_EVERY = 8000

const query = (kinds: readonly string[], before?: number) => {
  const q = new URLSearchParams({ limit: String(PAGE) })
  if (kinds.length) q.set('kinds', kinds.join(','))
  if (before) q.set('before', String(before))
  return `/api/activity?${q}`
}
const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')

/**
 * `atTop` says whether the person is reading the top of the list. While they
 * are, new entries join it; once they have scrolled down they wait, so the
 * list never moves under them.
 */
export function useActivity(kinds: readonly string[], atTop: () => boolean): ActivityList {
  const key = kinds.join(',')
  const [rows, setRows] = useState<ActivityRow[]>([])
  const [next, setNext] = useState(0)
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [waiting, setWaiting] = useState<ActivityRow[]>([])
  const [tries, setTries] = useState(0)
  const [loaded, setLoaded] = useState(false) // the first page for this filter has arrived without error
  // Set when the waiting entries are a whole page with more new ones before them: they replace the list instead of joining it.
  const gapNext = useRef<number | null>(null)

  // What the requests in flight must still agree with: the filter they were made for.
  const gen = useRef(0)
  const state = useRef({ rows, next, waiting, loadingMore, loaded })
  const atTopRef = useRef(atTop)
  const kindsRef = useRef(kinds)
  useEffect(() => {
    state.current = { rows, next, waiting, loadingMore, loaded }
    atTopRef.current = atTop
    kindsRef.current = kinds
  })

  // A new filter starts the list over, at once, before anything is drawn for it.
  const [seen, setSeen] = useState(key)
  if (seen !== key) {
    setSeen(key)
    setRows([])
    setWaiting([])
    setNext(0)
    setError(null)
    setLoadingMore(false)
    setLoading(true)
    setLoaded(false)
  }

  // The first page, for this filter, and again when a retry asks.
  useEffect(() => {
    const mine = ++gen.current
    api<Page>(query(kinds)).then(
      (p) => {
        if (mine !== gen.current) return
        setRows(p?.items ?? [])
        setNext(p?.next ?? 0)
        setLoading(false)
        setLoaded(true)
        gapNext.current = null
      },
      (e: unknown) => {
        if (mine !== gen.current) return
        setError(why(e))
        setLoading(false)
      },
    )
    // key stands for kinds
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tries])

  // The newest entries, fetched again while the tab is showing.
  useEffect(() => {
    const mine = gen.current
    const poll = () => {
      const s = state.current
      if (document.visibilityState === 'hidden' || s.loadingMore || !s.loaded) return
      // Nothing held yet (an empty log, or a filter with no rows so far) means everything that arrives is new.
      const top = Math.max(s.rows[0]?.id ?? 0, s.waiting[0]?.id ?? 0)
      api<Page>(query(kinds)).then(
        (p) => {
          if (mine !== gen.current) return
          const fresh = newerThan(p.items ?? [], top)
          if (!fresh.length) return
          const full = fresh.length === PAGE // the gap may be wider than one page
          if (atTopRef.current()) {
            if (full) {
              setRows(fresh)
              setNext(p.next)
              setWaiting([])
              gapNext.current = null
            } else setRows((r) => mergeRows(fresh, r))
          } else {
            // Scrolled down: the list must not move under the person. Everything waits for the "N new" bar.
            if (full) gapNext.current = p.next
            setWaiting((w) => mergeRows(fresh, w))
          }
        },
        () => {}, // a missed poll is not worth a message; the next one tries again
      )
    }
    const id = setInterval(poll, FRESH_EVERY)
    document.addEventListener('visibilitychange', poll)
    return () => {
      clearInterval(id)
      document.removeEventListener('visibilitychange', poll)
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tries])

  const loadMore = useCallback(() => {
    const s = state.current
    if (!s.next || s.loadingMore) return
    const mine = gen.current
    state.current = { ...s, loadingMore: true }
    setLoadingMore(true)
    setError(null)
    api<Page>(query(kindsRef.current, s.next)).then(
      (p) => {
        if (mine !== gen.current) return
        setRows((r) => mergeRows(r, p.items ?? []))
        setNext(p.next)
        setLoadingMore(false)
      },
      (e: unknown) => {
        if (mine !== gen.current) return
        setError(why(e))
        setLoadingMore(false)
      },
    )
  }, [])

  const retry = useCallback(() => {
    if (state.current.rows.length) loadMore()
    else {
      setError(null)
      setLoading(true)
      setLoaded(false)
      setTries((n) => n + 1)
    }
  }, [loadMore])

  const showWaiting = useCallback(() => {
    const w = state.current.waiting
    if (gapNext.current !== null && w.length) {
      // They are newer than a whole page; what was loaded before no longer joins on to them. Rows a
      // later poll already put on top are newer still, so they stay.
      const top = w[0].id
      setRows((r) => mergeRows(r.filter((x) => x.id > top), w))
      setNext(gapNext.current)
      gapNext.current = null
    } else setRows((r) => mergeRows(w, r))
    setWaiting([])
  }, [])

  return { rows, loading, loadingMore, more: next > 0, error, waiting, loadMore, retry, showWaiting }
}
