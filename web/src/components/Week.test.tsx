import { afterEach, describe, expect, it } from 'vitest'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Week } from './Week'

const days = [
  { day: '2026-11-24', finished: 0, bytes: 0 },
  { day: '2026-11-25', finished: 2, bytes: 0 },
  { day: '2026-11-26', finished: 61, bytes: 800 * 1024 ** 3 },
  { day: '2026-11-27', finished: 90, bytes: 1024 ** 4 },
  { day: '2026-11-28', finished: 70, bytes: 900 * 1024 ** 3 },
  { day: '2026-11-29', finished: 1108, bytes: 1.5 * 1024 ** 4 },
  { day: '2026-11-30', finished: 40, bytes: 500 * 1024 ** 3 },
]
const tip = () => document.querySelector('.coltip')?.textContent ?? null

afterEach(cleanup)

describe('Week', () => {
  it('names every day with its count, so the chart reads without the bubble', () => {
    render(<Week days={days} />)
    expect(screen.getAllByRole('button')).toHaveLength(7)
    expect(screen.getByRole('button', { name: /^Sun, Nov 29: 1,108 finished, 1\.5 TB$/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /^Tue, Nov 24: 0 finished$/ })).toBeTruthy()
    expect(tip()).toBeNull()
  })

  it("shows a day's count while the mouse is over its column, and puts it away after", () => {
    render(<Week days={days} />)
    const sun = screen.getByRole('button', { name: /Nov 29/ })
    fireEvent.pointerEnter(sun, { pointerType: 'mouse' })
    expect(tip()).toContain('1,108 finished')
    expect(tip()).toContain('1.5 TB · Sun, Nov 29')
    fireEvent.pointerEnter(screen.getByRole('button', { name: /Nov 25/ }), { pointerType: 'mouse' })
    expect(tip()).toBe('2 finishedWed, Nov 25')
    fireEvent.pointerLeave(screen.getByRole('list'), { pointerType: 'mouse' })
    expect(tip()).toBeNull()
  })

  it('shows it on keyboard focus, and Escape puts it away without moving focus', async () => {
    const user = userEvent.setup()
    render(<Week days={days} />)
    await user.tab()
    expect(tip()).toContain('0 finished')
    await user.keyboard('{Escape}')
    expect(tip()).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('button', { name: /Nov 24/ }))
  })

  it('shows it on a tap, and a tap elsewhere puts it away', () => {
    render(<Week days={days} />)
    fireEvent.click(screen.getByRole('button', { name: /Nov 30/ }))
    expect(tip()).toContain('40 finished')
    fireEvent.pointerDown(document.body)
    expect(tip()).toBeNull()
  })
})
