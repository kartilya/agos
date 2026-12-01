import { describe, expect, it } from 'vitest'
import { ACTIVITY_FILTERS, filterFromSearch, mergeRows, newerThan, rowText, searchFor, stamp } from './activity'
import type { ActivityRow } from './types'

const r = (id: number, o: Partial<ActivityRow> = {}): ActivityRow => ({ id, at: 1000 + id, kind: 'finished', hash: 'a'.repeat(40), name: `T${id}`, detail: '', ...o })

describe('the filters', () => {
  it('read and write the address, and an unknown one means everything', () => {
    expect(filterFromSearch('?show=problems').kinds).toEqual(['move_failed', 'grab_failed', 'error', 'rtorrent_down', 'rtorrent_up'])
    expect(filterFromSearch('?show=nonsense').id).toBe('all')
    expect(filterFromSearch('').id).toBe('all')
    expect(searchFor(ACTIVITY_FILTERS[0])).toBe('')
    expect(searchFor(ACTIVITY_FILTERS[2])).toBe('?show=finished')
  })
  it('put each kind under one chip, and keep the chips to seven', () => {
    const all = ACTIVITY_FILTERS.flatMap((f) => f.kinds)
    expect(new Set(all).size).toBe(all.length)
    expect(ACTIVITY_FILTERS.length).toBeLessThanOrEqual(7)
  })
})

describe('what a row says', () => {
  it('says what a followed show grabbed and what it could not get', () => {
    const g = rowText(r(1, { kind: 'grabbed', name: 'Severance.S03E06.2160p', detail: 'Severance · the usual best copy' }))
    expect([g.who, g.said, g.more, g.bad]).toEqual(['Grabbed', 'Severance.S03E06.2160p', 'Severance · the usual best copy', false])
    const f = rowText(r(2, { kind: 'grab_failed', name: 'Severance S03E06', detail: 'Severance · The tracker refused it' }))
    expect([f.who, f.said, f.more, f.bad]).toEqual(["Couldn't get", 'Severance S03E06', 'Severance · The tracker refused it', true])
  })
  it('says an import happened, detail after', () => {
    const t = rowText(r(1, { kind: 'imported', name: '', detail: '58 shows, paused' }))
    expect([t.who, t.more]).toEqual(['Brought over from ruTorrent', '58 shows, paused'])
  })
  it('files grabbed and imported under one chip and a failed grab under problems', () => {
    expect(ACTIVITY_FILTERS.find((x) => x.id === 'grabbed')?.kinds).toEqual(['grabbed', 'imported'])
    expect(ACTIVITY_FILTERS.find((x) => x.id === 'problems')?.kinds).toContain('grab_failed')
  })
  it('never prints the detail as it came for a move that failed', () => {
    const t = rowText(r(1, { kind: 'move_failed', detail: 'The folder is full.' }))
    expect(t.said).toBe("couldn't be moved")
    expect(t.more).toBe('The folder is full.')
    expect(t.bad).toBe(true)
  })
  it('turns a tracker message into a sentence on an error', () => {
    const t = rowText(r(1, { kind: 'error', detail: 'Tracker: connection timed out' }))
    expect(t.said).toBe('had a problem')
    expect(t.more).toBe("The tracker isn't answering.")
    expect(t.more).not.toContain('timed out')
  })
  it('names rtorrent for the rows that belong to no torrent', () => {
    expect(rowText(r(1, { kind: 'rtorrent_up', name: '', detail: '' })).who).toBe('rtorrent')
    const down = rowText(r(2, { kind: 'rtorrent_down', name: '', detail: 'dial unix /run/x.sock: connect: no such file' }))
    expect(down.said).not.toContain('dial')
    expect(down.more).toBeNull()
  })
  it('reads an added row as added to Agos, with no claim it did not make', () => {
    expect(rowText(r(1, { kind: 'added', detail: 'Movies' })).said).toBe('added to Agos with the label Movies')
    expect(rowText(r(1, { kind: 'finished', detail: '1073741824' })).said).toBe('finished downloading, 1.0 GB')
  })
})

describe('joining pages', () => {
  it('keeps each ID once, newest first', () => {
    expect(mergeRows([r(5), r(3)], [r(4), r(3), r(1)]).map((x) => x.id)).toEqual([5, 4, 3, 1])
  })
  it('finds what is newer than the top', () => {
    expect(newerThan([r(9), r(8), r(7)], 8).map((x) => x.id)).toEqual([9])
  })
})

describe('stamp', () => {
  it('gives the time today and the date before', () => {
    const now = new Date(2026, 10, 25, 15, 0)
    expect(stamp(new Date(2026, 10, 25, 9, 5).getTime() / 1000, now)).toBe('9:05 AM')
    expect(stamp(new Date(2026, 10, 24, 9, 5).getTime() / 1000, now)).toBe('Nov 24, 9:05 AM')
  })
})

describe('the client rows for another client', () => {
  it('say its name; the kinds keep their identifiers', () => {
    expect(rowText(r(1, { kind: 'rtorrent_up', name: '', detail: '' }), 'qBittorrent').who).toBe('qBittorrent')
    expect(rowText(r(2, { kind: 'rtorrent_down', name: '', detail: '' }), 'qBittorrent').who).toBe('qBittorrent')
  })
})
