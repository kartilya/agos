import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { RuleDialog } from './RuleDialog'

const fetchMock = vi.fn()
const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
const rule = (o = {}) => ({ id: 7, action: 'removeData', count: 77, size: 5 * 1024 ** 3, diskFrom: 89, diskTo: 88, fingerprint: 'fp-1', ...o })
const runBodies = () => fetchMock.mock.calls.filter((c) => c[0] === '/api/rules/7/run').map((c) => JSON.parse(c[1].body))

function mount() {
  const onDone = vi.fn()
  const onStale = vi.fn()
  const onClose = vi.fn()
  render(<RuleDialog rule={rule()} sentence="Finished torrents older than 30 days" onDone={onDone} onStale={onStale} onClose={onClose} />)
  return { onDone, onStale, onClose }
}
const confirm = (n: number) => userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: `Remove ${n} torrents` }))

beforeEach(() => vi.stubGlobal('fetch', fetchMock))
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})

describe('RuleDialog when the list changed', () => {
  it('stays open on the new list, then the next Confirm sends the new fingerprint', async () => {
    fetchMock
      .mockResolvedValueOnce(reply({ error: 'The list changed. Look again.', stale: true, current: { id: 7, action: 'removeData', count: 78, size: 6 * 1024 ** 3, fingerprint: 'fp-2' } }, 409))
      .mockResolvedValueOnce(reply({ ids: ['a'], count: 78, skipped: 0 }))
    const { onDone, onStale } = mount()
    expect(screen.getByRole('dialog', { name: 'Remove 77 torrents?' })).toBeTruthy()
    await confirm(77)
    expect(await screen.findByText('The list changed while this was open. It is now 78 torrents.')).toBeTruthy()
    expect(screen.getByRole('dialog', { name: 'Remove 78 torrents?' })).toBeTruthy()
    expect(screen.getByText(/6\.0 GB/)).toBeTruthy()
    expect(onStale).not.toHaveBeenCalled()
    await confirm(78)
    await waitFor(() => expect(onDone).toHaveBeenCalled())
    expect(runBodies()).toEqual([{ fingerprint: 'fp-1' }, { fingerprint: 'fp-2' }])
    expect(onDone.mock.calls[0][0].rule.fingerprint).toBe('fp-2')
  })
  it('says nothing matches any more, with one Close button, when current is null', async () => {
    fetchMock.mockResolvedValueOnce(reply({ error: 'The list changed.', stale: true, current: null }, 409))
    const { onDone, onStale, onClose } = mount()
    await confirm(77)
    expect(await screen.findByText('Nothing matches this rule any more.')).toBeTruthy()
    const dlg = screen.getByRole('dialog')
    expect(within(dlg).getAllByRole('button').map((b) => b.textContent)).toEqual(expect.arrayContaining(['Close']))
    expect(within(dlg).queryByRole('button', { name: /^Remove/ })).toBeNull()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(onDone).not.toHaveBeenCalled()
    expect(onStale).not.toHaveBeenCalled()
  })
  it('closes and hands the sentence on when an older server sends no current list', async () => {
    fetchMock.mockResolvedValueOnce(reply({ error: 'The list changed. Look again.' }, 409))
    const { onStale, onClose } = mount()
    await confirm(77)
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(onStale).toHaveBeenCalledWith('The list changed. Look again.')
  })
})
