import { afterEach, describe, expect, it, vi } from 'vitest'
import cases from '../../../internal/rules/testdata/match_cases.json'
import { torrent } from '../test/fakes'
import { ApiError } from './api'
import { countMatches, describeSentence, EMPTY, hasCondition, matchesSentence, readText, runRule, shadowDay, shadowSentence, snoozeRule, type Sentence, type Shadow } from './saved'
import type { Torrent } from './types'

describe('matchesSentence matches the Go cases', () => {
  it.each(cases)('$name', (c) => {
    const t = { ...torrent('h'), ...c.torrent } as Torrent
    expect(matchesSentence(c.sentence as Sentence, t, c.now)).toBe(c.want)
  })
})

const s = (o: Partial<Sentence>): Sentence => ({ label: null, state: 'any', age: null, ratio: null, name: '', ...o })

describe('describeSentence says what Go says', () => {
  it.each<[string, Sentence, string]>([
    ['finished folded into age', s({ label: 'TV', state: 'finished', age: { clock: 'finished', op: 'more', n: 3, unit: 'weeks' } }), 'TV torrents that finished more than 3 weeks ago'],
    ['any', s({}), 'Torrents'],
    ['no label seeding ratio', s({ label: '', state: 'seeding', ratio: { op: 'atLeast', value: 2 } }), 'Torrents with no label that are seeding with a ratio of at least 2'],
    ['finished plus added', s({ label: 'Movies', state: 'finished', age: { clock: 'added', op: 'less', n: 1, unit: 'days' } }), 'Movies torrents that have finished, added less than 1 day ago'],
    ['problem name', s({ state: 'problem', name: 'rawr' }), 'Torrents that have a problem with "rawr" in the name'],
    ['stopped under ratio', s({ state: 'stopped', ratio: { op: 'under', value: 1.5 } }), 'Torrents that are stopped with a ratio under 1.5'],
    ['name with quote as typed', s({ name: 'a"b\\c' }), 'Torrents with "a"b\\c" in the name'],
    ['arriving', s({ state: 'arriving' }), 'Torrents that are arriving'],
    ['added only', s({ age: { clock: 'added', op: 'less', n: 2, unit: 'days' } }), 'Torrents added less than 2 days ago'],
    ['non-finished state with finished clock', s({ state: 'seeding', age: { clock: 'finished', op: 'more', n: 3, unit: 'weeks' } }), 'Torrents that are seeding, finished more than 3 weeks ago'],
  ])('%s', (_n, sen, want) => expect(describeSentence(sen)).toBe(want))
})

function reply(status: number, body: unknown) {
  const f = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }))
  vi.stubGlobal('fetch', f)
  return f
}
afterEach(() => vi.unstubAllGlobals())

describe('calls', () => {
  it('readText rejects with the server sentence on a 422', async () => {
    reply(422, { error: 'Can\'t work out "bigger than 5 GB".' })
    const err = await readText('bigger than 5 GB').catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(422)
    expect((err as ApiError).message).toBe('Can\'t work out "bigger than 5 GB".')
  })
  it('run and snooze send the card\'s fingerprint', async () => {
    const f = reply(202, { ids: ['1'], count: 1, skipped: 0 })
    await runRule(7, 'abc')
    expect(f.mock.calls[0][0]).toContain('/api/rules/7/run')
    expect(JSON.parse(f.mock.calls[0][1].body as string)).toEqual({ fingerprint: 'abc' })
    const g = reply(204, undefined)
    await snoozeRule(7, 'abc')
    expect(g.mock.calls[0][0]).toContain('/api/rules/7/snooze')
    expect(JSON.parse(g.mock.calls[0][1].body as string)).toEqual({ fingerprint: 'abc' })
  })
})

