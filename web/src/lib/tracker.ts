// rtorrent hands over whatever text the tracker sent. Turn the cases people meet
// into a plain sentence and keep the original as smaller detail.

export interface TrackerText {
  /** What to show first. */
  text: string
  /** The tracker's own words; null only for an empty message. */
  detail: string | null
}

const UNREGISTERED = /unregistered|not registered|torrent not found|unknown torrent/i
const NO_ANSWER = /timed? ?out|time-out|could not connect|couldn'?t connect|unable to connect|connection (refused|failed|reset)|no route to host|name or service not known|could not resolve|failed to resolve|could not parse bencoded data/i
const REFUSED = /failure reason\s*[:=]?\s*["'“]([^"'”]+)["'”]/i

export function trackerSentence(raw: string): TrackerText {
  const m = raw.trim()
  if (!m) return { text: '', detail: null }
  if (UNREGISTERED.test(m)) return { text: 'The tracker no longer lists this torrent.', detail: m }
  if (NO_ANSWER.test(m)) return { text: "The tracker isn't answering.", detail: m }
  const refused = REFUSED.exec(m)
  if (refused) return { text: `The tracker refused: ${refused[1].trim()}`, detail: m }
  return { text: 'The tracker reported a problem.', detail: m }
}
