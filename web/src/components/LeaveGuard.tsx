// Asks before the person leaves a screen with edits they have not saved.
// Following a link inside the app, or closing the tab, is caught; the browser's
// own Back button is caught by leaving a duplicate history entry on top while
// edits are unsaved: Back then lands on the same address, and we ask first.
import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { useLocation } from 'wouter'
import { fromBase } from '../lib/base'
import { Modal, useClose } from './Modal'

const BACK = '\0back'
type Report = (id: string, dirty: boolean) => void
const Ctx = createContext<Report>(() => {})

/** Tell the guard whether this part of the screen has unsaved edits. */
export function useReportDirty(id: string, dirty: boolean): void {
  const report = useContext(Ctx)
  useEffect(() => {
    report(id, dirty)
    return () => report(id, false)
  }, [report, id, dirty])
}

export function LeaveGuard({ children }: { children: ReactNode }) {
  const dirty = useRef(new Set<string>())
  const [, navigate] = useLocation()
  const [asking, setAsking] = useState<string | null>(null) // a link's address, or BACK
  const armed = useRef(false) // our extra history entry is on top
  const pending = useRef(0) // traversals we started ourselves, whose popstate we must not take for the person's Back
  const clean = useRef<ReturnType<typeof setTimeout> | null>(null)
  const gone = useRef(false)

  const arm = () => {
    armed.current = true
    window.history.pushState(window.history.state, '', window.location.href)
  }
  const report = useCallback<Report>((id, d) => {
    if (d) {
      dirty.current.add(id)
      if (clean.current) {
        clearTimeout(clean.current) // clean and dirty again in one breath: nothing to undo
        clean.current = null
      }
      if (!armed.current && pending.current === 0) arm()
    } else {
      dirty.current.delete(id)
      if (!dirty.current.size && armed.current && !clean.current) {
        // Wait a tick: if this view is being torn down (signed out, a 401) the history must be left alone.
        clean.current = setTimeout(() => {
          clean.current = null
          if (gone.current || dirty.current.size || !armed.current) return
          armed.current = false
          pending.current++
          window.history.back() // take our entry off again
        }, 0)
      }
    }
  }, [])

  useEffect(() => {
    gone.current = false
    return () => {
      gone.current = true
      if (clean.current) clearTimeout(clean.current)
    }
  }, [])

  useEffect(() => {
    const click = (e: MouseEvent) => {
      if (!dirty.current.size || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
      const a = (e.target as Element | null)?.closest?.('a[href]')
      if (!a || a.getAttribute('target') === '_blank') return
      // The address in the page includes the base; the router adds it again.
      const href = fromBase(a.getAttribute('href') ?? '')
      if (href === null) return
      e.preventDefault()
      e.stopPropagation() // before the router's own handler sees it
      setAsking(href)
    }
    const pop = () => {
      if (pending.current > 0) {
        pending.current--
        // Edits came back while our own step was on its way: guard the page again.
        if (pending.current === 0 && dirty.current.size && !armed.current) arm()
        return
      }
      if (!armed.current) return
      // Back from our entry lands on the original, same address: we are still here.
      armed.current = false
      if (dirty.current.size) setAsking(BACK)
      else {
        // Nothing unsaved any more: the person's Back press should simply leave, in one step.
        pending.current++
        window.history.back()
      }
    }
    const unload = (e: BeforeUnloadEvent) => {
      if (dirty.current.size) e.preventDefault()
    }
    document.addEventListener('click', click, true)
    window.addEventListener('beforeunload', unload)
    window.addEventListener('popstate', pop)
    return () => {
      window.removeEventListener('popstate', pop)
      document.removeEventListener('click', click, true)
      window.removeEventListener('beforeunload', unload)
    }
  }, [])

  return (
    <Ctx.Provider value={report}>
      {children}
      {asking !== null && (
        <Modal
          title="Leave without saving?"
          onClose={() => {
            // Staying after Back: put our entry back on top.
            if (asking === BACK && dirty.current.size && !armed.current) arm()
            setAsking(null)
          }}
        >
          <p>You changed something here and haven&apos;t saved it. If you leave now, those changes are lost.</p>
          <Buttons
            onLeave={() => {
              dirty.current.clear()
              if (asking === BACK) window.history.back()
              else {
                armed.current = false
                navigate(asking, { replace: true }) // takes the place of our extra entry
              }
            }}
          />
        </Modal>
      )}
    </Ctx.Provider>
  )
}

function Buttons({ onLeave }: { onLeave: () => void }) {
  const close = useClose()
  return (
    <div className="actions">
      <button type="button" className="btn ghost" data-autofocus onClick={close}>
        Stay and keep editing
      </button>
      <button
        type="button"
        className="btn"
        onClick={() => {
          onLeave() // first, so closing the dialog sees nothing left to guard
          close()
        }}
      >
        Leave and lose changes
      </button>
    </div>
  )
}