describe('countMatches', () => {
  const held = torrent('a', { label: 'Keep', size: 10, status: 'seeding' })
  const other = torrent('b', { label: 'TV', size: 5, status: 'seeding' })
  const any = { label: null, state: 'any', age: null, ratio: null, name: '' } as Sentence
  it('leaves held torrents out of a rule, ignoring case', () => {
    expect(countMatches([held, other], any, 'removeData', 'kEEp', 0)).toEqual({ count: 1, size: 5 })
  })
  it('keeps them in a plain filter', () => {
    expect(countMatches([held, other], any, '', 'Keep', 0)).toEqual({ count: 2, size: 15 })
  })
})

describe('shadowSentence', () => {
  const r = (o: Partial<Shadow>): Shadow => ({ since: 0, ready: true, picked: 5, removed: 5, stillHere: 0, missed: 0, ...o })
  const text = (o: Partial<Shadow>) => shadowSentence(r(o)).parts.map((p) => p.text).join('')
  it('is clean when nothing was picked and nothing missed', () => {
    expect(shadowSentence(r({ picked: 0, removed: 0 })).clean).toBe(true)
    expect(text({ picked: 0, removed: 0 })).toBe('In its first week it picked nothing. Nothing was removed that it had not picked.')
  })
  it('uses the singular and the plural', () => {
    expect(text({ picked: 0, removed: 0, missed: 1 })).toBe('In its first week it picked nothing. 1 was removed that it had not picked.')
    expect(text({ picked: 0, removed: 0, missed: 3 })).toBe('In its first week it picked nothing. 3 were removed that it had not picked.')
    expect(text({ picked: 1, removed: 1 })).toBe('In its first week it picked 1 torrent and it was removed. Nothing was removed that it had not picked.')
    expect(text({ picked: 1, removed: 0, stillHere: 1, missed: 1 })).toBe('In its first week it picked 1 torrent. 0 were removed, 1 is still here two days after being picked, and 1 was removed that it had not picked.')
    expect(text({ picked: 2, removed: 1, stillHere: 1 })).toBe('In its first week it picked 2 torrents. 1 was removed, 1 is still here two days after being picked, and nothing was removed that it had not picked.')
    expect(text({ picked: 9, removed: 8, missed: 2 })).toBe('In its first week it picked 9 torrents. 8 were removed, and 2 were removed that it had not picked.')
  })
  it('is clean by the pass mark even when some picks are not removed yet', () => {
    const w = shadowSentence(r({ picked: 10, removed: 7 }))
    expect(w.clean).toBe(true)
    expect(w.parts.map((p) => p.text).join('')).toBe('In its first week it picked 10 torrents. 7 were removed. Nothing was removed that it had not picked.')
  })
  it('marks the numbers that open a list', () => {
    expect(shadowSentence(r({ stillHere: 2, missed: 1 })).parts.filter((p) => p.list).map((p) => p.list)).toEqual(['stillHere', 'missed'])
  })
})

describe('shadowDay', () => {
  it('counts whole days plus one, up to 7', () => {
    expect(shadowDay(1000, 1000)).toBe(1)
    expect(shadowDay(1000, 1000 + 2 * 86400 + 5)).toBe(3)
    expect(shadowDay(1000, 1000 + 40 * 86400)).toBe(7)
  })
})

describe('hasCondition matches Go Sentence.HasCondition', () => {
  it.each<[string, Sentence, boolean]>([
    ['nothing', EMPTY, false],
    ['a state', { ...EMPTY, state: 'finished' }, true],
    ['a label', { ...EMPTY, label: 'TV' }, true],
    ['no label', { ...EMPTY, label: '' }, true],
    ['an age', { ...EMPTY, age: { clock: 'added', op: 'more', n: 1, unit: 'days' } }, true],
    ['a ratio', { ...EMPTY, ratio: { op: 'atLeast', value: 1 } }, true],
    ['a name', { ...EMPTY, name: 'Foo' }, true],
  ])('%s', (_, s, want) => {
    expect(hasCondition(s)).toBe(want)
  })
})
