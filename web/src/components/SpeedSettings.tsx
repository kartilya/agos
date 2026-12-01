// The two speed limits the client has for everything it receives and sends.
import { useEffect, useId, useState } from 'react'
import { api, ApiError, json } from '../lib/api'
import { useClient } from '../lib/client'
import { Group, Row, SaveField } from './SettingsParts'

/** internal/api/limits.go: limitsBody. KiB a second; 0 is no limit. */
export interface Limits {
  down: number
  up: number
  /** What Agos last set, or null if the limits were never set here. */
  kept: { down: number; up: number } | null
}

/** internal/api/limits.go: maxLimitKB. */
const MAX = 1_000_000
const why = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.')
const words = (kb: number) => (kb === 0 ? 'no limit' : `${kb.toLocaleString()} KiB/s`)

export function limitProblem(v: string): string | null {
  const t = v.trim()
  if (!/^\d+$/.test(t)) return 'Enter a whole number. 0 means no limit.'
  if (Number(t) > MAX) return `The most is ${MAX.toLocaleString()} KiB/s.`
  return null
}

export function SpeedSettings() {
  const { name: clientName, kind } = useClient()
  const [limits, setLimits] = useState<Limits | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const [tries, setTries] = useState(0)
  const [down, setDown] = useState<string | null>(null)
  const [up, setUp] = useState<string | null>(null)
  const [again, setAgain] = useState<'idle' | 'sending' | string>('idle')
  const ids = { down: useId(), up: useId(), hint: useId() }
  useEffect(() => {
    let current = true
    api<Limits>('/api/limits').then(
      // Anything that is not the two numbers is treated as no answer.
      (l) => current && (typeof l?.down === 'number' && typeof l?.up === 'number' ? (setFailed(null), setLimits({ ...l, kept: l.kept ?? null })) : setFailed('Agos couldn’t read the speed limits.')),
      (e: unknown) => current && setFailed(why(e)),
    )
    return () => {
      current = false
    }
  }, [tries])

  if (!limits) {
    return (
      <Group title="Speed limits">
        {failed ? (
          // Not an alert: nobody asked for this yet, and it must not interrupt the rest of the page.
          <div className="inline-fail" role="status">
            <p>{failed}</p>
            <button
              type="button"
              className="btn sm"
              onClick={() => {
                setFailed(null)
                setTries((n) => n + 1)
              }}
            >
              Try again
            </button>
          </div>
        ) : (
          <div className="sk" role="status" aria-label="Loading the speed limits">
            <span className="sk-line w70" />
            <span className="sk-line w40" />
          </div>
        )}
      </Group>
    )
  }

  const put = async (next: { down: number; up: number }): Promise<string | null> => {
    try {
      setLimits(await api<Limits>('/api/limits', json('PUT', next)))
      return null
    } catch (e) {
      return why(e)
    }
  }
  // rtorrent forgets its limits when it restarts, and the server sets them
  // again within a minute. Until then, or when they were changed somewhere
  // else (the only way for another client), say what it has now and offer the
  // ones set here back, without claiming why.
  const kept = limits.kept
  const forgot = kept !== null && (kept.down !== limits.down || kept.up !== limits.up)

  return (
    <Group title="Speed limits">
      <Row icon="arrowDown" title="Download limit" desc={`The most ${clientName} receives. 0 means no limit.`} id={ids.down} stack>
        <SaveField
          id="limit-down"
          label="Download limit, in KiB a second"
          hidden
          inputMode="numeric"
          suffix="KiB/s"
          value={down ?? String(limits.down)}
          saved={String(limits.down)}
          onChange={setDown}
          check={limitProblem}
          describedBy={ids.hint}
          save={async (v) => {
            const err = await put({ down: Number(v), up: limits.up })
            if (!err) setDown(null)
            return err
          }}
        />
      </Row>
      <Row icon="arrowUp" title="Upload limit" desc={`The most ${clientName} sends. 0 means no limit.`} id={ids.up} stack>
        <SaveField
          id="limit-up"
          label="Upload limit, in KiB a second"
          hidden
          inputMode="numeric"
          suffix="KiB/s"
          value={up ?? String(limits.up)}
          saved={String(limits.up)}
          onChange={setUp}
          check={limitProblem}
          describedBy={ids.hint}
          save={async (v) => {
            const err = await put({ down: limits.down, up: Number(v) })
            if (!err) setUp(null)
            return err
          }}
        />
      </Row>
      <p id={ids.hint} className="gwhy hint">
        These cover every torrent together. A whole number of KiB a second; 1,024 is 1 MiB a second.{kind === 'rtorrent' && ` ${clientName} forgets them when it restarts, and Agos sets them again within a minute.`}
      </p>
      {forgot && (
        <div className="inline-fail" role="status">
          <p>
            {clientName} now has {words(limits.down)} down and {words(limits.up)} up. The limits set here were {words(kept.down)} down and {words(kept.up)} up.
          </p>
          <button
            type="button"
            className="btn sm"
            disabled={again === 'sending'}
            onClick={async () => {
              setAgain('sending')
              const err = await put(kept)
              setAgain(err ?? 'idle')
            }}
          >
            {again === 'sending' ? 'Setting…' : 'Set them again'}
          </button>
          {again !== 'idle' && again !== 'sending' && (
            <p className="error" role="alert">
              {again}
            </p>
          )}
        </div>
      )}
    </Group>
  )
}
