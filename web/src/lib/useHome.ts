// What Home reads from the server: /api/home (disks, the week) and today's
// activity. Both are kept when a later refresh fails, so a blip does not blank
// the screen; they refresh every half minute, when the tab comes back, and when
// the list of things waiting for the person changes.
import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from './api'
import { TODAY_KINDS, todayEntries, type DayEntry, type HomeBody } from './home'
import { useLiveValue } from './live'
import type { ActivityRow, AttentionItem } from './types'

export type Fetched<T> = { state: 'loading' } | { state: 'failed' } | { state: 'ready'; data: T }

const EVERY = 30_000
const PAGE = 200
/** At most this many pages (1,000 rows) of today's activity. */
const MAX_PAGES = 5

/** Today's rows, newest first, and whether more exist than the pages read. */
export interface TodayRows {
  entries: DayEntry[]
  capped: boolean
}

async function loadToday(from: number): Promise<TodayRows> {
  const rows: ActivityRow[] = []
  let before = 0
  let capped = false
  for (let page = 0; page < MAX_PAGES; page++) {
    const q = new URLSearchParams({ limit: String(PAGE), kinds: TODAY_KINDS.join(',') })
    if (before) q.set('before', String(before))
    const res = await api<{ items: ActivityRow[] | null; next: number }>(`/api/activity?${q}`)
    const items = res.items ?? []
    rows.push(...items)
    if (!res.next || !items.length || items[items.length - 1].at < from) break
    before = res.next
    capped = page === MAX_PAGES - 1
  }
  return { entries: todayEntries(rows, new Date(from * 1000)), capped }
}

function useFetched<T>(load: () => Promise<T>, key: string): [Fetched<T>, () => void] {
  const [value, setValue] = useState<Fetched<T>>({ state: 'loading' })
  const [tries, setTries] = useState(0)
  const loadRef = useRef(load)
  useEffect(() => {
    loadRef.current = load
  })
  useEffect(() => {
    let current = true
    const read = () =>
      loadRef.current().then(
        (data) => current && setValue({ state: 'ready', data }),
        () => current && setValue((v) => (v.state === 'ready' ? v : { state: 'failed' })),
      )
    void read()
    const id = setInterval(read, EVERY)
    const again = () => {
      if (document.visibilityState !== 'hidden') void read()
    }
    document.addEventListener('visibilitychange', again)
    window.addEventListener('online', again)
    return () => {
      current = false
      clearInterval(id)
      document.removeEventListener('visibilitychange', again)
      window.removeEventListener('online', again)
    }
  }, [key, tries])
  const retry = useCallback(() => {
    setValue((v) => (v.state === 'failed' ? { state: 'loading' } : v))
    setTries((n) => n + 1)
  }, [])
  return [value, retry]
}

/** This browser's time zone as the server reads it, such as "America/Los_Angeles". */
export const timeZone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone ?? ''

/** The server always sends every field; a reply that lacks one is read as empty rather than crashing the screen. */
const loadHome = async (since: number): Promise<HomeBody> => {
  // tz: the week's days begin at this browser's midnight, not the server's.
  const b = await api<Partial<HomeBody> | null>(`/api/home?tz=${encodeURIComponent(timeZone())}&since=${since}`)
  return { attention: b?.attention ?? null, disks: b?.disks ?? null, today: b?.today ?? { added: 0, finished: 0 }, week: b?.week ?? null, arriving: b?.arriving ?? null }
}

const keys = new WeakMap<AttentionItem[], string>()
/** A string that changes when the waiting list does; computed once per list, however many screens ask. */
function attentionKey(list: AttentionItem[]): string {
  let k = keys.get(list)
  if (k === undefined) {
    k = list.map((a) => `${a.kind}:${a.hash}`).join(',')
    keys.set(list, k)
  }
  return k
}

/**
 * The server's answer for the home screen, and a way to ask again. `since` is
 * the browser's local midnight (unix seconds): the server counts today's
 * torrents exactly from it.
 */
export function useHomeBody(since: number): [Fetched<HomeBody>, () => void] {
  const key = useLiveValue((l) => attentionKey(l.attention)) + '@' + since
  return useFetched(() => loadHome(since), key)
}

/** Today's activity since `since`, the latest rows only. */
export function useToday(since: number): [Fetched<TodayRows>, () => void] {
  const key = useLiveValue((l) => attentionKey(l.attention)) + '@' + since
  return useFetched(() => loadToday(since), key)
}

/** The time, ticking once a minute, on the minute. */
export function useMinute(): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const tick = () => {
      setNow(new Date())
      timer = setTimeout(tick, 60_000 - (Date.now() % 60_000) + 50)
    }
    timer = setTimeout(tick, 60_000 - (Date.now() % 60_000) + 50)
    return () => clearTimeout(timer)
  }, [])
  return now
}
