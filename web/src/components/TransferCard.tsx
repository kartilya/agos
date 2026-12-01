import { ago, bytes, eta, rate, ratio } from '../lib/format'
import { progress } from '../lib/filter'
import type { Torrent } from '../lib/types'

/** How much has arrived and how fast, and the numbers of this torrent. */
export function TransferCard({ t }: { t: Torrent }) {
  const p = Math.floor(progress(t) * 100)
  const arriving = !t.complete
  const lands = eta(t)
  return (
    <>
      <section className="card transfer" aria-labelledby="transfer-h">
        <div className="hd">
          <h2 id="transfer-h">{arriving ? 'Download' : 'Upload'}</h2>
          <span className="r">{bytes(t.size)}</span>
        </div>
        <div className="load">
          <div className="line">
            <b>{arriving ? `${bytes(t.done)} of ${bytes(t.size)}` : `${bytes(t.size)} complete`}</b>
            <span>{arriving ? (t.downRate > 0 ? rate(t.downRate) : 'Not moving') : t.upRate > 0 ? `${rate(t.upRate)} up` : 'Not sending'}</span>
          </div>
          <div className="route" role="progressbar" aria-label="Progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={p} aria-valuetext={`${p}%`}>
            <i style={{ width: `${p}%` }} />
          </div>
          <div className="eta">
            <b>{arriving ? (lands === '—' ? 'Waiting for peers' : `Lands ${lands}`) : t.status === 'stopped' ? 'Stopped' : 'Seeding'}</b>
            <span>{arriving ? `${p}%` : `ratio ${ratio(t.ratio, t.complete)}`}</span>
          </div>
          <dl className="ab">
            <div>
              <dt>Swarm</dt>
              <dd>{t.peers.toLocaleString()} {t.peers === 1 ? 'peer' : 'peers'}</dd>
            </div>
            <div>
              <dt>Your disk</dt>
              <dd>{t.dir}</dd>
            </div>
          </dl>
        </div>
      </section>
      <section className="card" aria-labelledby="this-h">
        <div className="hd">
          <h2 id="this-h">This torrent</h2>
        </div>
        <dl className="four">
          <div>
            <dt>Uploaded</dt>
            <dd>{bytes(t.upTotal)}</dd>
          </div>
          <div>
            <dt>Ratio</dt>
            <dd>{ratio(t.ratio, t.complete)}</dd>
          </div>
          <div>
            <dt>Added</dt>
            <dd>{ago(t.added)}</dd>
          </div>
          <div>
            <dt>Finished</dt>
            <dd>{t.finished > 0 ? ago(t.finished) : '—'}</dd>
          </div>
        </dl>
      </section>
    </>
  )
}
