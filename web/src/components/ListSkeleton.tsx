import type { Layout } from '../lib/layout'

/** The shape of the list while the first snapshot is on its way. */
export function ListSkeleton({ layout }: { layout: Layout }) {
  const n = layout === 'cards' ? 4 : 9
  return (
    <div className={`skeleton ${layout}`} aria-busy="true" role="status" aria-label="Loading torrents">
      {Array.from({ length: n }, (_, i) => (
        <div key={i} className="sk-row" aria-hidden="true">
          <span className="sk-av" />
          <span className="sk-line" style={{ width: `${70 - ((i * 13) % 35)}%` }} />
          <span className="sk-line short" />
        </div>
      ))}
    </div>
  )
}
