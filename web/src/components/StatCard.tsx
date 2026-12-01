import type { ReactNode } from 'react'
import { Link } from 'wouter'
import { Icon, type IconName } from '../app/icons'

/** One number with its label and a line of context. `children` is an optional bar under them. With `href` the whole card is one link, named by its label. */
export function StatCard({ icon, label, value, unit, note, href, children }: { icon: IconName; label: string; value: ReactNode; unit?: string; note?: ReactNode; href?: string; children?: ReactNode }) {
  return (
    <div className={href ? 'card stat go' : 'card stat'} role="group" aria-label={label}>
      <p className="l">
        <span className="tile-ic" aria-hidden="true">
          <Icon name={icon} />
        </span>
        {href ? (
          <Link href={href} className="rowlink">
            {label}
          </Link>
        ) : (
          label
        )}
      </p>
      <p className="val">
        <b>{value}</b>
        {unit && <small>{unit}</small>}
      </p>
      {children}
      {note && <p className="s">{note}</p>}
    </div>
  )
}

export function StatSkeleton() {
  return (
    <div className="card stat sk" aria-hidden="true">
      <span className="sk-line w40" />
      <span className="sk-line big" />
      <span className="sk-line w70" />
    </div>
  )
}
