import { describe, expect, it } from 'vitest'
import { trackerSentence } from './tracker'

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
