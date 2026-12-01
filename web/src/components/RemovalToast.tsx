import { useEffect, useRef, useState } from 'react'
import { useLiveValue } from '../lib/live'
import { countRemoval, doneText, useRemoval, type Removal } from '../lib/removal'
import { useToast } from './Toasts'

/**
 * Says "Removed 77 torrents." in a toast when a big removal (or stop) finishes, on whatever screen
 * the person is by then. The row on Home shows the count while it runs, but a run takes minutes and
 * its last line is gone in seconds. Draws nothing.
 */
export function RemovalToast() {
  const removal = useRemoval()
  const pending = useLiveValue((l) => l.pending)
  const settled = useLiveValue((l) => l.settled)
  const toast = useToast()
  const told = useRef<Removal | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const p = removal ? countRemoval(removal, pending, settled, now) : null
  const over = !!p && p.finished >= p.total
  useEffect(() => {
    if (!removal || !p) return
    if (over) {
      if (told.current === removal) return
      told.current = removal
      toast({ text: doneText(p, removal.verb), tone: p.failed > 0 ? 'bad' : 'ok' })
      return
    }
    // The clock only matters for an id the stream never mentioned, which is counted after a grace.
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- p is derived from the other three
  }, [removal, over, toast])
  return null
}
