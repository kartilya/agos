// Saved filters and rules: the sentence a person builds, how the browser
// matches it (the same cases as internal/rules/testdata/match_cases.json), and
// the calls to /api/saved and /api/rules. The browser only filters and
// previews; the server decides what a rule picks and acts.
import { api, json } from './api'
import type { Torrent } from './types'

export type SentenceState = 'any' | 'finished' | 'seeding' | 'stopped' | 'arriving' | 'problem'
export type RuleAction = '' | 'removeData' | 'remove' | 'stop'
export interface Age {
  clock: 'finished' | 'added'
  op: 'more' | 'less'
  n: number
  unit: 'days' | 'weeks' | 'months'
}
export interface Ratio {
  op: 'atLeast' | 'under'
  value: number
}
/** internal/rules/sentence.go: Sentence. label null is any label; '' is no label. */
export interface Sentence {
  label: string | null
  state: SentenceState
  age: Age | null
  ratio: Ratio | null
  name: string
}
/** internal/api/saved.go: savedBody */
export interface Saved {
  id: number
  name: string
  sentence: Sentence
  action: RuleAction
  enabled: boolean
  created: number
  text: string
  count: number
  size: number
  /** A rule's first week against what was removed; null for a filter. */
  shadow: Shadow | null
}
/** internal/api/saved.go: the shadow week's report. */
export interface Shadow {
  since: number
  ready: boolean
  picked: number
  removed: number
  stillHere: number
  missed: number
}
/** One torrent behind a shadow number. */
export interface RulePick {
  hash: string
  name: string
  size: number
  picked: number
  gone: number
}
/** internal/api/saved.go: parseSaved's answer */
export interface Read {
  sentence: Sentence
  action: RuleAction
  text: string
  count: number
  size: number
}

export const EMPTY: Sentence = { label: null, state: 'any', age: null, ratio: null, name: '' }

/** Whether the sentence narrows the list at all (Go: Sentence.HasCondition). */
export function hasCondition(s: Sentence): boolean {
  return s.label !== null || s.state !== 'any' || s.age !== null || s.ratio !== null || s.name !== ''
}

const DAY = 86400
const UNIT_SECONDS: Record<Age['unit'], number> = { days: DAY, weeks: 7 * DAY, months: 30 * DAY }

function stateMatches(state: SentenceState, t: Torrent): boolean {
  switch (state) {
    case 'any': return true
    case 'finished': return t.complete && !t.hashing
    case 'seeding': return t.status === 'seeding'
    case 'stopped': return t.status === 'stopped'
    case 'arriving': return t.status === 'downloading' || t.status === 'checking'
    case 'problem': return t.status === 'error'
  }
}

function ageMatches(a: Age, t: Torrent, now: number): boolean {
  const ts = a.clock === 'finished' ? t.finished : t.added
  if (!ts) return false
  const limit = a.n * UNIT_SECONDS[a.unit]
  return a.op === 'more' ? now - ts > limit : now - ts < limit
}

/** internal/rules: Match. A rule's hold label is the server's business, so it is not here. */
export function matchesSentence(s: Sentence, t: Torrent, now: number): boolean {
  if (s.label !== null && s.label.toLowerCase() !== t.label.toLowerCase()) return false
  if (!stateMatches(s.state, t)) return false
  if (s.age && !ageMatches(s.age, t, now)) return false
  if (s.ratio) {
    if (s.ratio.op === 'atLeast' ? !(t.ratio >= s.ratio.value) : !(t.ratio < s.ratio.value)) return false
  }
  if (s.name !== '' && !t.name.toLowerCase().includes(s.name.toLowerCase())) return false
  return true
}

/** What a saved item matches now. A rule (action set) leaves out torrents with the hold label, compared case-insensitively; a plain filter keeps them. */
export function countMatches(torrents: readonly Torrent[], sentence: Sentence, action: RuleAction, holdLabel: string, now: number): { count: number; size: number } {
  const hold = holdLabel.toLowerCase()
  let count = 0
  let size = 0
  for (const t of torrents) {
    if (action !== '' && hold !== '' && t.label.toLowerCase() === hold) continue
    if (matchesSentence(sentence, t, now)) {
      count++
      size += t.size
    }
  }
  return { count, size }
}

