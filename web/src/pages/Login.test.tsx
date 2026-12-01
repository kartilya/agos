import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { seriousViolations } from '../test/axe'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { Login } from './Login'

const fetchMock = vi.fn()
beforeEach(() => {
  fetchMock.mockReset()
  vi.stubGlobal('fetch', fetchMock)
})
afterEach(() => vi.unstubAllGlobals())

const reply = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

describe('Login', () => {
  it('signs in with Enter and sends the X-Agos header', async () => {
    fetchMock.mockResolvedValue(reply(200, { user: 'tala' }))
    const onDone = vi.fn()
    const user = userEvent.setup()
    render(<Login setupNeeded={false} onDone={onDone} />)
    expect(screen.getByRole('heading', { name: 'Sign in' })).toBeTruthy()
    await user.type(screen.getByLabelText('Name'), 'tala')
    await user.type(screen.getByLabelText('Password'), 'a long password{Enter}')
    await waitFor(() => expect(onDone).toHaveBeenCalledWith('tala'))
    const [path, init] = fetchMock.mock.calls[0]
    expect(path).toBe('/api/login')
    expect(init.method).toBe('POST')
    expect(new Headers(init.headers).get('X-Agos')).toBe('1')
    expect(JSON.parse(init.body)).toEqual({ name: 'tala', password: 'a long password' })
  })

  it('asks the browser to fill the right things', () => {
    const { unmount } = render(<Login setupNeeded={false} onDone={() => {}} />)
    expect(screen.getByLabelText('Name').getAttribute('autocomplete')).toBe('username')
    expect(screen.getByLabelText('Password').getAttribute('autocomplete')).toBe('current-password')
    unmount()
    render(<Login setupNeeded onDone={() => {}} />)
    expect(screen.getByLabelText('Name').getAttribute('autocomplete')).toBe('username')
    expect(screen.getByLabelText('Password').getAttribute('autocomplete')).toBe('new-password')
  })

  it('first visit offers account creation and posts to setup', async () => {
    fetchMock.mockResolvedValue(reply(200, { user: 'tala' }))
    const onDone = vi.fn()
    const user = userEvent.setup()
    render(<Login setupNeeded onDone={onDone} />)
    expect(screen.getByRole('heading', { name: 'Create your account' })).toBeTruthy()
    expect(screen.getByText(/at least 10 characters/i)).toBeTruthy()
    await user.type(screen.getByLabelText('Name'), 'tala')
    await user.type(screen.getByLabelText('Password'), 'a long password')
    await user.click(screen.getByRole('button', { name: 'Create account' }))
    await waitFor(() => expect(onDone).toHaveBeenCalledWith('tala'))
    expect(fetchMock.mock.calls[0][0]).toBe('/api/setup')
  })

  it('shows the server message when sign-in fails, and stays on the page', async () => {
    fetchMock.mockResolvedValue(reply(401, { error: "That name and password don't match." }))
    const onDone = vi.fn()
    const user = userEvent.setup()
    render(<Login setupNeeded={false} onDone={onDone} />)
    await user.type(screen.getByLabelText('Name'), 'tala')
    await user.type(screen.getByLabelText('Password'), 'nope{Enter}')
    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toBe("That name and password don't match.")
    expect(onDone).not.toHaveBeenCalled()
    expect((screen.getByLabelText('Password') as HTMLInputElement).getAttribute('aria-describedby')).toBe(alert.id)
  })

  it('does not submit twice while waiting', async () => {
    let finish!: (r: Response) => void
    fetchMock.mockReturnValue(new Promise<Response>((r) => (finish = r)))
    const user = userEvent.setup()
    render(<Login setupNeeded={false} onDone={() => {}} />)
    await user.type(screen.getByLabelText('Name'), 'c')
    await user.type(screen.getByLabelText('Password'), 'p{Enter}{Enter}')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    finish(reply(200, { user: 'c' }))
  })

  describe.each([false, true])('axe (setupNeeded=%s)', (setup) => {
    it.each(['light', 'dark'])('finds nothing serious in %s mode', async (mode) => {
      document.documentElement.setAttribute('data-mode', mode)
      const { container } = render(<Login setupNeeded={setup} onDone={() => {}} />)
      expect(await seriousViolations(container)).toEqual([])
    })
  })
})
