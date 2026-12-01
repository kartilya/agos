import { Icon } from '../app/icons'
import type { HealthRow } from '../lib/health'

/** Health: a few plain checks. A row that is wrong is tinted and says so in words, not by colour alone. */
export function Health({ rows }: { rows: readonly HealthRow[] }) {
  const bad = rows.filter((r) => r.warn).length
  return (
    <section aria-labelledby="health-h" className="health">
      <h2>
        <span id="health-h">Health</span>
        <em className={bad ? 'bad' : ''}>{bad ? `${bad} needs attention` : 'All good'}</em>
      </h2>
      <ul className="chks">
        {rows.map((r) => (
          <li key={r.id} className="chk" data-row={r.id} data-warn={r.warn ? '' : undefined}>
            <span className="ck">
              <Icon name={r.warn ? 'warn' : 'check'} />
            </span>
            <div>
              <b>{r.label}</b>
              <span>
                {r.warn && <span className="sr-only">Needs attention: </span>}
                {r.text}
              </span>
              {r.detail && <small className="raw">{r.detail}</small>}
            </div>
          </li>
        ))}
      </ul>
    </section>
  )
}
