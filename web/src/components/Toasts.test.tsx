import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ToastProvider, useToast } from './Toasts'

function Fire() {
  const toast = useToast()
  return <button onClick={() => toast({ text: 'Labelled TV.', action: { label: 'Undo', run: () => {} } })}>fire</button>
}
beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('toast timing', () => {
  it('has its live region in the page before any text arrives', () => {
    render(<ToastProvider><Fire /></ToastProvider>)
    expect(screen.getByRole('region', { name: 'Notifications' }).querySelector('[aria-live]')).toBeTruthy()
  })
  it('fades after 10 s, but waits while it has focus or the pointer', () => {
    render(<ToastProvider><Fire /></ToastProvider>)
    act(() => screen.getByText('fire').click())
    const undo = screen.getByRole('button', { name: 'Undo' })
    act(() => void vi.advanceTimersByTime(9000))
    act(() => undo.focus())
    act(() => void vi.advanceTimersByTime(30_000))
    expect(screen.queryByText('Labelled TV.')).toBeTruthy() // held by focus
    act(() => screen.getByRole('button', { name: 'Close notification' }).focus())
    act(() => void vi.advanceTimersByTime(30_000))
    expect(screen.queryByText('Labelled TV.')).toBeTruthy() // moving between its own buttons does not release it
    act(() => screen.getByText('fire').focus())
    act(() => void vi.advanceTimersByTime(10_001))
    expect(screen.queryByText('Labelled TV.')).toBeNull()
  })
})

describe('Ctrl or Cmd+Z', () => {
  const undo = vi.fn()
  function Fire2() {
    const toast = useToast()
    return <button onClick={() => toast({ text: 'Labelled TV.', action: { label: 'Undo', run: undo } })}>fire</button>
  }
  const press = (init: KeyboardEventInit = {}) => act(() => void fireEvent.keyDown(document.body, { key: 'z', ctrlKey: true, ...init }))
  beforeEach(() => undo.mockReset())

  it('runs the newest toast\'s action once, and the toast goes', () => {
    render(<ToastProvider><Fire2 /></ToastProvider>)
    act(() => screen.getByText('fire').click())
    press()
    expect(undo).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('Labelled TV.')).toBeNull()
  })
  it('does not fire twice when the keys are pressed again before React has re-rendered', () => {
    render(<ToastProvider><Fire2 /></ToastProvider>)
    act(() => screen.getByText('fire').click())
    act(() => {
      fireEvent.keyDown(document.body, { key: 'z', ctrlKey: true })
      fireEvent.keyDown(document.body, { key: 'z', ctrlKey: true })
    })
    expect(undo).toHaveBeenCalledTimes(1)
  })
  it('ignores a held key', () => {
    render(<ToastProvider><Fire2 /></ToastProvider>)
    act(() => screen.getByText('fire').click())
    press({ repeat: true })
    expect(undo).not.toHaveBeenCalled()
    expect(screen.queryByText('Labelled TV.')).toBeTruthy()
  })
  it('does nothing once the toast has gone (closed, or faded)', () => {
    render(<ToastProvider><Fire2 /></ToastProvider>)
    act(() => screen.getByText('fire').click())
    act(() => screen.getByRole('button', { name: 'Close notification' }).click())
    press()
    expect(undo).not.toHaveBeenCalled()
    act(() => screen.getByText('fire').click())
    act(() => void vi.advanceTimersByTime(10_001))
    press()
    expect(undo).not.toHaveBeenCalled()
  })
})