/** internal/rules: Describe, word for word. */
export function describeSentence(s: Sentence): string {
  let out = s.label === null ? 'Torrents' : s.label === '' ? 'Torrents with no label' : `${s.label} torrents`
  const folded = s.state === 'finished' && s.age?.clock === 'finished'
  const stateWords =
    s.state === 'seeding' ? 'that are seeding'
    : s.state === 'stopped' ? 'that are stopped'
    : s.state === 'arriving' ? 'that are arriving'
    : s.state === 'problem' ? 'that have a problem'
    : s.state === 'finished' && !folded ? 'that have finished'
    : ''
  if (stateWords) out += ` ${stateWords}`
  if (s.age) {
    const unit = s.age.n === 1 ? s.age.unit.replace(/s$/, '') : s.age.unit
    const span = `${s.age.op} than ${s.age.n} ${unit} ago`
    out += folded ? ` that finished ${span}` : stateWords ? `, ${s.age.clock} ${span}` : ` ${s.age.clock} ${span}`
  }
  if (s.ratio) out += ` with a ratio ${s.ratio.op === 'atLeast' ? 'of at least' : 'under'} ${s.ratio.value}`
  if (s.name !== '') out += ` with "${s.name}" in the name`
  return out
}

export const ACTION_TEXT: Record<Exclude<RuleAction, ''>, string> = {
  removeData: 'Remove them and delete their files',
  remove: 'Remove them and keep the files',
  stop: 'Stop them',
}

export async function listSaved(): Promise<Saved[]> {
  return (await api<{ saved: Saved[] }>('/api/saved')).saved
}

export function createSaved(body: { name: string; sentence: Sentence; action: RuleAction; enabled?: boolean }): Promise<Saved> {
  return api<Saved>('/api/saved', json('POST', body))
}

export function updateSaved(id: number, body: { name: string; sentence: Sentence; action: RuleAction; enabled: boolean }): Promise<Saved> {
  return api<Saved>(`/api/saved/${id}`, json('PUT', body))
}

export async function deleteSaved(id: number): Promise<void> {
  await api<void>(`/api/saved/${id}`, { method: 'DELETE' })
}

/** Reads typed text with the server's fixed vocabulary. A 422 rejects with the sentence naming the words it can't read. */
export function readText(text: string): Promise<Read> {
  return api<Read>('/api/saved/parse', json('POST', { text }))
}

/** The fingerprint is the one on the card: the server acts only if the rule still matches that list. */
export function runRule(id: number, fingerprint: string): Promise<{ ids: string[]; count: number; skipped: number }> {
  return api(`/api/rules/${id}/run`, json('POST', { fingerprint }))
}

export async function snoozeRule(id: number, fingerprint: string): Promise<void> {
  await api<void>(`/api/rules/${id}/snooze`, json('POST', { fingerprint }))
}

export function ruleShadow(id: number): Promise<{ report: Shadow; stillHere: RulePick[]; missed: RulePick[] }> {
  return api(`/api/rules/${id}/shadow`)
}

/** Whole days since the rule was made, plus one, never past 7. */
export function shadowDay(since: number, now: number): number {
  return Math.min(7, Math.max(0, Math.floor((now - since) / DAY)) + 1)
}

export type ShadowPart = { text: string; list?: 'stillHere' | 'missed' }

const num = (n: number) => n.toLocaleString()

/** The week's report as sentence parts; a part with `list` is a number the owner can open. */
export function shadowSentence(r: Shadow): { clean: boolean; parts: ShadowPart[] } {
  const torrentsWord = (n: number) => `${num(n)} ${n === 1 ? 'torrent' : 'torrents'}`
  const missed: ShadowPart =
    r.missed > 0
      ? { text: `${num(r.missed)} ${r.missed === 1 ? 'was' : 'were'} removed that it had not picked`, list: 'missed' }
      : { text: 'Nothing was removed that it had not picked' }
  if (r.picked === 0) {
    const first: ShadowPart = { text: 'In its first week it picked nothing.' }
    return r.missed === 0
      ? { clean: true, parts: [{ text: `${first.text} ${missed.text}.` }] }
      : { clean: false, parts: [{ text: `${first.text} ` }, missed, { text: '.' }] }
  }
  if (r.stillHere === 0 && r.missed === 0 && r.removed === r.picked) {
    const every = r.picked === 1 ? 'it was removed' : 'every one was removed'
    return { clean: true, parts: [{ text: `In its first week it picked ${torrentsWord(r.picked)} and ${every}. ${missed.text}.` }] }
  }
  const parts: ShadowPart[] = [{ text: `In its first week it picked ${torrentsWord(r.picked)}. ${num(r.removed)} ${r.removed === 1 ? 'was' : 'were'} removed` }]
  if (r.stillHere > 0) {
    parts.push({ text: ', ' })
    parts.push({ text: `${num(r.stillHere)} ${r.stillHere === 1 ? 'is' : 'are'} still here two days after being picked`, list: 'stillHere' })
    parts.push({ text: ', and ' })
    if (r.missed === 0) missed.text = 'nothing was removed that it had not picked'
  } else {
    parts.push(r.missed > 0 ? { text: ', and ' } : { text: '. ' })
  }
  parts.push(missed, { text: '.' })
  return { clean: r.stillHere === 0 && r.missed === 0, parts }
}
