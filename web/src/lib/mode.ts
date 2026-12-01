// Light or dark. public/theme.js sets data-mode on <html> before first paint
// (stored choice, else the system's); this module reads it, changes it, and
// follows the system while the person has not chosen.
import { useSyncExternalStore } from 'react'

export type Mode = 'light' | 'dark'
export const MODE_KEY = 'agos-mode'

const listeners = new Set<() => void>()
const notify = () => listeners.forEach((fn) => fn())

function stored(): Mode | null {
  try {
    const v = localStorage.getItem(MODE_KEY)
    return v === 'light' || v === 'dark' ? v : null
  } catch {
    return null
  }
}

function system(): Mode {
  return window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'
}

export function getMode(): Mode {
  const v = document.documentElement.getAttribute('data-mode')
  return v === 'dark' || v === 'light' ? v : (stored() ?? system())
}

/** The page colour of each mode, as index.html and the manifest give it (--bg in tokens.css). */
const PAGE: Record<Mode, string> = { light: '#e8ebed', dark: '#0a0b0e' }

function apply(m: Mode): void {
  document.documentElement.setAttribute('data-mode', m)
  // The browser's own bars follow the mode in use, which may not be the system's.
  document.querySelectorAll('meta[name="theme-color"]').forEach((el) => el.setAttribute('content', PAGE[m]))
  notify()
}

/** Sets the mode from storage or the system, and follows the system until the person chooses. */
export function initMode(): () => void {
  apply(stored() ?? system())
  const mq = window.matchMedia?.('(prefers-color-scheme: dark)')
  const follow = () => {
    if (!stored()) apply(system())
  }
  mq?.addEventListener('change', follow)
  return () => mq?.removeEventListener('change', follow)
}

export function setMode(m: Mode): void {
  try {
    localStorage.setItem(MODE_KEY, m)
  } catch {
    // storage blocked: the choice lasts until reload
  }
  apply(m)
}

export function useMode(): [Mode, () => void] {
  const mode = useSyncExternalStore(
    (fn) => {
      listeners.add(fn)
      return () => listeners.delete(fn)
    },
    getMode,
  )
  return [mode, () => setMode(mode === 'dark' ? 'light' : 'dark')]
}
