import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ClientProvider } from '../lib/client'
import { LiveProvider, LiveStore } from '../lib/live'
import { probe } from '../lib/probe'
import type { Torrent } from '../lib/types'
import type { AddResult } from '../lib/upload'
import { seriousViolations } from '../test/axe'
import { FakeEventSource, QBIT, snapshot, torrent } from '../test/fakes'
import { FakeXHR } from '../test/xhr'
import { useAddDialog } from './AddDialog'

let store: LiveStore

// jsdom lays nothing out, so the virtual list would see a box 0 high. These
// give a results box 400 px high and rows 37 px high: about 11 rows in view.
const ROW = 37
const BOX = 400
const offsetHeight = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetHeight')
const clientHeight = Object.getOwnPropertyDescriptor(Element.prototype, 'clientHeight')
const clientWidth = Object.getOwnPropertyDescriptor(Element.prototype, 'clientWidth')

beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'offsetHeight', {
    configurable: true,
    get(this: HTMLElement) {
      return this.classList.contains('pv') ? ROW : 0
    },
  })
  Object.defineProperty(Element.prototype, 'clientHeight', { configurable: true, get: () => BOX })
  Object.defineProperty(Element.prototype, 'clientWidth', { configurable: true, get: () => 600 })
  FakeEventSource.all = []
  FakeXHR.all = []
  vi.stubGlobal('XMLHttpRequest', FakeXHR)
  store = new LiveStore({ eventSource: FakeEventSource as unknown as typeof EventSource, probe: async () => true })
})
afterEach(() => {
  if (offsetHeight) Object.defineProperty(HTMLElement.prototype, 'offsetHeight', offsetHeight)
  if (clientHeight) Object.defineProperty(Element.prototype, 'clientHeight', clientHeight)
  if (clientWidth) Object.defineProperty(Element.prototype, 'clientWidth', clientWidth)
  store.disconnect()
  probe.row = undefined
  vi.unstubAllGlobals()
})

function Host() {
  const add = useAddDialog()
  return (
    <>
      <button onClick={add.open}>Add torrents</button>
      <input aria-label="Search" />
      {add.element}
    </>
  )
}
const LABELLED = [torrent('a', { label: 'TV' }), torrent('b', { label: 'TV' }), torrent('c', { label: 'Films' })]
function mount(have: Torrent[] = LABELLED, client = false) {
  const page = (
    <LiveProvider store={store}>
      <Host />
    </LiveProvider>
  )
  const view = render(client ? <ClientProvider info={QBIT}>{page}</ClientProvider> : page)
  act(() => FakeEventSource.all[0].emit('snapshot', snapshot(have)))
  return view
}

const file = (name: string, i = 0, size = 3) => new File([new Uint8Array(size)], name, { lastModified: i })
const torrents = (n: number) => Array.from({ length: n }, (_, i) => file(`Show.${i}.torrent`, i))

/** A drop of files onto the window, as a browser delivers it. */
function dropFiles(files: File[], target: Element = document.body) {
  const ev = new Event('drop', { bubbles: true, cancelable: true })
  const items = files.map((f) => ({ kind: 'file', getAsFile: () => f, webkitGetAsEntry: () => ({ isFile: true, isDirectory: false, name: f.name, file: (ok: (f: File) => void) => ok(f) }) }))
  Object.defineProperty(ev, 'dataTransfer', { value: { types: ['Files'], items, files } })
  act(() => void target.dispatchEvent(ev))
  return ev
}
function drag(type: string, types: string[]) {
  const ev = new Event(type, { bubbles: true, cancelable: true })
  Object.defineProperty(ev, 'dataTransfer', { value: { types, dropEffect: 'none' } })
  act(() => void document.body.dispatchEvent(ev))
  return ev
}
function paste(text: string, target: Element = document.body) {
  const ev = new Event('paste', { bubbles: true, cancelable: true })
  Object.defineProperty(ev, 'clipboardData', { value: { getData: () => text } })
  act(() => void target.dispatchEvent(ev))
  return ev
}

