import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { EMPTY, type Sentence } from '../lib/saved'
import { seriousViolations } from '../test/axe'
import { SentenceEditor, type SentenceValue } from './SentenceEditor'

afterEach(() => vi.unstubAllGlobals())

const aged: Sentence = { ...EMPTY, state: 'finished', age: { clock: 'finished', op: 'more', n: 3, unit: 'weeks' } }
const base: SentenceValue = { sentence: aged, action: '' }

function setup(over: Partial<Parameters<typeof SentenceEditor>[0]> = {}) {
  const onChange = vi.fn()
  const view = render(
    <SentenceEditor value={base} onChange={onChange} labels={['TV', 'Movies']} withAction matches={null} {...over} />,
  )
  return { onChange, ...view }
}

function reply(status: number, body: unknown) {
  const fetchMock = vi.fn(async () => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

describe('SentenceEditor', () => {
  it('fills the brackets from typed text', async () => {
    const read = {
      sentence: { ...EMPTY, label: 'TV', state: 'finished', age: { clock: 'finished', op: 'more', n: 3, unit: 'weeks' } },
      action: 'removeData',
      text: 'TV torrents that finished more than 3 weeks ago',
      count: 1,
      size: 10,
    }
    const fetchMock = reply(200, read)
    const { onChange } = setup()
    await userEvent.type(screen.getByLabelText('Describe it in your own words'), 'tv old{Enter}')
    await waitFor(() => expect(onChange).toHaveBeenCalledWith({ sentence: read.sentence, action: 'removeData' }))
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(await screen.findByText('Read as:')).toBeTruthy()
    expect(screen.getByText(read.text)).toBeTruthy()
  })

  it('keeps the picked conditions when the typed text only names an action', async () => {
    reply(200, { sentence: EMPTY, action: 'removeData', text: 'Torrents', count: 3000, size: 10 })
    const { onChange } = setup()
    await userEvent.type(screen.getByLabelText('Describe it in your own words'), 'remove and delete files{Enter}')
    await waitFor(() => expect(onChange).toHaveBeenCalledWith({ sentence: aged, action: 'removeData' }))
    expect(onChange).toHaveBeenCalledTimes(1)
    expect(await screen.findByText('Read as:')).toBeTruthy()
    expect(screen.getByText('Torrents that finished more than 3 weeks ago, then remove them and delete their files')).toBeTruthy()
  })

  it('takes typed text with no condition and no action as it reads', async () => {
    reply(200, { sentence: EMPTY, action: '', text: 'Torrents', count: 3000, size: 10 })
    const { onChange } = setup()
    await userEvent.type(screen.getByLabelText('Describe it in your own words'), 'all torrents{Enter}')
    await waitFor(() => expect(onChange).toHaveBeenCalledWith({ sentence: EMPTY, action: '' }))
  })

  it('says what it could not work out and changes nothing', async () => {
    reply(422, { error: "I don't know the word “gone”." })
    const { onChange } = setup()
    const input = screen.getByLabelText('Describe it in your own words')
    await userEvent.type(input, 'gone{Enter}')
    expect(await screen.findByText("I don't know the word “gone”.")).toBeTruthy()
    expect(input.getAttribute('aria-invalid')).toBe('true')
    expect(input.getAttribute('aria-describedby')).toBeTruthy()
    expect(onChange).not.toHaveBeenCalled()
  })

  it('changes one bracket at a time', async () => {
    const { onChange } = setup()
    await userEvent.selectOptions(screen.getByLabelText('Label'), 'Movies')
    expect(onChange).toHaveBeenCalledWith({ sentence: { ...aged, label: 'Movies' }, action: '' })
  })

  it('turns the age off', async () => {
    const { onChange } = setup()
    await userEvent.selectOptions(screen.getByLabelText('Age counted from'), 'at any time')
    expect(onChange).toHaveBeenCalledWith({ sentence: { ...aged, age: null }, action: '' })
  })

  it('only reports a positive whole number of days', async () => {
    const { onChange } = setup()
    const n = screen.getByLabelText('Age number')
    await userEvent.clear(n)
    expect(onChange).not.toHaveBeenCalled()
    await userEvent.type(n, '5')
    expect(onChange).toHaveBeenLastCalledWith({ sentence: { ...aged, age: { ...aged.age!, n: 5 } }, action: '' })
  })

  it('hides the action unless asked', () => {
    setup({ withAction: false })
    expect(screen.queryByLabelText('Then')).toBeNull()
    expect(screen.queryByText('then')).toBeNull()
  })

  it('shows the live matches', () => {
    setup({ matches: { count: 12, size: 48.2 * 1024 ** 3 } })
    expect(screen.getByText(/Matches 12 torrents · 48\.2 GB now/)).toBeTruthy()
  })

  it('says when nothing matches and when it is still counting', () => {
    const { rerender, onChange } = setup({ matches: { count: 0, size: 0 } })
    expect(screen.getByText('Matches nothing right now')).toBeTruthy()
    rerender(<SentenceEditor value={base} onChange={onChange} labels={[]} withAction matches={null} />)
    expect(screen.getByText('Counting…')).toBeTruthy()
  })

  it('shows the read value even after the field was cleared', async () => {
    reply(200, { sentence: aged, action: '', text: 'x', count: 0, size: 0 })
    setup()
    const n = screen.getByLabelText('Age number') as HTMLInputElement
    await userEvent.clear(n)
    await userEvent.type(screen.getByLabelText('Describe it in your own words'), 'x{Enter}')
    await waitFor(() => expect((screen.getByLabelText('Age number') as HTMLInputElement).value).toBe('3'))
  })

  it('clears "Read as:" when a bracket is changed by hand', async () => {
    reply(200, { sentence: aged, action: '', text: 'the text', count: 0, size: 0 })
    setup()
    await userEvent.type(screen.getByLabelText('Describe it in your own words'), 'x{Enter}')
    await screen.findByText('Read as:')
    await userEvent.selectOptions(screen.getByLabelText('Label'), 'TV')
    expect(screen.queryByText('Read as:')).toBeNull()
  })

  it('keeps the ratio and name row open once it holds a value', async () => {
    setup({ value: { sentence: { ...aged, name: 'abc' }, action: '' } })
    expect(screen.getByLabelText(/Name contains/)).toBeTruthy()
    expect(screen.queryByText('Add a condition')).toBeNull()
  })

  it('reveals the ratio and name row on request', async () => {
    setup()
    await userEvent.click(screen.getByText('Add a condition'))
    expect(screen.getByLabelText('Ratio condition')).toBeTruthy()
  })

  it('changes the action', async () => {
    const { onChange } = setup()
    await userEvent.selectOptions(screen.getByLabelText('Then'), 'Stop them')
    expect(onChange).toHaveBeenCalledWith({ sentence: aged, action: 'stop' })
  })

  it('restores the remembered age when a clock is picked again', async () => {
    const custom = { ...aged, age: { clock: 'added' as const, op: 'less' as const, n: 9, unit: 'days' as const } }
    const onChange = vi.fn()
    const { rerender } = render(<SentenceEditor value={{ sentence: custom, action: '' }} onChange={onChange} labels={[]} withAction matches={null} />)
    await userEvent.selectOptions(screen.getByLabelText('Age counted from'), 'at any time')
    rerender(<SentenceEditor value={{ sentence: { ...custom, age: null }, action: '' }} onChange={onChange} labels={[]} withAction matches={null} />)
    await userEvent.selectOptions(screen.getByLabelText('Age counted from'), 'finished')
    expect(onChange).toHaveBeenLastCalledWith({ sentence: { ...custom, age: { ...custom.age, clock: 'finished' } }, action: '' })
  })

  it('lets a label be named like the internal choices', async () => {
    const { onChange } = setup({ labels: ['__any__', 'any', 'TV'] })
    await userEvent.selectOptions(screen.getByLabelText('Label'), 'any')
    expect(onChange).toHaveBeenLastCalledWith({ sentence: { ...aged, label: null }, action: '' })
    await userEvent.selectOptions(screen.getByLabelText('Label'), '__any__')
    expect(onChange).toHaveBeenLastCalledWith({ sentence: { ...aged, label: '__any__' }, action: '' })
  })

  it('replaces a draft like 0x10 when the parent sets 16', () => {
    const at = (n: number) => ({ sentence: { ...aged, age: { ...aged.age!, n } }, action: '' as const })
    const onChange = vi.fn()
    const { rerender } = render(<SentenceEditor value={at(3)} onChange={onChange} labels={[]} withAction matches={null} />)
    const input = screen.getByLabelText('Age number') as HTMLInputElement
    fireEvent.change(input, { target: { value: '0x10' } })
    expect(input.value).toBe('0x10')
    rerender(<SentenceEditor value={at(16)} onChange={onChange} labels={[]} withAction matches={null} />)
    expect((screen.getByLabelText('Age number') as HTMLInputElement).value).toBe('16')
  })

  it('keeps the ratio row open once it holds a value', () => {
    setup({ value: { sentence: { ...aged, ratio: { op: 'atLeast', value: 2 } }, action: '' } })
    expect(screen.getByLabelText('Ratio condition')).toBeTruthy()
    expect(screen.getByLabelText('Ratio number')).toBeTruthy()
    expect(screen.queryByText('Add a condition')).toBeNull()
  })

  it('has no serious accessibility violations', async () => {
    const { container } = setup({ matches: { count: 1, size: 1024 } })
    expect(await seriousViolations(container)).toEqual([])
  })
})
