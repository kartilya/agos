import { useState } from 'react'

export type Layout = 'table' | 'cards'
export const LAYOUT_KEY = 'agos-layout'

function initial(): Layout {
  try {
    const v = localStorage.getItem(LAYOUT_KEY)
    if (v === 'table' || v === 'cards') return v
  } catch {
    // storage blocked: fall through to the default
  }
  // No choice yet: cards on a phone, a table elsewhere.
  return window.matchMedia?.('(max-width: 700px)').matches ? 'cards' : 'table'
}

/** Table or cards, remembered in localStorage. */
export function useLayout(): [Layout, (l: Layout) => void] {
  const [layout, set] = useState<Layout>(initial)
  return [
    layout,
    (l) => {
      set(l)
      try {
        localStorage.setItem(LAYOUT_KEY, l)
      } catch {
        // the choice lasts until reload
      }
    },
  ]
}
