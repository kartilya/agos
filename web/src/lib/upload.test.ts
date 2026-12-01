import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, setUnauthorizedHandler } from './api'
import { buildForm, collectDrop, countOutcomes, fileKey, fromPicker, isTorrentName, mergeFiles, mergeSkipped, nameResults, parseLinks, reasonText, screenBatch, sendAdd, sizeProblem, MAX_REQUEST, MAX_TORRENT_FILE } from './upload'
import { FakeXHR } from '../test/xhr'

const file = (name: string, size = 3, at = 1) => new File([new Uint8Array(size)], name, { lastModified: at })

describe('names and links', () => {
  it('keeps only .torrent names, in any case', () => {
    expect(['a.torrent', 'B.TORRENT', 'c.torrent.txt', 'torrent', 'x.Torrent'].filter(isTorrentName)).toEqual(['a.torrent', 'B.TORRENT', 'x.Torrent'])
  })
  it('keeps magnets and web links from pasted text and counts the rest', () => {
    const text = 'magnet:?xt=urn:btih:aaa\nhttps://a.example/x.torrent   see this ftp://nope http://b.example/y\n\nMAGNET:?xt=urn:btih:bbb magnet:?xt=urn:btih:aaa'
    const r = parseLinks(text)
    expect(r.links).toEqual(['magnet:?xt=urn:btih:aaa', 'https://a.example/x.torrent', 'http://b.example/y', 'MAGNET:?xt=urn:btih:bbb'])
    expect(r.ignored).toBe(3) // "see", "this", "ftp://nope"
  })
  it('knows a repeated file by name, size and last change', () => {
    const a = file('a.torrent', 3, 1)
    const { list, repeats } = mergeFiles([a], [file('a.torrent', 3, 1), file('a.torrent', 4, 1), file('a.torrent', 3, 2), file('b.torrent')])
    expect(list.map(fileKey)).toHaveLength(4)
    expect(repeats).toBe(1)
  })
})

describe('reading a drop', () => {
  const entryFile = (f: File) => ({ isFile: true, isDirectory: false, name: f.name, file: (ok: (f: File) => void) => ok(f) })
  /** A folder whose reader hands back `perBatch` entries at a time, then nothing. */
  const entryDir = (name: string, children: unknown[], perBatch = 100) => ({
    isFile: false,
    isDirectory: true,
    name,
    createReader: () => {
      let at = 0
      return {
        readEntries: (ok: (e: unknown[]) => void) => {
          const part = children.slice(at, at + perBatch)
          at += perBatch
          ok(part)
        },
      }
    },
  })
  const item = (entry: unknown, f: File | null = null) => ({ kind: 'file', getAsFile: () => f, webkitGetAsEntry: () => entry as never })

  it('reads every batch from readEntries, walks nested folders and counts what is not a torrent', async () => {
    const torrents = Array.from({ length: 250 }, (_, i) => file(`t${i}.torrent`))
    const nested = entryDir('sub', [entryFile(file('deep.TORRENT')), entryFile(file('notes.txt'))])
    const top = entryDir('top', [...torrents.map(entryFile), entryFile(file('cover.jpg')), nested])
    const b = await collectDrop({ items: [item(top)] })
    expect(b.files).toHaveLength(251)
    expect(b.otherCount).toBe(2)
    expect(b.skipped).toEqual([])
  })
  it('lists a non-torrent dropped directly as skipped, with the reason', async () => {
    const ok = file('x.torrent')
    const zip = file('photos.zip')
    const b = await collectDrop({ items: [item(entryFile(ok), ok), item(entryFile(zip), zip), { kind: 'string', getAsFile: () => null }] })
    expect(b.files).toEqual([ok])
    expect(b.skipped).toEqual([{ name: 'photos.zip', reason: 'Not a .torrent file' }])
  })
  it('takes every entry before its first await (the browser empties the drop after the handler)', () => {
    const calls: string[] = []
    const items = [item(entryDir('d', []))]
    items[0].webkitGetAsEntry = () => {
      calls.push('entry')
      return entryDir('d', []) as never
    }
    void collectDrop({ items })
    expect(calls).toEqual(['entry'])
  })
  it('falls back to the file list when the browser gives no items', async () => {
    const b = await collectDrop({ files: [file('a.torrent'), file('b.txt')] })
    expect(b.files).toHaveLength(1)
    expect(b.skipped).toHaveLength(1)
  })
  it('sorts a folder pick: other files are counted, not listed', () => {
    const b = fromPicker([file('a.torrent'), file('b.nfo')], true)
    expect(b).toMatchObject({ otherCount: 1, skipped: [] })
    expect(fromPicker([file('b.nfo')], false).skipped).toHaveLength(1)
  })
})

