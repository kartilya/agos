import { cleanup } from '@testing-library/react'
import { afterEach } from 'vitest'

// jsdom has no matchMedia.
if (!window.matchMedia) {
  window.matchMedia = (query: string) =>
    ({
      matches: false, media: query, onchange: null,
      addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {},
      dispatchEvent: () => false,
    }) as MediaQueryList
}

// jsdom does not scroll; the virtual list asks the window to.
window.scrollTo = () => {}

// jsdom has no modal <dialog>. This stand-in does what a browser does for the
// parts the tests rely on: showModal opens it, Escape and close() close it and
// fire "close", and focus goes back to the control that was focused before.
const returnTo = new WeakMap<HTMLDialogElement, Element | null>()
if (!HTMLDialogElement.prototype.showModal) {
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    returnTo.set(this, document.activeElement)
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function (this: HTMLDialogElement, value?: string) {
    if (!this.hasAttribute('open')) return
    this.removeAttribute('open')
    if (value !== undefined) this.returnValue = value
    this.dispatchEvent(new Event('close'))
    const back = returnTo.get(this)
    if (back instanceof HTMLElement && back.isConnected) back.focus()
  }
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return
    const dlg = [...document.querySelectorAll('dialog[open]')].pop() as HTMLDialogElement | undefined
    if (!dlg || e.defaultPrevented) return
    // A browser asks first: the page may cancel the cancel.
    const ask = new Event('cancel', { cancelable: true })
    dlg.dispatchEvent(ask)
    if (!ask.defaultPrevented) dlg.close()
  })
}

afterEach(() => {
  cleanup()
  document.documentElement.removeAttribute('data-mode')
  try {
    localStorage.clear()
    sessionStorage.clear()
  } catch {
    // ignore
  }
})
