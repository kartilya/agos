import { useId, useState } from 'react'
import { Icon } from '../app/icons'
import { DEFAULT_COLUMNS, OPTIONAL } from '../lib/columns'
import { SORT_LABELS, type SortKey } from '../lib/filter'

/**
 * The button that chooses the table's columns, and its panel of tick boxes.
 * Name, status and progress always show, so they are not listed. Without the
 * Popover API neither shows, and the table keeps its usual columns.
 */
export function ColumnChooser({ chosen, onChange }: { chosen: readonly SortKey[]; onChange: (keys: readonly SortKey[]) => void }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const usual = chosen.length === DEFAULT_COLUMNS.length && DEFAULT_COLUMNS.every((k) => chosen.includes(k))
  return (
    <>
      {/* The toolbar is short of room, so the button is its icon; the name is for screen readers and the tooltip. */}
      <button type="button" className="round flat colbtn" popoverTarget={id} aria-label="Columns" title="Choose columns">
        <Icon name="columns" />
      </button>
      {/* Filled before it shows (beforetoggle), so it never opens empty. */}
      <div id={id} popover="auto" className="colpanel" role="group" aria-label="Columns to show" onBeforeToggle={(e) => setOpen(e.newState === 'open')}>
        {open && (
          <>
            <ul>
              {OPTIONAL.map((c) => (
                <li key={c.key}>
                  <label>
                    <input
                      type="checkbox"
                      checked={chosen.includes(c.key)}
                      onChange={(e) => onChange(e.target.checked ? [...chosen, c.key] : chosen.filter((k) => k !== c.key))}
                    />
                    {SORT_LABELS[c.key]}
                  </label>
                </li>
              ))}
            </ul>
            <button type="button" className="linkbtn" disabled={usual} onClick={() => onChange(DEFAULT_COLUMNS)}>
              Back to the usual columns
            </button>
          </>
        )}
      </div>
    </>
  )
}
