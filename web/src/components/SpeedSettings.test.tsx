import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientProvider } from '../lib/client'
import { seriousViolations } from '../test/axe'
import { QBIT } from '../test/fakes'
import { LeaveGuard } from './LeaveGuard'
import { limitProblem, SpeedSettings, type Limits } from './SpeedSettings'

const fetchMock = vi.fn()
const reply = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
let now: Limits
let refuse: string | null
const puts = () => fetchMock.mock.calls.filter((c) => c[1]?.method === 'PUT').map((c) => JSON.parse(c[1].body))

beforeEach(() => {
  now = { down: 0, up: 0, kept: null }
  refuse = null
  vi.stubGlobal('fetch', fetchMock)
  fetchMock.mockImplementation(async (_url: string, init?: RequestInit) => {
    if (init?.method === 'PUT') {
      if (refuse) return reply({ error: refuse }, 502)
      const b = JSON.parse(init.body as string)
      now = { down: b.down, up: b.up, kept: { down: b.down, up: b.up } }
    }
    return reply(now)
  })
})
afterEach(() => {
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})
const mount = () =>
  render(
    <LeaveGuard>
      <SpeedSettings />
    </LeaveGuard>,
  )
const group = () => screen.findByRole('region', { name: 'Speed limits' })
const field = async (name: string) => within(await group()).findByRole('textbox', { name }) as Promise<HTMLInputElement>

describe('limitProblem', () => {
  it('takes whole numbers up to the most rtorrent accepts', () => {
    for (const ok of ['0', '500', ' 1000000 ']) expect(limitProblem(ok)).toBeNull()
    for (const bad of ['', '1.5', '-1', 'fast', '1000001']) expect(limitProblem(bad)).not.toBeNull()
  })
})

describe('speed limits', () => {
  it('shows what rtorrent has', async () => {
    now = { down: 5000, up: 0, kept: { down: 5000, up: 0 } }
    const view = mount()
    expect((await field('Download limit, in KiB a second')).value).toBe('5000')
    expect((await field('Upload limit, in KiB a second')).value).toBe('0')
    expect(within(await group()).queryByRole('button', { name: 'Set them again' })).toBeNull()
    expect(await seriousViolations(view.container)).toEqual([])
  })

  it('saves one limit and sends the other as it is', async () => {
    now = { down: 0, up: 300, kept: null }
    const user = userEvent.setup()
    mount()
    const down = await field('Download limit, in KiB a second')
    await user.clear(down)
    await user.type(down, '8000{Enter}')
    await waitFor(() => expect(puts()).toEqual([{ down: 8000, up: 300 }]))
    await within(await group()).findByText('Saved')
  })

  it('does not send a limit that is not a whole number', async () => {
    const user = userEvent.setup()
    mount()
    const up = await field('Upload limit, in KiB a second')
    await user.clear(up)
    await user.type(up, '1.5{Enter}')
    expect(await within(await group()).findByText(/whole number/, { selector: '[role=alert], .error, .error *' })).toBeTruthy()
    expect(up.getAttribute('aria-invalid')).toBe('true')
    expect(puts()).toEqual([])
  })

  it('offers the old limits back when rtorrent has forgotten them', async () => {
    now = { down: 0, up: 0, kept: { down: 800, up: 200 } }
    const user = userEvent.setup()
    mount()
    const g = await group()
    expect(await within(g).findByText(/rtorrent now has no limit down and no limit up\. The limits set here were 800 KiB\/s down and 200 KiB\/s up\./)).toBeTruthy()
    await user.click(within(g).getByRole('button', { name: 'Set them again' }))
    await waitFor(() => expect(puts()).toEqual([{ down: 800, up: 200 }]))
    await waitFor(() => expect(within(g).queryByRole('button', { name: 'Set them again' })).toBeNull())
    expect((await field('Download limit, in KiB a second')).value).toBe('800')
  })

  it('says why when rtorrent could not be asked, and tries again', async () => {
    fetchMock.mockImplementationOnce(async () => reply({ error: "rtorrent hasn't answered. Try again in a moment." }, 503))
    const user = userEvent.setup()
    mount()
    const g = await group()
    expect(await within(g).findByText(/hasn't answered/)).toBeTruthy()
    await user.click(within(g).getByRole('button', { name: 'Try again' }))
    expect(await field('Download limit, in KiB a second')).toBeTruthy()
  })
})

describe('speed limits with rtorrent', () => {
  it('keeps its restart sentence word for word', async () => {
    now = { down: 5000, up: 0, kept: { down: 0, up: 0 } }
    render(
      <LeaveGuard>
        <SpeedSettings />
      </LeaveGuard>,
    )
    const g = await group()
    expect(await within(g).findByText('These cover every torrent together. A whole number of KiB a second; 1,024 is 1 MiB a second. rtorrent forgets them when it restarts, and Agos sets them again within a minute.')).toBeTruthy()
  })
})

describe('speed limits with qBittorrent', () => {
  it('names it in the rows and the notes', async () => {
    now = { down: 5000, up: 0, kept: { down: 0, up: 0 } }
    render(
      <ClientProvider info={QBIT}>
        <LeaveGuard>
          <SpeedSettings />
        </LeaveGuard>
      </ClientProvider>,
    )
    const g = await group()
    expect(await within(g).findByText('The most qBittorrent receives. 0 means no limit.')).toBeTruthy()
    expect(within(g).getByText('The most qBittorrent sends. 0 means no limit.')).toBeTruthy()
    expect(within(g).getByText('These cover every torrent together. A whole number of KiB a second; 1,024 is 1 MiB a second.')).toBeTruthy()
    expect(within(g).getByText(/qBittorrent now has 5,000 KiB\/s down/)).toBeTruthy()
    expect(g.textContent).not.toMatch(/rtorrent/)
  })
  it('does not say it forgets its limits, or why they differ', async () => {
    now = { down: 5000, up: 0, kept: { down: 0, up: 0 } }
    render(
      <ClientProvider info={QBIT}>
        <LeaveGuard>
          <SpeedSettings />
        </LeaveGuard>
      </ClientProvider>,
    )
    const g = await group()
    await within(g).findByText(/qBittorrent now has/)
    expect(g.textContent).not.toMatch(/forget|restart|within a minute/)
  })
})
