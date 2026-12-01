import { useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState, type FocusEvent, type KeyboardEvent, type MouseEvent, type PointerEvent } from 'react'
import { useLocation } from 'wouter'
import { Icon } from '../app/icons'
import { BulkBar, type BulkChoice } from '../components/BulkBar'
import { ColumnChooser } from '../components/ColumnChooser'
import { LabelPicker } from '../components/LabelPicker'
import { ListSkeleton } from '../components/ListSkeleton'
import { MoveDialog } from '../components/MoveDialog'
import { RemoveDialog } from '../components/RemoveDialog'
import { RemovalRow } from '../components/RemovalRow'
import { canRowMenu, RowMenu, type RowMenuItem } from '../components/RowMenu'
import { RuleDialog } from '../components/RuleDialog'
import { startRemoval } from '../lib/removal'
import { SaveViewForm } from '../components/SaveViewDialog'
import { useToast } from '../components/Toasts'
import { TorrentCards } from '../components/TorrentCards'
import { TorrentTable } from '../components/TorrentTable'
import { startOfDay } from '../lib/home'
import { FILTERS, filterAndSort, firstDir, labelTotals, matchesFilter, trackerTotals, SORT_LABELS, type Filter, type Sort, type SortKey } from '../lib/filter'
import { bytes } from '../lib/format'
import { describeSentence, EMPTY as EMPTY_SENTENCE, listSaved, type Saved, type Sentence, type SentenceState } from '../lib/saved'
import type { SentenceValue } from '../components/SentenceEditor'
import { shownColumns, useColumns } from '../lib/columns'
import { useClient } from '../lib/client'
import { useLayout } from '../lib/layout'
import { useLive, useTorrents } from '../lib/live'
import { chooseSeg, goTo, listFocusDone, listFocusWanted } from '../lib/transition'
import { useTorrentActions } from '../lib/useTorrentActions'
import type { Torrent } from '../lib/types'
import { DEFAULT_VIEW, keepView, recallView, type TorrentsView } from '../lib/view'
import type { ListApi } from '../lib/windowList'

const EMPTY: readonly never[] = []

/** Home links here with ?filter=arriving. */
/** The menu value for "Any label" and "Any tracker". Real ones are stored as "=name", so none can collide with it. */
const ANY_LABEL = '*'

function filterFromUrl(search: string): Filter {
  const f = new URLSearchParams(search).get('filter')
  return FILTERS.some((x) => x.id === f) ? (f as Filter) : 'all'
}

function savedFromUrl(search: string): number | null {
  const n = Number(new URLSearchParams(search).get('saved'))
  return Number.isInteger(n) && n > 0 ? n : null
}

const DIR_WORDS: Record<SortKey, [asc: string, desc: string]> = {
  name: ['A to Z', 'Z to A'], label: ['A to Z', 'Z to A'], status: ['problems first', 'stopped first'],
  progress: ['least done first', 'most done first'], size: ['smallest first', 'largest first'],
  ratio: ['lowest first', 'highest first'], added: ['oldest first', 'newest first'],
  down: ['slowest first', 'fastest first'], up: ['slowest first', 'fastest first'], uploaded: ['least first', 'most first'],
  seeds: ['fewest first', 'most first'], peers: ['fewest first', 'most first'], finished: ['oldest first', 'newest first'],
  lastActive: ['longest idle first', 'most recent first'],
  tracker: ['A to Z', 'Z to A'], folder: ['A to Z', 'Z to A'],
}
const sortSentence = (s: Sort) => `${SORT_LABELS[s.key]}, ${DIR_WORDS[s.key][s.dir === 'asc' ? 0 : 1]}`

/** The rule's action with its count, for the button beside a saved rule's sentence. */
function ruleButton(action: string, n: number): string {
  const count = n.toLocaleString()
  if (action === 'stop') return `Stop ${count}`
  return action === 'removeData' ? `Remove ${count} and delete files` : `Remove ${count}`
}

/** What an empty state tab says when nothing else narrows the list. */
const EMPTY_STATE: Partial<Record<Filter, string>> = { arriving: 'Nothing is arriving', seeding: 'Nothing is seeding', stopped: 'Nothing is stopped' }

/** How long a finger rests on a row before the row is selected. */
const LONG_PRESS_MS = 500

