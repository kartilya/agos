import { useEffect, useState } from 'react'
import { api, ApiError } from './api'

export type Lazy<T> =
  | { state: 'waiting' }
  | { state: 'ok'; data: T }
  | { state: 'failed'; status: number; message: string }

/**
 * Fetch `path` once `wanted` is true (and stays true), and again on retry.
 * "waiting" covers both "not asked yet" and "asked, no answer yet": the screen
 * shows the shape of the answer in both.
 */
export function useLazy<T>(path: string, wanted: boolean): [Lazy<T>, () => void, (data: T) => void] {
  const [result, setResult] = useState<Lazy<T>>({ state: 'waiting' })
  const [tries, setTries] = useState(0)
  useEffect(() => {
    if (!wanted) return
    let current = true
    api<T>(path).then(
      (data) => current && setResult({ state: 'ok', data }),
      (err: unknown) => current && setResult({ state: 'failed', status: err instanceof ApiError ? err.status : 0, message: err instanceof ApiError ? err.message : 'Something went wrong.' }),
    )
    return () => {
      current = false
    }
  }, [path, wanted, tries])
  // The third is for a change whose answer is the new list: it replaces what is shown without asking again.
  return [result, () => { setResult({ state: 'waiting' }); setTries((n) => n + 1) }, (data) => setResult({ state: 'ok', data })]
}
