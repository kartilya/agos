import { Link } from 'wouter'
import { clock } from '../lib/format'
import { arrivingOrder } from '../lib/home'
import { progress } from '../lib/filter'
import { useLabelTone, useLiveValue, useTorrents } from '../lib/live'
import { initial } from '../lib/status'
import type { Torrent } from '../lib/types'

/** Downloads shown on Home; the rest are one link away. */
const SHOWN = 5

const nowSec = () => Math.floor(Date.now() / 1000)

/** "lands 1:36 PM", "lands tomorrow"-style text from a landing time; no rate gives no time. */
export function landsText(lands: number | null, now = nowSec()): string {
  if (lands === null) return 'Waiting for peers'
  const days = Math.floor((lands - now) / 86400)
  return days >= 1 ? `lands in ${days} d` : `lands ${clock(lands)}`
}

/** The downloading torrents, in the order they will land. Re-derived only when the list changes. */
let shared: { src: readonly Torrent[]; at: number; out: ReturnType<typeof arrivingOrder> } | null = null
/** How long a worked-out list is reused if the torrents have not changed; landing times drift by less than this. */
const REUSE_SECONDS = 15

/** One list for every part of Home that wants it: worked out once per change of the torrents, not once per reader. */
function arrivingShared(torrents: readonly Torrent[], t: number) {
  if (!shared || shared.src !== torrents || t - shared.at >= REUSE_SECONDS) shared = { src: torrents, at: t, out: arrivingOrder(torrents, t) }
  return shared.out
}
export function useArrivingList() {
  return arrivingShared(useTorrents(), nowSec())
}

function Row({ t, lands }: { t: Torrent; lands: number | null }) {
  const tone = useLabelTone()
  const p = Math.floor(progress(t) * 100)
  return (
    <li className="arr">
      <div className="n">
        <span className="av" style={{ background: tone(t.label) }} aria-hidden="true">
          {initial(t.name)}
        </span>
        <Link href={`/torrents/${t.hash}`} className="rowlink">
          <b>{t.name}</b>
        </Link>
        <span className="when">
          {p}% · {landsText(lands)}
        </span>
      </div>
      <span className="bar a wide" aria-hidden="true">
        <i style={{ width: `${p}%` }} />
      </span>
    </li>
  )
}

/** Downloads on their way, closest to done first. Reads the live stream, so it works without /api/home. */
export function Arriving() {
  const loaded = useLiveValue((l) => l.loaded)
  const connected = useLiveValue((l) => l.connected)
  const list = useArrivingList()
  const head = list.slice(0, SHOWN)
  return (
    <section className="card" aria-labelledby="arr-h">
      <div className="hd">
        <h2 id="arr-h">Arriving</h2>
        <span className="hint">Fuller bar means closer</span>
        <span className="r">
          <span className="live">
            <i className={`dot ${connected ? 'a' : 'w'}`} aria-hidden="true" />
            {connected ? 'Live' : 'Reconnecting'}
          </span>
        </span>
      </div>
      {!loaded ? (
        <div className="sk" aria-hidden="true">
          <span className="sk-line w70" />
          <span className="sk-line w70" />
        </div>
      ) : list.length === 0 ? (
        <p className="hint quiet">Nothing is arriving. Use Add torrents to start one.</p>
      ) : (
        <>
          <ul className="arr-list">
            {head.map(({ t, lands }) => (
              <Row key={t.hash} t={t} lands={lands} />
            ))}
          </ul>
          <Link href="/torrents?filter=arriving" className="more">
            {list.length > head.length ? `See all ${list.length.toLocaleString()} arriving` : 'Open in Torrents'}
          </Link>
        </>
      )}
    </section>
  )
}