export function Torrents() {
  const all = useTorrents()
  // Home's "Added today" card links here with ?added=today: only what was added since this morning, until the chip is closed.
  const [today, setToday] = useState(() => new URLSearchParams(window.location.search).get('added') === 'today')
  const torrents = useMemo(() => {
    if (!today) return all
    const from = startOfDay(new Date()).getTime() / 1000
    return all.filter((t) => t.added >= from)
  }, [all, today])
  const live = useLive()
  const toast = useToast()
  const [, navigate] = useLocation()

  // Where the page starts: what its address names (a link from Home), else what it showed last in this tab.
  const [start] = useState<TorrentsView>(() => {
    const search = window.location.search
    const p = new URLSearchParams(search)
    if (!p.has('filter') && !p.has('saved') && !p.has('added')) return recallView()
    const saved = savedFromUrl(search)
    return { ...DEFAULT_VIEW, saved, filter: saved === null ? filterFromUrl(search) : 'all' }
  })
  const [filter, setFilterState] = useState<Filter>(start.filter)
  // A saved filter and the state, label and search controls don't combine: choosing one clears the other.
  const [savedId, setSavedId] = useState<number | null>(start.saved)
  const [savedList, setSavedList] = useState<readonly Saved[]>(EMPTY)
  // The filter being written or edited in the page. While it is open the list shows what its sentence matches.
  const [draft, setDraft] = useState<null | { editing: Saved | null; initial: { name: string; value: SentenceValue }; sentence: Sentence; back: { filter: Filter; label: string | null; tracker: string | null; query: string } }>(null)
  const builder = useRef<HTMLElement>(null)
  const drafting = draft !== null
  useEffect(() => {
    if (!drafting) return
    builder.current?.scrollIntoView?.({ block: 'nearest' })
    builder.current?.querySelector<HTMLInputElement>('.sed-row input')?.focus({ preventScroll: true })
  }, [drafting])
  const saved = useMemo(() => savedList.find((s) => s.id === savedId) ?? null, [savedList, savedId])
  // Until the list answers, a ?saved= address can't be applied, so the rows wait rather than show the wrong ones.
  const [savedAsked, setSavedAsked] = useState(false)
  // The ?saved= id the page opened with. If the list doesn't hold it (deleted,
  // or the list failed to load), it is dropped with a word rather than
  // silently showing every torrent.
  const openedWith = useRef(savedId)
  useEffect(() => {
    let current = true
    const settle = (list: readonly Saved[]) => {
      if (!current) return
      setSavedList(list)
      setSavedAsked(true)
      const id = openedWith.current
      if (id !== null && !list.some((s) => s.id === id)) {
        setSavedId(null)
        toast({ tone: 'bad', text: 'That saved filter no longer exists.' })
      }
    }
    listSaved().then(
      (r) => settle(Array.isArray(r) ? r : EMPTY),
      () => settle(EMPTY),
    )
    return () => {
      current = false
    }
  }, [toast])
  /** null: any label. '': only torrents with no label. */
  const [labelFilter, setLabelState] = useState<string | null>(start.label)
  /** null: any tracker. '': only torrents with none. */
  const [trackerFilter, setTrackerState] = useState<string | null>(start.tracker)
  const [query, setQueryState] = useState(start.query)
  // Typing updates the box at once; the list follows when React has a moment,
  // so a keystroke is never held up by sorting 6,000 rows.
  const deferredQuery = useDeferredValue(query)
  const [sort, setSort] = useState<Sort>(start.sort)
  // Keep the view for the way back from a torrent. Not while a filter is being written: its controls are parked then.
  useEffect(() => {
    if (!draft) keepView({ filter, label: labelFilter, tracker: trackerFilter, query, sort, saved: savedId })
  }, [filter, labelFilter, trackerFilter, query, sort, savedId, draft])
  const [layout, setLayout] = useLayout()
  const [chosenColumns, setChosenColumns] = useColumns()
  const columns = useMemo(() => shownColumns(chosenColumns), [chosenColumns])
  const [sel, setSel] = useState<ReadonlySet<string>>(new Set())
  // The torrents a dialog is about are fixed when it opens, so what the person confirms is what is sent.
  const [dialog, setDialog] = useState<null | { kind: 'label' | 'move' | 'remove'; torrents: readonly Torrent[]; skipped: number }>(null)
  const [activeHash, setActive] = useState<string | null>(null)

  // The saved filter being looked at is a rule with matches waiting: its card's action is offered here too.
  const ruleItem = useMemo(() => (saved && !draft ? live.attention.find((a) => a.kind === 'rule' && a.rule?.id === saved.id) : undefined), [live.attention, saved, draft])
  const [ruleOpen, setRuleOpen] = useState(false)
  const needs = useMemo(() => new Set(live.attention.filter((a) => a.hash).map((a) => a.hash)), [live.attention])
  const items = useMemo(
    () => filterAndSort(torrents, { filter, query: deferredQuery, needs, sort, label: labelFilter, tracker: trackerFilter, sentence: draft ? draft.sentence : saved?.sentence }),
    [torrents, filter, deferredQuery, needs, sort, labelFilter, trackerFilter, saved, draft],
  )
  // The label menu counts within the chosen state, so "Seeding" then "TV" says how many that leaves.
  const inState = useMemo(() => (filter === 'all' ? torrents : torrents.filter((t) => matchesFilter(t, filter, needs))), [torrents, filter, needs])
  const labelRows = useMemo(() => {
    const rows = labelTotals(inState)
    if (labelFilter !== null && !rows.some((r) => r.label === labelFilter)) rows.push({ label: labelFilter, count: 0, size: 0 })
    return rows
  }, [inState, labelFilter])
  // The tracker menu counts the same way. It is offered once the torrents are
  // on more than one tracker; with one, there is nothing to choose between.
  const trackerRows = useMemo(() => {
    const rows = trackerTotals(inState)
    if (trackerFilter !== null && !rows.some((r) => r.tracker === trackerFilter)) rows.push({ tracker: trackerFilter, count: 0, size: 0 })
    return rows
  }, [inState, trackerFilter])
  const manyTrackers = useMemo(() => new Set(torrents.map((t) => t.tracker ?? '')).size > 1, [torrents])
  const index = useMemo(() => new Map(items.map((t, i) => [t.hash, i])), [items])

  // Only what is in the current view counts as selected, so nothing out of
  // sight is ever removed, and a torrent that went away drops out.
  const chosen = useMemo(() => (sel.size ? items.filter((t) => sel.has(t.hash)) : EMPTY), [items, sel])
  const selected = useMemo(() => new Set(chosen.map((t) => t.hash)), [chosen])
  // Forget what is stored but not in view, so it cannot reappear and make the count jump.
  if (sel.size > selected.size) setSel(selected)

  const { can } = useClient()
  const { busy, simple, label, remove: removeTorrents, move: moveTorrents } = useTorrentActions()

  const anchor = useRef<string | null>(null)
  const base = useRef<ReadonlySet<string>>(new Set())
  const focusRequest = useRef<string | null>(null)
  const listApi = useRef<ListApi | null>(null)
  const search = useRef<HTMLInputElement>(null)
  const allBox = useRef<HTMLInputElement>(null)

  /** After a selection is cleared from the bar or a dialog, focus goes to the list (or the search box if it is empty), not to the page. */
  const refocus = useRef(false)
  function clearSelection(andFocus = false) {
    setSel(new Set())
    anchor.current = null
    base.current = new Set()
    if (andFocus) refocus.current = true
  }
  function openDraft(editing: Saved | null) {
    const initial = editing
      ? { name: editing.name, value: { sentence: editing.sentence, action: editing.action } }
      : { name: '', value: { sentence: { ...EMPTY_SENTENCE, label: labelFilter, state: viewState(), name: query.trim() }, action: '' as const } }
    setDraft({ editing, initial, sentence: initial.value.sentence, back: { filter, label: labelFilter, tracker: trackerFilter, query } })
    // The sentence now says what the state, label and search controls said.
    setFilterState('all')
    setLabelState(null)
    setTrackerState(null)
    setQueryState('')
    clearSelection()
  }
  function cancelDraft() {
    if (!draft) return
    setFilterState(draft.back.filter)
    setLabelState(draft.back.label)
    setTrackerState(draft.back.tracker)
    setQueryState(draft.back.query)
    setDraft(null)
    clearSelection()
  }
  function chooseSaved(id: number | null) {
    setDraft(null)
    setSavedId(id)
    if (id !== null) {
      setFilterState('all')
      setLabelState(null)
      setTrackerState(null)
      setQueryState('')
    }
    clearSelection()
  }
  function setFilter(f: Filter) {
    setDraft(null)
    setSavedId(null)
    setFilterState(f)
    clearSelection()
  }
  function setLabelFilter(l: string | null) {
    setDraft(null)
    setSavedId(null)
    setLabelState(l)
    clearSelection()
  }
  function setTrackerFilter(tr: string | null) {
    setDraft(null)
    setSavedId(null)
    setTrackerState(tr)
    clearSelection()
  }
  function setQuery(q: string) {
    setDraft(null)
    setSavedId(null)
    setQueryState(q)
    clearSelection()
  }

  function toggle(hash: string) {
    const next = new Set(selected)
    if (!next.delete(hash)) next.add(hash)
    setSel(next)
    anchor.current = hash
    base.current = next
  }
  /** Everything from the last-chosen row to this one, added to what was chosen before it. */
  function rangeTo(hash: string) {
    const j = index.get(hash)
    if (j === undefined) return
    if (anchor.current === null || !index.has(anchor.current)) {
      anchor.current = hash
      base.current = selected
    }
    const i = index.get(anchor.current)!
    const next = new Set(base.current)
    for (let k = Math.min(i, j); k <= Math.max(i, j); k++) next.add(items[k].hash)
    setSel(next)
  }
  function selectAll() {
    setSel(new Set(items.map((t) => t.hash)))
    anchor.current = null
  }

  const onSort = (key: SortKey) => setSort((s) => (s.key === key ? { key, dir: s.dir === 'asc' ? 'desc' : 'asc' } : { key, dir: firstDir(key) }))

  // --- pointer and keyboard on the rows, read once at the list ---
  const onClick = (e: MouseEvent<HTMLElement>) => {
    const el = e.target as HTMLElement
    const row = el.closest<HTMLElement>('[data-hash]')
    if (!row) return
    const hash = row.dataset.hash!
    setActive(hash)
    if (el.closest('.c-tick, .tickbox')) {
      if (e.shiftKey) rangeTo(hash)
      else toggle(hash)
      return
    }
    const link = el.closest('a')
    if (link) {
      // The name is a real link (middle-click, copy address) but the list does the going, so the tile can morph.
      if (e.button !== 0 || e.shiftKey || e.metaKey || e.ctrlKey || e.altKey) return
      e.preventDefault()
      goTo(navigate, `/torrents/${hash}`, row.querySelector<HTMLElement>('.art, .av'))
      return
    }
    if (el.closest('button, input, label')) return
    if (e.shiftKey) rangeTo(hash)
    else if (e.metaKey || e.ctrlKey) toggle(hash)
    else goTo(navigate, `/torrents/${hash}`, row.querySelector<HTMLElement>('.art, .av'))
  }
  const onFocus = (e: FocusEvent<HTMLElement>) => {
    const hash = (e.target as HTMLElement).closest<HTMLElement>('[data-hash]')?.dataset.hash
    if (hash) setActive(hash)
  }
  const onKeyDown = (e: KeyboardEvent<HTMLElement>) => {
    const row = (e.target as HTMLElement).closest<HTMLElement>('[data-hash]')
    if (!row || e.target !== row) return // keys inside a control belong to the control
    const hash = row.dataset.hash!
    const at = index.get(hash)
    if (at === undefined) return
    const cols = listApi.current?.cols ?? 1
    let to: number | null = null
    switch (e.key) {
      case 'ArrowDown': to = at + cols; break
      case 'ArrowUp': to = at - cols; break
      case 'ArrowRight': if (cols > 1) to = at + 1; break
      case 'ArrowLeft': if (cols > 1) to = at - 1; break
      case 'PageDown': to = at + 10 * cols; break
      case 'PageUp': to = at - 10 * cols; break
      case 'Home': to = 0; break
      case 'End': to = items.length - 1; break
      case 'Enter':
        e.preventDefault()
        goTo(navigate, `/torrents/${hash}`, row.querySelector<HTMLElement>('.art, .av'))
        return
      case ' ':
        e.preventDefault()
        if (e.shiftKey) rangeTo(hash)
        else toggle(hash)
        return
      case 'a':
      case 'A':
        if (e.metaKey || e.ctrlKey) {
          e.preventDefault()
          selectAll()
        }
        return
      case 'Escape':
        if (selected.size) clearSelection()
        return
      default:
        return
    }
    e.preventDefault()
    if (to === null) return
    to = Math.max(0, Math.min(items.length - 1, to))
    const next = items[to].hash
    if (e.shiftKey) {
      if (anchor.current === null || !index.has(anchor.current)) {
        anchor.current = hash
        base.current = selected
      }
      rangeTo(next)
    }
    setActive(next)
    focusRequest.current = next
    listApi.current?.scrollToIndex(to)
    setTimeout(() => (focusRequest.current = null), 600) // never steal focus later
  }

  // "/" jumps to search, unless the person is typing somewhere.
  useEffect(() => {
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey) return
      const t = e.target as HTMLElement | null
      if (t && (t.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName))) return
      if (document.querySelector('dialog[open]')) return
      e.preventDefault()
      search.current?.focus()
    }
    document.addEventListener('keydown', onKey)
    return () => document.removeEventListener('keydown', onKey)
  }, [])

  // Coming back from one torrent: focus the list's tab stop as soon as its rows are drawn (they come a moment
  // after the page does), unless the person has already put focus somewhere of their own.
  useEffect(() => {
    if (!listFocusWanted()) return
    const root = document.querySelector('.torrents')
    if (!root) return
    const tryFocus = () => {
      const a = document.activeElement
      if (a && a !== document.body && a.id !== 'main') return true // the person went elsewhere
      const stop = root.querySelector<HTMLElement>('[data-hash][tabindex="0"]')
      if (!stop) return false
      stop.focus()
      return true
    }
    const finish = () => {
      observer.disconnect()
      clearTimeout(timer)
      listFocusDone()
    }
    const observer = new MutationObserver(() => tryFocus() && finish())
    const timer = setTimeout(finish, 3000)
    if (tryFocus()) finish()
    else observer.observe(root, { childList: true, subtree: true, attributes: true, attributeFilter: ['tabindex'] })
    return () => {
      observer.disconnect()
      clearTimeout(timer)
    }
  }, [])

  useLayoutEffect(() => {
    if (refocus.current && selected.size === 0) {
      refocus.current = false
      const stop = document.querySelector<HTMLElement>('.torrents [data-hash][tabindex="0"]')
      ;(stop ?? search.current)?.focus()
    }
    if (allBox.current) allBox.current.indeterminate = selected.size > 0 && selected.size < items.length
  })

  // --- actions ---
  async function choose(c: BulkChoice) {
    // A torrent that is being moved can't take an action; the server would refuse the whole request, so leave it out and say so.
    const group = chosen.filter((t) => t.status !== 'moving')
    const skipped = chosen.length - group.length
    if (!group.length) {
      toast({ tone: 'bad', text: `Nothing was sent. ${chosen.length === 1 ? 'The selected torrent is' : `All ${chosen.length.toLocaleString()} selected torrents are`} being moved.` })
      return
    }
    if (c === 'label' || c === 'move' || c === 'remove') return setDialog({ kind: c, torrents: group, skipped })
    await simple(c, group, skipped)
  }

  async function remove(withData: boolean, group: readonly Torrent[], skipped: number) {
    clearSelection(true)
    await removeTorrents(withData, group, skipped)
  }

  // --- the menu on a row ---
  // A right-click, or the keyboard's menu key, selects the row (unless it is already part of a selection) and opens
  // the selection's actions at the pointer. By touch a long press selects the row, and the bar is the menu.
  const [menu, setMenu] = useState<null | { x: number; y: number; key: number }>(null)
  const pointer = useRef<{ type: string; at: number; rightDown: boolean; pending: { x: number; y: number } | null }>({ type: '', at: 0, rightDown: false, pending: null })
  const press = useRef<{ timer: ReturnType<typeof setTimeout>; x: number; y: number } | null>(null)
  /** The click that ends a long press is not a tap on the row. */
  const swallow = useRef(false)
  const menuKey = useRef(0)
  const endPress = () => {
    if (press.current) clearTimeout(press.current.timer)
    press.current = null
  }
  useEffect(() => endPress, [])
  const openMenu = (at: { x: number; y: number }) => setMenu({ ...at, key: ++menuKey.current })

  function selectAlso(hash: string, alone: boolean) {
    setActive(hash)
    if (selected.has(hash)) return
    const next = alone ? new Set([hash]) : new Set(selected).add(hash)
    setSel(next)
    anchor.current = hash
    base.current = next
  }
  const rowOf = (t: EventTarget) => (t as HTMLElement).closest<HTMLElement>('[data-hash]')
  const onRowPointerDown = (e: PointerEvent<HTMLElement>) => {
    const p = pointer.current
    p.type = e.pointerType
    p.at = e.timeStamp
    p.rightDown = e.pointerType === 'mouse' && (e.button === 2 || (e.button === 0 && e.ctrlKey))
    p.pending = null
    swallow.current = false
    endPress()
    const row = rowOf(e.target)
    if (e.pointerType !== 'touch' || !row || (e.target as HTMLElement).closest('.c-tick, .tickbox, button, input')) return
    const hash = row.dataset.hash!
    const timer = setTimeout(() => {
      press.current = null
      swallow.current = true
      selectAlso(hash, false)
    }, LONG_PRESS_MS)
    press.current = { timer, x: e.clientX, y: e.clientY }
  }
  const onRowPointerMove = (e: PointerEvent<HTMLElement>) => {
    const p = press.current
    if (p && Math.hypot(e.clientX - p.x, e.clientY - p.y) > 10) endPress() // a scroll, not a press
  }
  const onRowPointerUp = () => {
    endPress()
    const p = pointer.current
    p.rightDown = false
    if (p.pending) openMenu(p.pending)
    p.pending = null
  }
  const onRowContextMenu = (e: MouseEvent<HTMLElement>) => {
    const row = rowOf(e.target)
    if (!row || !canRowMenu()) return // elsewhere, and where the menu can't be shown, the browser's own
    e.preventDefault()
    const hash = row.dataset.hash!
    const p = pointer.current
    const byTouch = (e.nativeEvent as unknown as { pointerType?: string }).pointerType === 'touch' || (p.type === 'touch' && e.timeStamp - p.at < 3000)
    if (byTouch) {
      // Where a long press raises this event, it is the long press.
      endPress()
      swallow.current = true
      selectAlso(hash, false)
      return
    }
    selectAlso(hash, true)
    const r = row.getBoundingClientRect()
    const inside = e.clientX >= r.left && e.clientX <= r.right && e.clientY >= r.top && e.clientY <= r.bottom && (e.clientX !== 0 || e.clientY !== 0)
    // From the keyboard there is no pointer: the menu opens on the row.
    const at = inside ? { x: e.clientX, y: e.clientY } : { x: r.left + Math.min(48, r.width / 2), y: r.top + r.height / 2 }
    // While the button is still down the menu waits for it to come up: that release would dismiss it.
    if (p.rightDown) p.pending = at
    else openMenu(at)
  }
  const onRowClickCapture = (e: MouseEvent<HTMLElement>) => {
    if (!swallow.current) return
    swallow.current = false
    e.preventDefault()
    e.stopPropagation()
  }
  const menuItems = useMemo((): RowMenuItem[] => {
    const out: RowMenuItem[] = []
    // Start or Stop, whichever applies; both when the selection holds some of each (as the one-torrent screen decides it).
    const running = (t: Torrent) => t.active || t.status === 'downloading' || t.status === 'seeding' || t.status === 'checking'
    if (chosen.some((t) => !running(t))) out.push({ id: 'start', text: 'Start', icon: 'play' })
    if (chosen.some(running)) out.push({ id: 'stop', text: 'Stop', icon: 'stop' })
    out.push({ id: 'label', text: 'Label', icon: 'tag' }, ...(can.mover ? [{ id: 'move' as const, text: 'Move to…', icon: 'folder' as const }] : []), { id: 'recheck', text: 'Recheck', icon: 'refresh' })
    out.push({ id: 'remove', text: 'Remove', icon: 'trash', danger: true, rule: true })
    return out
  }, [chosen, can.mover])

  const loaded = live.loaded && (savedId === null || savedAsked)
  // One "select all" box, placed over the boxes it ticks: in the table's header row, or above the cards.
  const allInput = (
    <input
      ref={allBox}
      type="checkbox"
      className="tick"
      checked={items.length > 0 && selected.size === items.length}
      disabled={items.length === 0}
      onChange={(e) => (e.target.checked ? selectAll() : clearSelection())}
    />
  )
  const viewState = (): SentenceState => (filter === 'arriving' || filter === 'seeding' || filter === 'stopped' ? filter : 'any')
  const size = chosen.reduce((sum, t) => sum + t.size, 0)

  /** Where the rows are, for the moves that carry them to their new places. */
  const listBox = () => document.querySelector<HTMLElement>('.torrents')

  // A state tab with nothing in it, and nothing else narrowing the list, is not a search that failed.
  const plainEmpty = !query && !labelFilter && trackerFilter === null && !saved && !draft ? EMPTY_STATE[filter] : undefined
  return (
    <div
      className={`torrents ${selected.size ? 'has-bulk' : ''}`}
      onContextMenu={onRowContextMenu}
      onPointerDown={onRowPointerDown}
      onPointerMove={onRowPointerMove}
      onPointerUp={onRowPointerUp}
      onPointerCancel={endPress}
      onClickCapture={onRowClickCapture}
    >
      <div className="tools">
        <div className="seg" role="group" aria-label="Show">
          {FILTERS.map((f) => (
            <button key={f.id} type="button" aria-pressed={filter === f.id} onClick={(e) => chooseSeg(e.currentTarget, () => setFilter(f.id), ['seg'], listBox)}>
              {f.label}
            </button>
          ))}
        </div>
        {today && (
          <button type="button" className="chip chip-today" aria-pressed="true" aria-label="Added today. Show every day" onClick={() => setToday(false)}>
            Added today
            <Icon name="x" />
          </button>
        )}
        <span className="sortctl labelctl">
          <label>
            <span className="sr-only">Show label</span>
            <select value={labelFilter === null ? ANY_LABEL : `=${labelFilter}`} onChange={(e) => setLabelFilter(e.target.value === ANY_LABEL ? null : e.target.value.slice(1))}>
              <option value={ANY_LABEL}>Any label</option>
              {labelRows.map((r) => (
                <option key={r.label} value={`=${r.label}`}>
                  {r.label || 'No label'} · {r.count.toLocaleString()} · {bytes(r.size)}
                </option>
              ))}
            </select>
          </label>
        </span>
        {(manyTrackers || trackerFilter !== null) && (
          <span className="sortctl labelctl">
            <label>
              <span className="sr-only">Show tracker</span>
              <select value={trackerFilter === null ? ANY_LABEL : `=${trackerFilter}`} onChange={(e) => setTrackerFilter(e.target.value === ANY_LABEL ? null : e.target.value.slice(1))}>
                <option value={ANY_LABEL}>Any tracker</option>
                {trackerRows.map((r) => (
                  <option key={r.tracker} value={`=${r.tracker}`}>
                    {r.tracker || 'No tracker'} · {r.count.toLocaleString()} · {bytes(r.size)}
                  </option>
                ))}
              </select>
            </label>
          </span>
        )}
        {savedList.length > 0 && (
          <span className="sortctl savedctl">
            <label>
              <span className="sr-only">Saved filter</span>
              <select value={saved ? String(saved.id) : ''} onChange={(e) => chooseSaved(e.target.value === '' ? null : Number(e.target.value))}>
                <option value="">No saved filter</option>
                {savedList.map((s) => (
                  <option key={s.id} value={String(s.id)}>
                    {s.name}
                  </option>
                ))}
              </select>
            </label>
          </span>
        )}
        <div className="search">
          <Icon name="search" />
          <input
            ref={search}
            type="search"
            aria-label="Search torrents"
            placeholder="Search name or label"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Escape' && query) setQuery('')
            }}
            autoComplete="off"
            spellCheck={false}
          />
          <kbd aria-hidden="true">/</kbd>
        </div>
        {/* While a saved filter is applied, its Edit button below does this job. */}
        {!saved && !draft && (
          <button type="button" className="btn sm ghost" onClick={() => openDraft(null)}>
            New filter
          </button>
        )}
        <div className="r">
          {layout === 'table' && <ColumnChooser chosen={chosenColumns} onChange={setChosenColumns} />}
          <div className="seg" role="group" aria-label="Layout">
            <button type="button" aria-pressed={layout === 'table'} onClick={(e) => chooseSeg(e.currentTarget, () => setLayout('table'), ['layout'], listBox)}>
              <Icon name="list" />
              Table
            </button>
            <button type="button" aria-pressed={layout === 'cards'} onClick={(e) => chooseSeg(e.currentTarget, () => setLayout('cards'), ['layout'], listBox)}>
              <Icon name="grid" />
              Cards
            </button>
          </div>
        </div>
      </div>

      {draft && (
        <section ref={builder} className="builder" aria-labelledby="builder-title">
          <div className="builder-head">
            <h2 id="builder-title">{draft.editing ? 'Edit saved filter' : 'New filter'}</h2>
            <p className="builder-lede">The list below shows what it matches as you change it.</p>
          </div>
          <SaveViewForm
            key={draft.editing ? draft.editing.id : 'new'}
            torrents={torrents}
            editing={draft.editing}
            initial={draft.initial}
            onChange={(v) => {
              setDraft((d) => (d ? { ...d, sentence: v.sentence } : d))
              clearSelection()
            }}
            note={draft.editing?.action ? undefined : 'To make a filter stop or remove torrents, turn it into a rule in Settings.'}
            onSaved={(s) => {
              setSavedList((l) => (l.some((x) => x.id === s.id) ? l.map((x) => (x.id === s.id ? s : x)) : [...l, s]))
              chooseSaved(s.id)
              toast({ text: `Saved "${s.name}".` })
              void listSaved().then((r) => Array.isArray(r) && setSavedList(r), () => {})
            }}
            onDone={(didSave) => {
              if (!didSave) cancelDraft()
            }}
          />
        </section>
      )}

      {saved && !draft && (
        <p className="savedline">
          <span>{describeSentence(saved.sentence)}</span>
          {ruleItem?.rule && (
            <button type="button" className={`btn sm${ruleItem.rule.action === 'stop' ? '' : ' danger'}`} onClick={() => setRuleOpen(true)}>
              {ruleButton(ruleItem.rule.action, ruleItem.rule.count)}
            </button>
          )}
          <button type="button" className="btn sm ghost" onClick={() => openDraft(saved)}>
            Edit
          </button>
          <button type="button" className="btn sm ghost" onClick={() => chooseSaved(null)}>
            Clear
          </button>
        </p>
      )}

      {saved && !draft && <RemovalRow />}

      {ruleOpen && ruleItem?.rule && (
        <RuleDialog
          rule={ruleItem.rule}
          sentence={ruleItem.reason}
          onDone={({ count, skipped, ids, rule }) => {
            startRemoval(ids, rule.action === 'stop' ? 'stop' : 'remove')
            const verb = rule.action === 'stop' ? 'Stopping' : 'Removing'
            toast({ text: count === 0 ? 'Nothing matched any more.' : `${verb} ${count.toLocaleString()} ${count === 1 ? 'torrent' : 'torrents'}.${skipped > 0 ? ` ${skipped.toLocaleString()} skipped.` : ''}`, tone: 'ok' })
          }}
          onStale={(message) => toast({ text: message, tone: 'bad' })}
          onClose={() => setRuleOpen(false)}
        />
      )}

      <p className="sr-only" role="status">
        {loaded ? `${items.length.toLocaleString()} of ${torrents.length.toLocaleString()} torrents shown, ${sortSentence(sort)}` : ''}
      </p>

      {!loaded ? (
        <ListSkeleton layout={layout} />
      ) : items.length === 0 ? (
        <div className="empty card">
          <h2>{torrents.length === 0 ? 'No torrents yet' : plainEmpty ? plainEmpty : 'No torrents match'}</h2>
          <p className="hint">
            {torrents.length === 0
              ? 'Use Add torrents to start one.'
              : plainEmpty
                ? `All ${torrents.length.toLocaleString()} of your torrents are in another state.`
                : filter === 'needs' && !query
                  ? 'Nothing needs you right now.'
                  : 'Try another word or filter.'}
          </p>
          {torrents.length > 0 && (filter !== 'all' || query || saved) && (
            <button
              type="button"
              className="btn sm"
              onClick={() => {
                setFilter('all')
                setQuery('')
              }}
            >
              Show everything
            </button>
          )}
        </div>
      ) : layout === 'table' ? (
        <TorrentTable
          headTick={
            <label className="headtick">
              {allInput}
              <span className="sr-only">Select all</span>
            </label>
          }
          items={items} selected={selected} busy={busy} needs={needs} activeHash={activeHash} focusRef={focusRequest} apiRef={listApi}
          sort={sort} onSort={onSort} onClick={onClick} onKeyDown={onKeyDown} onFocus={onFocus} columns={columns}
        />
      ) : (
        <>
          {/* Cards have no header row, so "select all" and the sort menu sit in a row of their own above them. */}
          <div className="cardbar">
            <label className="selall">
              {allInput}
              Select all
            </label>
            <span className="sortctl">
              <label>
                <span className="sr-only">Sort by</span>
                <select value={sort.key} onChange={(e) => setSort({ key: e.target.value as SortKey, dir: firstDir(e.target.value as SortKey) })}>
                  {(Object.keys(SORT_LABELS) as SortKey[]).map((k) => (
                    <option key={k} value={k}>
                      {SORT_LABELS[k]}
                    </option>
                  ))}
                </select>
              </label>
              <button
                type="button"
                className="round flat"
                aria-label={`Sort order: ${DIR_WORDS[sort.key][sort.dir === 'asc' ? 0 : 1]}. Reverse it`}
                onClick={() => setSort({ key: sort.key, dir: sort.dir === 'asc' ? 'desc' : 'asc' })}
              >
                <Icon name={sort.dir === 'asc' ? 'arrowUp' : 'arrowDown'} />
              </button>
            </span>
          </div>
          <TorrentCards
          items={items} selected={selected} busy={busy} needs={needs} activeHash={activeHash} focusRef={focusRequest} apiRef={listApi}
          onClick={onClick} onKeyDown={onKeyDown} onFocus={onFocus}
        />
        </>
      )}

      {selected.size > 0 && (
        <BulkBar count={selected.size} total={items.length} size={size} onChoose={(c) => void choose(c)} onSelectAll={selectAll} onClear={() => clearSelection(true)} />
      )}

      {menu && chosen.length > 0 && (
        <RowMenu
          key={menu.key}
          x={menu.x}
          y={menu.y}
          label={chosen.length === 1 ? `Actions for ${chosen[0].name}` : `Actions for ${chosen.length.toLocaleString()} selected torrents`}
          heading={chosen.length > 1 ? `${chosen.length.toLocaleString()} selected` : undefined}
          items={menuItems}
          onChoose={(c) => void choose(c)}
          onClose={() => setMenu(null)}
        />
      )}

      {dialog?.kind === 'label' && (
        <LabelPicker count={dialog.torrents.length} all={torrents} onConfirm={(l) => void label(l, dialog.torrents, dialog.skipped)} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === 'move' && (
        <MoveDialog count={dialog.torrents.length} onConfirm={(d) => void moveTorrents(d, dialog.torrents, dialog.skipped)} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === 'remove' && (
        <RemoveDialog torrents={dialog.torrents} skipped={dialog.skipped} onConfirm={(w) => void remove(w, dialog.torrents, dialog.skipped)} onClose={() => setDialog(null)} />
      )}
    </div>
  )
}
