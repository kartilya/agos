// A list whose rows are placed by @tanstack/react-virtual against the page's
// own scroll, so the header and toolbar scroll away as they would in any page.
import { useVirtualizer, useWindowVirtualizer } from '@tanstack/react-virtual'
import { useLayoutEffect, useState, type RefObject } from 'react'

/** The document offset of the element: where the virtual rows start. */
export function useTop(ref: RefObject<HTMLElement | null>): number {
  const [top, setTop] = useState(0)
  // Runs after every render, so a toolbar that wraps to two lines moves it;
  // it sets state only when the offset really changed, so it settles at once.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const t = Math.round(el.getBoundingClientRect().top + window.scrollY)
    if (t !== top) setTop(t)
  })
  return top
}

export function useWindowList(opts: { count: number; rowHeight: number; top: number; overscan?: number; padStart?: number; padEnd?: number }) {
  return useWindowVirtualizer({
    count: opts.count,
    estimateSize: () => opts.rowHeight,
    overscan: opts.overscan ?? 6,
    scrollMargin: opts.top,
    scrollPaddingStart: opts.padStart ?? 0,
    scrollPaddingEnd: opts.padEnd ?? 0,
  })
}

/** What the page needs from a list to move through it by keyboard. */
export interface ListApi {
  scrollToIndex: (i: number) => void
  /** Items in one row: 1 in a table. */
  cols: number
}

/** The same for a list that scrolls inside its own box (a dialog's results), so the page's scroll is not involved. */
export function useBoxList(opts: { count: number; rowHeight: number; box: RefObject<HTMLElement | null>; overscan?: number; keyOf?: (i: number) => string | number }) {
  // The virtualizer's functions are read in the same render that makes them, never memoized by the caller.
  // eslint-disable-next-line react-hooks/incompatible-library
  return useVirtualizer({
    count: opts.count,
    estimateSize: () => opts.rowHeight,
    overscan: opts.overscan ?? 8,
    getScrollElement: () => opts.box.current,
    getItemKey: opts.keyOf,
  })
}
