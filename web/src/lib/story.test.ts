import { describe, expect, it } from 'vitest'
import { STORY_KINDS, storySentence } from './story'

const s = (kind: string, detail = '') => storySentence({ kind, detail })

describe('storySentence', () => {
  it('error: a plain sentence', () => {
    expect(s('error', 'boom')).toBe('Had a problem')
  })
  it('added: names the label, never prints it bare', () => {
    expect(s('added', 'TV')).toBe('Added to Agos with the label TV')
    expect(s('added', '')).toBe('Added to Agos')
  })
  it('finished: the detail is a byte count and is formatted', () => {
    expect(s('finished', '1610612736')).toBe('Finished downloading, 1.5 GB')
    expect(s('finished', '1610612736')).not.toContain('1610612736')
    expect(s('finished', '')).toBe('Finished downloading')
    expect(s('finished', '0')).toBe('Finished downloading')
    expect(s('finished', 'oops')).toBe('Finished downloading')
  })
  it('labelled: a new label, or a cleared one', () => {
    expect(s('labelled', 'Movies')).toBe('Labelled Movies')
    expect(s('labelled', '')).toBe('Label cleared')
  })
  it('moved: says where', () => {
    expect(s('moved', '/vault/TV/Show')).toBe('Moved to /vault/TV/Show')
    expect(s('moved', '')).toBe('Moved to its new folder')
  })
  it('move_failed: carries the reason', () => {
    expect(s('move_failed', 'The disk is full.')).toBe("Couldn't move it. The disk is full.")
    expect(s('move_failed', '')).toBe("Couldn't move it")
  })
  it('removed: says what happened to the files', () => {
    expect(s('removed', 'files kept')).toBe('Removed, files kept')
    expect(s('removed', 'files deleted')).toBe('Removed, and its files deleted')
    expect(s('removed', 'anything else')).toBe('Removed')
  })
  it('removed by a rule keeps the rule\'s name', () => {
    expect(s('removed', 'files deleted, by the rule "Old TV"')).toBe('Removed, and its files deleted, by the rule "Old TV"')
    expect(s('removed', 'files kept, by the rule "Old TV"')).toBe('Removed, files kept, by the rule "Old TV"')
  })
  it('stopped by a rule', () => {
    expect(s('stopped', 'by the rule "Old TV"')).toBe('Stopped by the rule "Old TV"')
    expect(STORY_KINDS).toContain('stopped')
  })
  it('a follow grabbed it, or could not', () => {
    expect(s('grabbed', 'Severance · the usual best copy')).toBe('Grabbed by a follow. Severance · the usual best copy')
    expect(s('grab_failed', '')).toBe("Couldn't get it")
  })
  it('an unknown kind gets a safe sentence and none of its detail', () => {
    const out = s('teleported', 'secret detail 123')
    expect(out).toBe('Something happened to it')
    expect(out).not.toContain('secret')
  })
})