describe('what cannot be read', () => {
  const failing = (name: string) => ({ isFile: true, isDirectory: false, name, file: (_ok: unknown, fail: (e: unknown) => void) => fail(new Error('denied')) })
  const okFile = (f: File) => ({ isFile: true, isDirectory: false, name: f.name, file: (ok: (f: File) => void) => ok(f) })
  const dirOf = (children: unknown[], failAfter = false) => ({
    isFile: false,
    isDirectory: true,
    name: 'd',
    createReader: () => {
      let n = 0
      return {
        readEntries: (ok: (e: unknown[]) => void, fail: (e: unknown) => void) => {
          if (n++ === 0) return ok(children)
          if (failAfter) return fail(new Error('later batch'))
          ok([])
        },
      }
    },
  })
  const item = (entry: unknown) => ({ kind: 'file', getAsFile: () => null, webkitGetAsEntry: () => entry as never })
  it('counts a file() that fails inside a folder, and keeps the rest', async () => {
    const b = await collectDrop({ items: [item(dirOf([failing('x.torrent'), okFile(file('ok.torrent')), failing('y.torrent')]))] })
    expect(b.files).toHaveLength(1)
    expect(b.unreadable).toBe(2)
  })
  it('counts a readEntries that fails, and keeps the entries read before it', async () => {
    const b = await collectDrop({ items: [item(dirOf([okFile(file('ok.torrent'))], true))] })
    expect(b.files).toHaveLength(1)
    expect(b.unreadable).toBe(1)
  })
  it('counts a dropped file the browser gives no File for', async () => {
    const b = await collectDrop({ items: [{ kind: 'file', getAsFile: () => null, webkitGetAsEntry: () => null }] })
    expect(b.unreadable).toBe(1)
  })
})

describe('what is too big, and what is repeated', () => {
  it('moves a file over 128 MiB to the skipped list with its reason, and keeps the rest', () => {
    const big = file('big.torrent')
    Object.defineProperty(big, 'size', { value: MAX_TORRENT_FILE + 1 })
    const edge = file('edge.torrent')
    Object.defineProperty(edge, 'size', { value: MAX_TORRENT_FILE })
    const b = screenBatch({ files: [big, edge], skipped: [], otherCount: 0, unreadable: 0 })
    expect(b.files).toEqual([edge])
    expect(b.skipped).toEqual([{ name: 'big.torrent', reason: 'Too big: over 128.0 MB' }])
  })
  it('lists a skipped name once', () => {
    const z = { name: 'a.zip', reason: 'Not a .torrent file' }
    expect(mergeSkipped([z], [z, { name: 'b.zip', reason: 'Not a .torrent file' }]).map((s) => s.name)).toEqual(['a.zip', 'b.zip'])
  })
  it('measures the links in bytes, not characters', () => {
    const one = 'magnet:?dn=' + 'é'.repeat(300_000) // 300,000 characters, 600,000 bytes
    expect(sizeProblem([], [one, one], (n) => String(n))).toMatch(/links add up to more than/)
    expect(sizeProblem([], [one], (n) => String(n))).toBeNull()
  })
})

describe('naming the results', () => {
  const r = (name: string): never => ({ name, hash: 'h', outcome: 'added', reason: '' }) as never
  it('names each result for what was sent, with the torrent’s name beneath when it differs', () => {
    const { rows, matched } = nameResults(['a.torrent', 'b.torrent', 'magnet:?x'], [r('Alpha'), r('b'), r('From magnet')])
    expect(matched).toBe(true)
    expect(rows.map((x) => [x.main, x.detail])).toEqual([['a.torrent', 'Alpha'], ['b.torrent', undefined], ['magnet:?x', 'From magnet']])
  })
  it('does not map by guess when the counts differ', () => {
    const { rows, matched } = nameResults(['a.torrent', 'b.torrent', 'c.torrent'], [r('Only'), r('')])
    expect(matched).toBe(false)
    expect(rows.map((x) => [x.main, x.detail])).toEqual([['Only', undefined], ['Unnamed item', undefined]])
  })
})

