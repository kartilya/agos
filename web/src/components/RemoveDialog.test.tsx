import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { seriousViolations } from '../test/axe'
import { ClientProvider } from '../lib/client'
import { QBIT, torrent } from '../test/fakes'
import { RemoveDialog } from './RemoveDialog'

const three = [torrent('a', { size: 1024 ** 3 }), torrent('b', { size: 1024 ** 3 }), torrent('c', { size: 512 * 1024 ** 2 })]

/** A page with a button that opens the dialog, as the real one has. */
function Harness({ onConfirm = vi.fn(), torrents = three }: { onConfirm?: (withData: boolean) => void; torrents?: typeof three }) {
  const [shown, setShown] = useState(false)
  return (
    <>
      <button onClick={() => setShown(true)}>Remove</button>
      {shown && <RemoveDialog torrents={torrents} onConfirm={onConfirm} onClose={() => setShown(false)} />}
    </>
  )
}

describe('RemoveDialog', () => {
  it('asks "Remove N torrents?" and states the total size', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    const dlg = screen.getByRole('dialog', { name: 'Remove 3 torrents?' })
    expect(within(dlg).getByText(/2\.5 GB/)).toBeTruthy()
  })
  it('says "Remove 1 torrent?" for one', async () => {
    render(<Harness torrents={[three[0]]} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(screen.getByRole('dialog', { name: 'Remove 1 torrent?' })).toBeTruthy()
  })
  it('never has "Also delete their data" ticked when it opens', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    const box = screen.getByRole('checkbox', { name: 'Also delete their data' }) as HTMLInputElement
    expect(box.checked).toBe(false)
    expect(box.defaultChecked).toBe(false)
  })
  it('is unticked again each time it opens, even after it was ticked before', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete their data' }))
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect((screen.getByRole('checkbox', { name: 'Also delete their data' }) as HTMLInputElement).checked).toBe(false)
  })
  it('warns that deleting data cannot be undone only while the box is ticked', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(screen.queryByText(/can't be undone/)).toBeNull()
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete their data' }))
    expect(screen.getByText(/can't be undone/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Remove and delete data' })).toBeTruthy()
  })
  it('confirms without data by default', async () => {
    const onConfirm = vi.fn()
    render(<Harness onConfirm={onConfirm} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('button', { name: 'Remove 3 torrents' }))
    expect(onConfirm).toHaveBeenCalledWith(false)
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('confirms with data when ticked', async () => {
    const onConfirm = vi.fn()
    render(<Harness onConfirm={onConfirm} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete their data' }))
    await userEvent.click(screen.getByRole('button', { name: 'Remove and delete data' }))
    expect(onConfirm).toHaveBeenCalledWith(true)
  })
  it('puts focus on the safe choice, and gives it back on Escape and on Cancel', async () => {
    render(<Harness />)
    const opener = screen.getByRole('button', { name: 'Remove' })
    await userEvent.click(opener)
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }))
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.activeElement).toBe(opener)
    await userEvent.click(opener)
    await userEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(document.activeElement).toBe(opener)
  })
  it('styles the confirm button as destructive', async () => {
    render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(screen.getByRole('button', { name: 'Remove 3 torrents' }).classList.contains('danger')).toBe(true)
  })
  it('shows exactly what will be deleted, only while the box is ticked', async () => {
    render(<Harness torrents={[torrent('a', { name: 'Show', dir: '/data/dl/Show', multi: true })]} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    expect(screen.queryByText('/data/dl/Show')).toBeNull()
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete its data' }))
    const list = screen.getByRole('list', { name: 'What will be deleted' })
    expect(within(list).getByText('/data/dl/Show')).toBeTruthy()
  })
  it('lists five paths and folds the rest behind "and N more"', async () => {
    const eight = Array.from({ length: 8 }, (_, i) => torrent(`h${i}`, { name: `f${i}.mkv`, dir: '/d' }))
    render(<Harness torrents={eight} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete their data' }))
    const list = screen.getByRole('list', { name: 'What will be deleted' })
    expect(within(list).getByText('/d/f4.mkv')).toBeTruthy()
    expect(within(list).queryByText('/d/f5.mkv')).toBeNull()
    await userEvent.click(within(list).getByRole('button', { name: 'and 3 more' }))
    for (let i = 0; i < 8; i++) expect(within(list).getByText(`/d/f${i}.mkv`)).toBeTruthy()
  })
  it('says when it does not know where a torrent keeps its files', async () => {
    render(<Harness torrents={[torrent('a', { name: 'Lost', dir: '', basePath: '' })]} />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete its data' }))
    const list = screen.getByRole('list', { name: 'What will be deleted' })
    expect(list.textContent).toContain("Lost: rtorrent doesn't say where its files are, so they won't be deleted.")
  })
  it('has nothing serious for axe, open and ticked', async () => {
    const { container } = render(<Harness />)
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete their data' }))
    expect(await seriousViolations(container)).toEqual([])
  })
})

describe('RemoveDialog with qBittorrent', () => {
  it('names it when it does not say where a torrent keeps its files', async () => {
    render(
      <ClientProvider info={QBIT}>
        <Harness torrents={[torrent('a', { name: 'Lost', dir: '', basePath: '' })]} />
      </ClientProvider>,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Remove' }))
    await userEvent.click(screen.getByRole('checkbox', { name: 'Also delete its data' }))
    expect(screen.getByRole('list', { name: 'What will be deleted' }).textContent).toContain("Lost: qBittorrent doesn't say where its files are, so they won't be deleted.")
  })
})
