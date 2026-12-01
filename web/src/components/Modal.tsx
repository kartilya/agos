import { createContext, useCallback, useContext, useEffect, useId, useRef, type ReactNode } from 'react'

const CloseContext = createContext<() => void>(() => {})

/** Closes the dialog this is inside of; onClose then runs and the parent unmounts it. */
export function useClose(): () => void {
  return useContext(CloseContext)
}

/**
 * A modal dialog on the native <dialog>: the browser makes the page inert,
 * keeps focus inside, closes on Escape, and returns focus to the control that
 * opened it. Mount it to open it; onClose runs after every way of closing, so
 * the parent unmounts it then. Mark the control that should have focus first
 * with data-autofocus (the safe choice, in a destructive dialog).
 */
export function Modal({
  title,
  onClose,
  onCancel,
  holdOpen,
  noEscape,
  onHeld,
  className,
  children,
}: {
  title: string
  onClose: () => void
  /** Runs on Escape; preventDefault keeps the dialog open (a dialog that must ask first). */
  onCancel?: (e: Event) => void
  /**
   * True while the dialog must not close by itself. Chrome lets a second
   * Escape through even when the first cancel was prevented, so a held dialog
   * is opened again as soon as anything but close() from useClose() closes it.
   */
  holdOpen?: boolean
  /** Escape and the back gesture do nothing (closedby="none"), for a dialog that already asked. */
  noEscape?: boolean
  /** Runs when a close was undone because the dialog is held. */
  onHeld?: () => void
  className?: string
  children: ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  // One function for the dialog's life; it reads the element when called.
  const asked = useRef(false)
  const held = useRef(false)
  const onHeldRef = useRef(onHeld)
  useEffect(() => {
    held.current = !!holdOpen
    onHeldRef.current = onHeld
  })
  const close = useCallback(() => {
    asked.current = true
    ref.current?.close()
  }, [])
  const closed = () => {
    const d = ref.current
    if (d && held.current && !asked.current) {
      d.showModal()
      d.querySelector<HTMLElement>('[data-autofocus]')?.focus()
      onHeldRef.current?.()
      return
    }
    onClose()
  }
  useEffect(() => {
    const d = ref.current
    if (!d) return
    if (!d.open) d.showModal()
    d.querySelector<HTMLElement>('[data-autofocus]')?.focus()
  }, [])
  return (
    <dialog
      ref={ref}
      className={className ? `modal ${className}` : 'modal'}
      aria-labelledby={titleId}
      onClose={closed}
      {...(noEscape ? ({ closedby: 'none' } as object) : {})}
      onCancel={onCancel ? (e) => onCancel(e.nativeEvent) : undefined}
    >
      <h1 id={titleId}>{title}</h1>
      <CloseContext value={close}>{children}</CloseContext>
    </dialog>
  )
}
