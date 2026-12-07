import { describe, expect, it } from 'vitest'
import { torrent } from '../test/fakes'
import { cachedSilentTrackers, silentNotice, silentTrackers, trackerSentence, trackerSilent } from './tracker'

describe('trackerSentence', () => {
  it('unregistered torrent', () => {
    expect(trackerSentence('Tracker: [Failure reason "Unregistered torrent"]')).toEqual({
      text: 'The tracker no longer lists this torrent.',
      detail: 'Tracker: [Failure reason "Unregistered torrent"]',
    })
  })
  it('timed out', () => {
    expect(trackerSentence('Tracker: [Timeout was reached]')).toEqual({ text: "The tracker isn't answering.", detail: 'Tracker: [Timeout was reached]' })
    expect(trackerSentence('Tracker: [Connection timed out]').text).toBe("The tracker isn't answering.")
  })
  it('could not connect', () => {
    expect(trackerSentence('Tracker: [Could not connect to server]').text).toBe("The tracker isn't answering.")
    expect(trackerSentence('Tracker: [Connection refused]').text).toBe("The tracker isn't answering.")
  })
  it("an error page where the tracker's answer should be", () => {
    expect(trackerSentence('Tracker: [Could not parse bencoded data: example.org | 502: Bad gateway]').text).toBe("The tracker isn't answering.")
  })
  it('any other failure reason names the reason', () => {
    expect(trackerSentence('Tracker: [Failure reason "Your ratio is too low"]')).toEqual({
      text: 'The tracker refused: Your ratio is too low',
      detail: 'Tracker: [Failure reason "Your ratio is too low"]',
    })
  })
  it('anything else is a plain sentence, with the tracker\'s own words as detail', () => {
    expect(trackerSentence('Tracker: [Something odd]')).toEqual({ text: 'The tracker reported a problem.', detail: 'Tracker: [Something odd]' })
  })
  it('an empty message gives nothing', () => {
    expect(trackerSentence('')).toEqual({ text: '', detail: null })
  })
})

describe('trackers that are not answering', () => {
  const t = (hash: string, tracker: string, message = '', active = true) => torrent(hash, { tracker, message, active })
  const down = 'Tracker: [Timed out]'

  it('names a tracker when half or more of its running torrents cannot reach it', () => {
    const list = [t('a', 'one.example', down), t('b', 'one.example', down), t('c', 'one.example', 'Tracker: [Could not parse bencoded data: one.example | 502: Bad gateway]'), t('d', 'one.example'), t('e', 'two.example')]
    expect(silentTrackers(list)).toEqual([{ host: 'one.example', torrents: 3 }])
  })
  it('does not for a few slow announces among many that work', () => {
    const list = [t('a', 'one.example', down), t('b', 'one.example', down), t('c', 'one.example', down), ...Array.from({ length: 4 }, (_, i) => t(`ok${i}`, 'one.example'))]
    expect(silentTrackers(list)).toEqual([])
  })
  it('does not for one or two torrents, for stopped ones, or for a refusal', () => {
    expect(silentTrackers([t('a', 'one.example', down), t('b', 'one.example', down)])).toEqual([])
    expect(silentTrackers([t('a', 'one.example', down, false), t('b', 'one.example', down, false), t('c', 'one.example', down, false)])).toEqual([])
    const refused = 'Tracker: [Failure reason "Unregistered torrent"]'
    expect(silentTrackers([t('a', 'one.example', refused), t('b', 'one.example', refused), t('c', 'one.example', refused)])).toEqual([])
    expect(trackerSilent('Tracker: [Failure reason "Request timed out, try later"]')).toBe(false)
  })
  it('keeps the same list while nothing in it changed', () => {
    const first = cachedSilentTrackers([t('a', 'one.example', down), t('b', 'one.example', down), t('c', 'one.example', down)])
    const again = cachedSilentTrackers([t('a', 'one.example', down), t('b', 'one.example', down), t('c', 'one.example', down)])
    expect(again).toBe(first)
  })
  it('says who, how many wait, and that nothing is needed', () => {
    expect(silentNotice([])).toBeNull()
    expect(silentNotice([{ host: 'one.example', torrents: 5412 }])).toEqual({
      who: "The tracker one.example isn't answering.",
      rest: `${(5412).toLocaleString()} torrents are waiting for it and will announce again by themselves. There's nothing you need to do.`,
    })
    expect(silentNotice([{ host: 'one.example', torrents: 5 }, { host: 'two.example', torrents: 3 }])?.who).toBe("2 trackers aren't answering: one.example and two.example.")
    expect(silentNotice([1, 2, 3, 4].map((n) => ({ host: `t${n}.example`, torrents: 3 })))?.who).toBe("4 trackers aren't answering, t1.example among them.")
  })
})

describe('rtorrent 0.16 two-family messages', () => {
  const both = 'Tracker: [v6 : Timeout was reached  |  v4 : Timeout was reached]'
  const mixed = 'Tracker: [v6 : Timeout was reached  |  v4 : Failure reason "Unregistered torrent"]'
  it('reads two timeouts as a silent tracker', () => {
    expect(trackerSilent(both)).toBe(true)
    expect(trackerSentence(both).text).toBe("The tracker isn't answering.")
  })
  it('reads a refusal on one family as the tracker\'s answer', () => {
    expect(trackerSilent(mixed)).toBe(false)
    expect(trackerSentence(mixed).text).not.toBe("The tracker isn't answering.")
  })
})
