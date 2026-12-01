import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { DEFAULT_COLUMNS } from '../lib/columns'
import type { SortKey } from '../lib/filter'
import { ColumnChooser } from './ColumnChooser'

// jsdom has no Popover API: the panel counts as hidden, and beforetoggle is fired by hand.
function open(chosen: readonly SortKey[] = DEFAULT_COLUMNS) {
  const onChange = vi.fn()
  const { container } = render(<ColumnChooser chosen={chosen} onChange={onChange} />)
  const panel = container.querySelector('[popover]')!
  fireEvent(panel, Object.assign(new Event('beforetoggle'), { newState: 'open' }))
  return { onChange, panel }
}
const box = (name: string) => screen.getByRole('checkbox', { name, hidden: true }) as HTMLInputElement

describe('ColumnChooser', () => {
  it('points its button at the panel, which is empty until it opens', () => {
    const { container } = render(<ColumnChooser chosen={DEFAULT_COLUMNS} onChange={() => {}} />)
    const panel = container.querySelector('[popover]')!
    expect(screen.getByRole('button', { name: 'Columns' }).getAttribute('popovertarget')).toBe(panel.id)
    expect(panel.querySelector('input')).toBeNull()
  })
  it('lists every column that can be switched, ticked when shown, and not the three that always show', () => {
    open(['size', 'tracker'])
    const names = screen.getAllByRole('checkbox', { hidden: true }).map((c) => c.closest('label')!.textContent)
    expect(names).toEqual(['Label', 'Size', 'Ratio', 'Download speed', 'Upload speed', 'Uploaded', 'Seeds', 'Peers', 'Date added', 'Date finished', 'Last active', 'Tracker', 'Folder'])
    expect(box('Size').checked).toBe(true)
    expect(box('Tracker').checked).toBe(true)
    expect(box('Label').checked).toBe(false)
  })
  it('adds and takes away a column', async () => {
    const { onChange } = open(['size'])
    await userEvent.click(box('Folder'))
    expect(onChange).toHaveBeenLastCalledWith(['size', 'folder'])
    await userEvent.click(box('Size'))
    expect(onChange).toHaveBeenLastCalledWith([])
  })
  it('goes back to the usual columns, and has nothing to go back to when they are showing', async () => {
    const { onChange } = open(['size', 'folder'])
    await userEvent.click(screen.getByRole('button', { name: 'Back to the usual columns', hidden: true }))
    expect(onChange).toHaveBeenLastCalledWith(DEFAULT_COLUMNS)
  })
  it('disables that button on the usual columns', () => {
    open()
    expect((screen.getByRole('button', { name: 'Back to the usual columns', hidden: true }) as HTMLButtonElement).disabled).toBe(true)
  })
})