const dialog = () => screen.getByRole<HTMLDialogElement>('dialog', { name: 'Add torrents' })
const result = (i: number, o: Partial<AddResult> = {}): AddResult => ({ name: `Result ${i}`, hash: `h${i}`, outcome: 'added', reason: '', ...o })
const answer = (results: AddResult[]) => act(() => FakeXHR.all[0].reply(200, { results }))
async function openWith(files: File[], have?: Torrent[]) {
  mount(have)
  dropFiles(files)
  await screen.findByRole('dialog', { name: 'Add torrents' })
  await screen.findByText(`${files.length.toLocaleString()} ${files.length === 1 ? 'file' : 'files'}`)
}
const submitBtn = () => within(dialog()).getByRole('button', { name: /^(Add \d|Sending|Try again|Add torrents$)/ })
/** Presses Add, and answers the no-label question when it is asked: most tests here add with no label. */
async function send() {
  await userEvent.click(submitBtn())
  const meant = within(dialog()).queryByRole('button', { name: 'Add without a label' })
  if (meant) await userEvent.click(meant)
}

describe('opening', () => {
  it('opens from the header button, with focus inside and back on the button when closed', async () => {
    mount()
    const opener = screen.getByRole('button', { name: 'Add torrents' })
    await userEvent.click(opener)
    expect(dialog().contains(document.activeElement)).toBe(true)
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(document.activeElement).toBe(opener)
  })
  it('opens on the a key, but not in a field, with a modifier, or over another dialog', async () => {
    mount()
    await userEvent.type(screen.getByLabelText('Search'), 'a')
    expect(screen.queryByRole('dialog')).toBeNull()
    await userEvent.keyboard('{Control>}a{/Control}')
    await userEvent.keyboard('{Meta>}a{/Meta}')
    expect(screen.queryByRole('dialog')).toBeNull()
    act(() => screen.getByRole('button', { name: 'Add torrents' }).focus())
    await userEvent.keyboard('a')
    expect(dialog()).toBeTruthy()
    // while it is open, a typed in its fields stays in the field
    await userEvent.type(within(dialog()).getByLabelText('Label (optional)'), 'a')
    expect(within(dialog()).getByLabelText<HTMLInputElement>('Label (optional)').value).toBe('a')
    expect(screen.getAllByRole('dialog')).toHaveLength(1)
  })
  it('opens with the files when they are dropped on the window, and ignores a drag with no files', async () => {
    mount()
    drag('dragenter', ['text/plain'])
    expect(document.querySelector('.dropveil')).toBeNull()
    const ev = drag('dragover', ['text/uri-list'])
    expect(ev.defaultPrevented).toBe(false)
    drag('dragenter', ['Files'])
    expect(document.querySelector('.dropveil')).toBeTruthy() // a clear drop target while files are over the window
    const dropped = dropFiles(torrents(2))
    expect(dropped.defaultPrevented).toBe(true)
    await screen.findByRole('dialog', { name: 'Add torrents' })
    await screen.findByText('2 files')
    expect(document.querySelector('.dropveil')).toBeNull()
  })
  it('does not open for text dropped on the window', () => {
    mount()
    const ev = new Event('drop', { bubbles: true, cancelable: true })
    Object.defineProperty(ev, 'dataTransfer', { value: { types: ['text/plain'], items: [{ kind: 'string' }], files: [] } })
    act(() => void document.body.dispatchEvent(ev))
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('adds to the list when more is dropped onto the open dialog', async () => {
    await openWith(torrents(3))
    dropFiles([file('More.torrent', 99), file('Show.0.torrent', 0)], dialog())
    await screen.findByText('4 files')
    expect(screen.getByText(/1 file was already on the list/)).toBeTruthy()
  })
})

describe('over another dialog', () => {
  /** Any other open dialog: the label picker, a confirm, a menu. */
  const otherOpen = () => {
    const d = document.createElement('dialog')
    d.setAttribute('open', '')
    d.innerHTML = '<button>Other</button>'
    document.body.append(d)
    return d
  }
  afterEach(() => document.querySelectorAll('dialog').forEach((d) => d.remove()))

  it('does not open on a, on pasted links or on a drop, and still stops the browser opening the file', () => {
    mount()
    const other = otherOpen()
    act(() => other.querySelector('button')!.focus())
    act(() => void other.querySelector('button')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', bubbles: true, cancelable: true })))
    const pasted = paste('magnet:?xt=urn:btih:ccc', other)
    expect(pasted.defaultPrevented).toBe(false)
    const dropped = dropFiles(torrents(2), other)
    expect(dropped.defaultPrevented).toBe(true)
    expect(screen.queryByRole('dialog', { name: 'Add torrents' })).toBeNull()
    expect(document.querySelectorAll('dialog[open]')).toHaveLength(1)
  })
  it('shows no drop veil over another dialog', () => {
    mount()
    otherOpen()
    drag('dragenter', ['Files'])
    expect(document.querySelector('.dropveil')).toBeNull()
  })
})

describe('the drop veil', () => {
  it('goes away on dragend, and on a dragover that carries no files', () => {
    mount()
    drag('dragenter', ['Files'])
    expect(document.querySelector('.dropveil')).toBeTruthy()
    act(() => void document.dispatchEvent(new Event('dragend', { bubbles: true })))
    expect(document.querySelector('.dropveil')).toBeNull()
    drag('dragenter', ['Files'])
    expect(document.querySelector('.dropveil')).toBeTruthy()
    drag('dragover', ['text/plain'])
    expect(document.querySelector('.dropveil')).toBeNull()
  })
})

describe('what goes on the list', () => {
  it('lists a non-torrent dropped directly as skipped, and never sends it', async () => {
    mount()
    dropFiles([file('a.torrent'), file('photos.zip')])
    await screen.findByText('1 file')
    expect(within(dialog()).getByText('photos.zip')).toBeTruthy()
    expect(within(dialog()).getByText('Skipped: Not a .torrent file')).toBeTruthy()
    await send()
    expect(FakeXHR.all[0].body!.getAll('files')).toHaveLength(1)
  })
  it('takes files and folders from the pickers', async () => {
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    await userEvent.upload(within(dialog()).getByLabelText('Torrent files', { selector: 'input' }), [file('a.torrent'), file('b.torrent', 1)])
    await screen.findByText('2 files')
    await userEvent.upload(within(dialog()).getByLabelText('A folder of torrent files', { selector: 'input' }), [file('c.torrent', 2), file('c.nfo', 3)])
    await screen.findByText('3 files')
    expect(screen.getByText(/1 other file in the folders was skipped/)).toBeTruthy()
  })
  it('fills the links from pasted text, keeping magnets and web links and counting the rest', async () => {
    mount()
    const ev = paste('magnet:?xt=urn:btih:aaa https://x.example/y.torrent hello\nftp://z')
    expect(ev.defaultPrevented).toBe(true)
    const box = await screen.findByLabelText<HTMLTextAreaElement>('Links and magnets')
    expect(box.value).toContain('magnet:?xt=urn:btih:aaa')
    expect(screen.getByText(/2 pieces of that text aren't a magnet or web link/)).toBeTruthy()
    await send()
    expect(FakeXHR.all[0].body!.get('links')).toBe('magnet:?xt=urn:btih:aaa\nhttps://x.example/y.torrent')
  })
  it('ignores a paste with no links, and leaves a paste into a field to the field', async () => {
    mount()
    paste('just some words')
    expect(screen.queryByRole('dialog')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    const box = within(dialog()).getByLabelText<HTMLTextAreaElement>('Links and magnets')
    const ev = paste('magnet:?xt=urn:btih:bbb', box)
    expect(ev.defaultPrevented).toBe(false) // the field handles its own paste: nothing is added twice
    expect(box.value).toBe('')
  })
  it('takes a file off the list and clears it', async () => {
    await openWith(torrents(3))
    await userEvent.click(screen.getByRole('button', { name: 'Take Show.1.torrent off the list' }))
    await screen.findByText('2 files')
    await userEvent.click(screen.getByRole('button', { name: 'Clear the list' }))
    expect(screen.queryByText('2 files')).toBeNull()
  })
  it('tells the person before sending when the files are too big for one request', async () => {
    mount()
    const big = Array.from({ length: 6 }, (_, i) => file(`big${i}.torrent`, i, 3))
    for (const f of big) Object.defineProperty(f, 'size', { value: 100 * 1024 * 1024 })
    dropFiles(big)
    await screen.findByText('6 files')
    expect(within(dialog()).getByText(/add up to .* and Agos takes 512\.0 MB at a time/)).toBeTruthy()
    await send()
    expect(FakeXHR.all).toHaveLength(0)
  })
})

describe('sending', () => {
  it('sends 300 dropped files as one request with 300 parts, with the label and the start choice', async () => {
    await openWith(torrents(300))
    // only the first rows are in the page
    expect(dialog().querySelectorAll('.pv').length).toBeLessThan(30) // a window of rows, not 300
    await userEvent.type(within(dialog()).getByLabelText('Label (optional)'), 'Films')
    await userEvent.click(within(dialog()).getByRole('checkbox', { name: 'Start right away' }))
    await send()
    expect(FakeXHR.all).toHaveLength(1)
    const body = FakeXHR.all[0].body!
    expect(body.getAll('files')).toHaveLength(300)
    expect(body.get('label')).toBe('Films')
    expect(body.get('start')).toBe('false')
    expect(body.get('links')).toBeNull()
  })
  it('cannot be submitted twice, shows progress at once, and keeps focus in the dialog', async () => {
    await openWith(torrents(5))
    await send()
    expect(within(dialog()).getByRole('progressbar', { name: 'Sending' })).toBeTruthy()
    await send()
    await userEvent.type(submitBtn(), '{Enter}')
    expect(FakeXHR.all).toHaveLength(1)
    act(() => FakeXHR.all[0].progress(1024, 4096))
    expect(within(dialog()).getByText(/1\.0 KB of 4\.0 KB/)).toBeTruthy()
    expect(dialog().contains(document.activeElement)).toBe(true)
  })
  it('asks before closing while sending, and a close stops the request', async () => {
    await openWith(torrents(2))
    await send()
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Close' }))
    expect(within(dialog()).getByText(/Stop sending\?/)).toBeTruthy()
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Keep sending' }))
    expect(FakeXHR.all[0].aborted).toBe(false)
    await userEvent.keyboard('{Escape}') // Escape asks too
    expect(dialog()).toBeTruthy()
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Stop and close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(FakeXHR.all[0].aborted).toBe(true)
  })
  it('stays open when the browser closes it anyway during a send, and asks again', async () => {
    // Chrome lets a second Escape through even though the first cancel was prevented.
    await openWith(torrents(2))
    await send()
    expect(dialog().hasAttribute('closedby')).toBe(false)
    await userEvent.keyboard('{Escape}')
    expect(within(dialog()).getByText(/Stop sending\?/)).toBeTruthy()
    expect(dialog().getAttribute('closedby')).toBe('none') // Escape does nothing while it has asked
    act(() => dialog().close()) // what the second Escape does in Chrome
    expect(dialog().hasAttribute('open')).toBe(true)
    expect(within(dialog()).getByText(/Stop sending\?/)).toBeTruthy()
    expect(FakeXHR.all[0].aborted).toBe(false)
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Stop and close' }))
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(FakeXHR.all[0].aborted).toBe(true)
  })
  it('lets the browser close the dialog when nothing is being sent', async () => {
    await openWith(torrents(2))
    act(() => dialog().close())
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('remembers "Start right away" for the next time, and works with storage blocked', async () => {
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    await userEvent.click(within(dialog()).getByRole('checkbox', { name: 'Start right away' }))
    expect(localStorage.getItem('agos.add.start')).toBe('false')
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Close' }))
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    expect((within(dialog()).getByRole('checkbox', { name: 'Start right away' }) as HTMLInputElement).checked).toBe(false)
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Close' }))
    const get = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    const set = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked')
    })
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    await userEvent.click(within(dialog()).getByRole('checkbox', { name: 'Start right away' }))
    get.mockRestore()
    set.mockRestore()
  })
  it('says where it goes with no label, and offers the labels in use', async () => {
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    expect(within(dialog()).getByText(/With no label they go to rtorrent’s usual download folder and wait on Home as “no label yet”/)).toBeTruthy()
    await userEvent.click(within(dialog()).getByRole('button', { name: /^TV/ }))
    expect(within(dialog()).getByText('They will be labelled “TV”.')).toBeTruthy()
  })
})

describe('results', () => {
  it('lists results in order with counts, announces them, and keeps only the rows in view in the page', async () => {
    await openWith(torrents(120))
    await send()
    const rs = Array.from({ length: 120 }, (_, i) => result(i, i === 3 ? { outcome: 'already_here' } : i === 7 ? { outcome: 'failed', reason: 'Not a torrent file' } : {}))
    answer(rs)
    await screen.findByText('120 files')
    expect(within(dialog()).getByText('118 added · 1 already here · 1 couldn’t be added')).toBeTruthy()
    expect(dialog().querySelector('[role=status]')!.textContent).toBe('Added 118 of 120. 1 was already here. 1 couldn’t be added.')
    const names = () => [...dialog().querySelectorAll('.pv .pn p')].map((p) => p.textContent)
    expect(names().slice(0, 4)).toEqual(['Show.0.torrent', 'Show.1.torrent', 'Show.2.torrent', 'Show.3.torrent'])
    expect(names().length).toBeLessThan(30)
    expect(within(dialog()).getByText('Already here')).toBeTruthy()
    expect(within(dialog()).getByText('Not a torrent file')).toBeTruthy()
    // scrolling the box brings the rest in, and takes the first ones out
    const box = dialog().querySelector<HTMLElement>('.res')!
    box.scrollTop = ROW * 100
    act(() => void box.dispatchEvent(new Event('scroll')))
    expect(names()).toContain('Show.105.torrent')
    expect(names()).not.toContain('Show.0.torrent')
    expect(names().length).toBeLessThan(30)
    expect(dialog().querySelector('.pv[aria-posinset="106"]')).toBeTruthy()
  })
  it('shows the dropped file’s name, and the torrent’s own name beneath it when it differs', async () => {
    await openWith([file('Dropped.One.torrent', 1), file('Same.torrent', 2)])
    await send()
    answer([result(0, { name: 'Inside Name' }), result(1, { name: 'Same' })])
    await screen.findByText('2 files')
    const rows = [...dialog().querySelectorAll('.pv')].map((r) => [...r.querySelectorAll('.pn > *')].map((e) => e.textContent))
    expect(rows).toEqual([['Dropped.One.torrent', 'Inside Name'], ['Same.torrent']])
    expect(dialog().querySelector('[role=note]')).toBeNull()
  })
  it('maps links, which follow the files, by position', async () => {
    mount()
    dropFiles([file('A.torrent', 1)])
    await screen.findByText('1 file')
    await userEvent.type(within(dialog()).getByLabelText('Links and magnets'), 'magnet:?xt=urn:btih:abc')
    await send()
    answer([result(0, { name: 'A' }), result(1, { name: 'From the magnet' })])
    await screen.findByText('2 items')
    const rows = [...dialog().querySelectorAll('.pv')].map((r) => [...r.querySelectorAll('.pn > *')].map((e) => e.textContent))
    expect(rows).toEqual([['A.torrent'], ['magnet:?xt=urn:btih:abc', 'From the magnet']])
  })
  it('says plainly when the answer does not match what was sent, and shows the names as given', async () => {
    await openWith(torrents(3))
    await send()
    answer([result(0, { name: 'Only One' }), result(1, { name: '' })])
    await screen.findByText('2 files')
    expect(within(dialog()).getByRole('note').textContent).toMatch(/You sent 3 items and Agos answered for 2, so these are the names Agos gave, not matched to what you sent/)
    const rows = [...dialog().querySelectorAll('.pv')].map((r) => [...r.querySelectorAll('.pn > *')].map((e) => e.textContent))
    expect(rows).toEqual([['Only One'], ['Unnamed item']])
  })
  it('filters to the ones that were not added, with their reasons, and back', async () => {
    await openWith(torrents(10))
    await send()
    answer(Array.from({ length: 10 }, (_, i) => result(i, i === 2 ? { outcome: 'already_here' } : i === 5 ? { outcome: 'failed', reason: 'Not a torrent file' } : {})))
    await userEvent.click(await screen.findByRole('button', { name: 'Show the 2 that weren’t added' }))
    const rows = [...dialog().querySelectorAll('.pv')].map((r) => r.textContent)
    expect(rows).toEqual(['Show.2.torrentResult 2Already here', 'Show.5.torrentResult 5Not a torrent file'])
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Show all 10' }))
    expect(dialog().querySelectorAll('.pv')).toHaveLength(10)
  })
  it('has no filter when everything was added, stays until Done, and Add more keeps the label', async () => {
    await openWith(torrents(2))
    await userEvent.type(within(dialog()).getByLabelText('Label (optional)'), 'TV')
    await send()
    answer([result(0), result(1)])
    await screen.findByText('2 files')
    expect(within(dialog()).queryByRole('button', { name: /weren’t added/ })).toBeNull()
    expect(within(dialog()).getByText('Labelled “TV” · started right away')).toBeTruthy()
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Add more' }))
    expect(within(dialog()).queryByText('2 files')).toBeNull()
    expect((within(dialog()).getByLabelText('Label (optional)') as HTMLInputElement).value).toBe('TV')
    await userEvent.upload(within(dialog()).getByLabelText('Torrent files', { selector: 'input' }), [file('n.torrent', 5)])
    await send()
    answer2()
    await userEvent.click(await screen.findByRole('button', { name: 'Done' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })
  it('keeps the dialog open on a server error with the files listed, and a retry sends the same set', async () => {
    await openWith(torrents(4))
    await send()
    act(() => FakeXHR.all[0].reply(500, { error: 'Something went wrong.' }))
    const alert = await within(dialog()).findByRole('alert')
    expect(alert.textContent).toMatch(/Some of them may already have been added.*already here/)
    expect(within(dialog()).getByText('4 files')).toBeTruthy()
    expect(dialog().querySelectorAll('.pv')).toHaveLength(4)
    await userEvent.click(within(dialog()).getByRole('button', { name: 'Try again' }))
    expect(FakeXHR.all).toHaveLength(2)
    expect(FakeXHR.all[1].body!.getAll('files').map((f) => (f as File).name)).toEqual(FakeXHR.all[0].body!.getAll('files').map((f) => (f as File).name))
  })
  it('says an error once: the alert carries it and the status region stays quiet', async () => {
    await openWith(torrents(1))
    await send()
    act(() => FakeXHR.all[0].reply(500, { error: 'Something went wrong.' }))
    await within(dialog()).findByRole('alert')
    expect(dialog().querySelector('[role=status]')!.textContent).toBe('')
  })
  it('says a lost connection in a plain sentence', async () => {
    await openWith(torrents(1))
    await send()
    act(() => FakeXHR.all[0].fail())
    expect((await within(dialog()).findByRole('alert')).textContent).toMatch(/Couldn't reach Agos\. Check the connection and try again\. Some of them may already/)
  })
})
const answer2 = () => act(() => FakeXHR.all[1].reply(200, { results: [result(0)] }))

describe('accessibility', () => {
  it('has no serious axe violations in any state', async () => {
    mount()
    await userEvent.click(screen.getByRole('button', { name: 'Add torrents' }))
    expect(await seriousViolations(dialog())).toEqual([])
    dropFiles([...torrents(60), file('photos.zip')])
    await screen.findByText('60 files')
    expect(await seriousViolations(dialog())).toEqual([])
    await send()
    expect(await seriousViolations(dialog())).toEqual([])
    act(() => FakeXHR.all[0].reply(500, { error: 'Something went wrong.' }))
    await within(dialog()).findByRole('alert')
    expect(await seriousViolations(dialog())).toEqual([])
    await send()
    answer2Any()
    await screen.findByRole('button', { name: 'Done' })
    expect(await seriousViolations(dialog())).toEqual([])
    await userEvent.click(within(dialog()).getByRole('button', { name: /weren’t added/ }))
    expect(await seriousViolations(dialog())).toEqual([])
  })
})
function answer2Any() {
  act(() => FakeXHR.all[1].reply(200, { results: Array.from({ length: 61 }, (_, i) => result(i, i % 9 === 0 ? { outcome: 'already_here' } : i === 4 ? { outcome: 'failed', reason: 'Not a torrent file' } : {})) }))
}

describe('adding with no label', () => {
  const ask = () => within(dialog()).queryByRole('group', { name: 'Add with no label?' })
  it('asks first, sends nothing, and adds once that is confirmed', async () => {
    await openWith(torrents(2))
    expect(within(dialog()).getByText(/With no label they go/).className).toContain('nolabel')
    await userEvent.click(submitBtn())
    expect(FakeXHR.all.length).toBe(0)
    expect(within(ask()!).getByText(/They go to rtorrent’s usual download folder/)).toBeTruthy()
    expect(document.activeElement?.textContent).toBe('Choose a label') // the safe answer has the focus
    await userEvent.click(within(ask()!).getByRole('button', { name: 'Add without a label' }))
    expect(FakeXHR.all.length).toBe(1)
    expect(ask()).toBeNull()
  })
  it('goes back to the label field, and never asks once a label is there', async () => {
    await openWith(torrents(1))
    await userEvent.click(submitBtn())
    expect(within(ask()!).getByText(/It goes to rtorrent’s usual download folder/)).toBeTruthy()
    await userEvent.click(within(ask()!).getByRole('button', { name: 'Choose a label' }))
    expect(ask()).toBeNull()
    const field = within(dialog()).getByLabelText('Label (optional)')
    expect(document.activeElement).toBe(field)
    await userEvent.type(field, 'Movies')
    expect(within(dialog()).getByText('They will be labelled “Movies”.').className).not.toContain('nolabel')
    await userEvent.click(submitBtn())
    expect(ask()).toBeNull()
    expect(FakeXHR.all.length).toBe(1)
  })
  it('neither warns nor asks when no torrent has a label', async () => {
    await openWith(torrents(2), [torrent('a', { label: '' }), torrent('b', { label: '' })])
    expect(within(dialog()).getByText(/With no label they go/).className).not.toContain('nolabel')
    await userEvent.click(submitBtn())
    expect(ask()).toBeNull()
    expect(FakeXHR.all.length).toBe(1)
  })
  it('drops the question when a label is chosen while it is showing', async () => {
    await openWith(torrents(1))
    await userEvent.click(submitBtn())
    expect(ask()).not.toBeNull()
    await userEvent.type(within(dialog()).getByLabelText('Label (optional)'), 'TV')
    expect(ask()).toBeNull()
    expect(FakeXHR.all.length).toBe(0)
  })
})

describe('with qBittorrent', () => {
  it('names it where the dialog says what an unlabelled torrent does', async () => {
    mount(LABELLED, true)
    dropFiles(torrents(1))
    await screen.findByRole('dialog', { name: 'Add torrents' })
    expect(within(dialog()).getByText(/With no label they go to qBittorrent’s usual download folder and wait on Home as “no label yet”/)).toBeTruthy()
    expect(dialog().textContent).not.toMatch(/rtorrent/)
  })
})