describe('the request', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    FakeXHR.all = []
    setUnauthorizedHandler(null)
  })
  const form = () => buildForm({ files: [file('a.torrent'), file('b.torrent')], links: ['magnet:?xt=urn:btih:aaa', 'https://x.example/y'], label: ' TV ', start: false })

  it('puts files, links, label and start in one multipart body', () => {
    const f = form()
    expect(f.getAll('files')).toHaveLength(2)
    expect((f.getAll('files')[0] as File).name).toBe('a.torrent')
    expect(f.get('links')).toBe('magnet:?xt=urn:btih:aaa\nhttps://x.example/y')
    expect(f.get('label')).toBe('TV')
    expect(f.get('start')).toBe('false')
  })
  it('POSTs once with the X-Agos header and reads the results', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const seen: number[][] = []
    const p = sendAdd(form(), { onProgress: (l, t) => seen.push([l, t]) })
    const x = FakeXHR.all[0]
    expect(FakeXHR.all).toHaveLength(1)
    expect([x.method, x.url, x.headers['X-Agos']]).toEqual(['POST', '/api/torrents', '1'])
    x.progress(5, 10)
    x.reply(200, { results: [{ name: 'A', hash: 'h', outcome: 'added', reason: '' }] })
    expect(await p).toHaveLength(1)
    expect(seen).toEqual([[5, 10]])
  })
  it('turns an error body into the server’s sentence, a lost connection into a plain one, and a 401 into sign-in', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const p1 = sendAdd(form())
    FakeXHR.all[0].reply(413, { error: 'That request is too large: 512 MB at most.' })
    await expect(p1).rejects.toMatchObject({ status: 413, message: 'That request is too large: 512 MB at most.' })
    const p2 = sendAdd(form())
    FakeXHR.all[1].fail()
    await expect(p2).rejects.toMatchObject({ status: 0, message: "Couldn't reach Agos. Check the connection and try again." })
    const out = vi.fn()
    setUnauthorizedHandler(out)
    const p3 = sendAdd(form())
    FakeXHR.all[2].reply(401, { error: 'Sign in.' })
    await expect(p3).rejects.toBeInstanceOf(ApiError)
    expect(out).toHaveBeenCalled()
  })
  it('stops when aborted', async () => {
    vi.stubGlobal('XMLHttpRequest', FakeXHR)
    const ac = new AbortController()
    const p = sendAdd(form(), { signal: ac.signal })
    ac.abort()
    await expect(p).rejects.toMatchObject({ name: 'AbortError' })
  })
})

describe('limits and wording', () => {
  it('says before sending when the files cannot go in one request, and why', () => {
    const big = { size: 300 * 1024 * 1024, name: 'a', lastModified: 1 } as File
    const msg = sizeProblem([big, { ...big }], [], (n) => `${Math.round(n / 1048576)} MB`)
    expect(msg).toMatch(/600 MB.*512 MB at a time/)
    expect(sizeProblem([big], [], String)).toBeNull()
    expect(MAX_REQUEST).toBe(512 * 1024 * 1024)
  })
  it('counts 300 ordinary torrent files as fine', () => {
    const files = Array.from({ length: 300 }, (_, i) => ({ size: 60_000, name: `${i}.torrent`, lastModified: i }) as File)
    expect(sizeProblem(files, [], String)).toBeNull()
  })
  it('counts outcomes and words reasons plainly', () => {
    const r = (outcome: 'added' | 'already_here' | 'failed', reason = '') => ({ name: 'n', hash: 'h', outcome, reason })
    expect(countOutcomes([r('added'), r('added'), r('failed', 'x')])).toEqual({ added: 2, already_here: 0, failed: 1 })
    expect(reasonText(r('already_here'))).toBe('Already here')
    expect(reasonText(r('failed', 'Too large for rtorrent'))).toBe('Too big for rtorrent to load')
    expect(reasonText(r('failed', 'Too large for qBittorrent'))).toBe('Too big for qBittorrent to load')
    expect(reasonText(r('failed', 'Not a torrent file'))).toBe('Not a torrent file')
  })
})
