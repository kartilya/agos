// Agos as an installed app, and as the thing that opens magnet links.
//
// Both are the browser's to offer. A browser that can install this page says
// so with a `beforeinstallprompt` event (or has `navigator.install`); the row
// in Settings shows only then. A magnet link clicked anywhere opens
// `/add?magnet=…` here once the person has agreed in the browser's own prompt,
// and that address only fills the Add torrents dialog: nothing is added until
// they press Add.
import { useSyncExternalStore } from 'react'
import { base } from './base'
import { parseLinks } from './upload'

interface PromptEvent extends Event {
  prompt(): Promise<unknown>
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed' }>
}
type InstallNavigator = Navigator & { install?: () => Promise<unknown>; standalone?: boolean }

let deferred: PromptEvent | null = null
let installed = false
const listeners = new Set<() => void>()
const notify = () => listeners.forEach((fn) => fn())

/** Start listening for the browser's offer. Called once, before the app renders. */
export function watchInstall(): void {
  window.addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault() // the offer waits for the button in Settings
    deferred = e as PromptEvent
    notify()
  })
  window.addEventListener('appinstalled', () => {
    deferred = null
    installed = true
    notify()
  })
}

const hasInstall = () => typeof (navigator as InstallNavigator).install === 'function'
/** True in the installed app's own window. */
export const standalone = () => !!window.matchMedia?.('(display-mode: standalone)').matches || (navigator as InstallNavigator).standalone === true

/** Whether this browser can install Agos right now. */
export function canInstall(): boolean {
  return !installed && !standalone() && (hasInstall() || deferred !== null)
}

export function useCanInstall(): boolean {
  return useSyncExternalStore((fn) => {
    listeners.add(fn)
    return () => listeners.delete(fn)
  }, canInstall)
}

export type InstallOutcome = 'installed' | 'cancelled' | 'failed'

/** Ask the browser to install Agos. Call it straight from the click: the browser wants the gesture. */
export async function install(): Promise<InstallOutcome> {
  try {
    if (hasInstall()) {
      await (navigator as InstallNavigator).install!()
      installed = true
      notify()
      return 'installed'
    }
    if (!deferred) return 'failed'
    const offer = deferred
    deferred = null // an offer can be used once
    await offer.prompt()
    const { outcome } = await offer.userChoice
    if (outcome === 'accepted') installed = true
    notify()
    return outcome === 'accepted' ? 'installed' : 'cancelled'
  } catch (e) {
    notify()
    return (e as Error)?.name === 'AbortError' ? 'cancelled' : 'failed'
  }
}

/** Whether this browser lets a page offer to open magnet links. */
export const canHandleMagnets = () => window.isSecureContext !== false && typeof navigator.registerProtocolHandler === 'function'

/** Ask the browser to open magnet links here. It shows its own prompt; the page never learns the answer. */
export function handleMagnets(): boolean {
  try {
    navigator.registerProtocolHandler('magnet', `${location.origin}${base()}/add?magnet=%s`)
    return true
  } catch {
    return false
  }
}

/** The magnet link in the query of `/add?magnet=…`, or null when it carries none. Only a single magnet is taken. */
export function magnetFrom(search: string): string | null {
  const v = new URLSearchParams(search).get('magnet')?.trim() ?? ''
  return /^magnet:\?/i.test(v) && parseLinks(v).links.length === 1 ? v : null
}

const KEEP = 'agos.add.link'

/** Signed out on `/add`: keep the address so signing in can go on to it. */
export function keepAddLink(path: string, search: string): void {
  if (path !== '/add') return
  try {
    sessionStorage.setItem(KEEP, search ? `/add?${search.replace(/^\?/, '')}` : '/add')
  } catch {
    // storage blocked: signing in lands on Home
  }
}

/** The kept `/add` address, once. */
export function takeAddLink(): string | null {
  try {
    const v = sessionStorage.getItem(KEEP)
    sessionStorage.removeItem(KEEP)
    return v && v.startsWith('/add') ? v : null
  } catch {
    return null
  }
}
