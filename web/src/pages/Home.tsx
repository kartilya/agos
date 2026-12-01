// Home: what happened today and what needs the person. Automation first, so
// "Waiting for you" is where the eye lands. The live parts (waiting, arriving)
// come from the stream; the day's numbers, disks and week from /api/home.
import { memo } from 'react'
import { Arriving, useArrivingList } from '../components/Arriving'
import { StatCard, StatSkeleton } from '../components/StatCard'
import { Today } from '../components/Today'
import { Waiting } from '../components/Waiting'
import { Week, WeekSkeleton } from '../components/Week'
import { ago, bytes, clock, rate } from '../lib/format'
import { useClient } from '../lib/client'
import { fullestDisk, startOfDay, type HomeBody } from '../lib/home'
import { needsYou, useLiveValue } from '../lib/live'
import { useHomeBody, useMinute, useToday, type Fetched } from '../lib/useHome'

const n = (k: number) => k.toLocaleString()
const NO_WEEK: NonNullable<HomeBody['week']> = []

/** Today's counts. The server counts them exactly from the browser's midnight; they are never worked out from the (capped) rows. */
export function exactCounts(home: Fetched<HomeBody>): { added: number; finished: number } | null {
  return home.state === 'ready' ? home.data.today : null
}

/** "N added and M finished since midnight". */
export function sinceMidnight(home: Fetched<HomeBody>): string | null {
  const c = exactCounts(home)
  return c ? `${n(c.added)} added and ${n(c.finished)} finished since midnight` : null
}

function WaitingStat() {
  const loaded = useLiveValue((l) => l.loaded)
  const rawAttention = useLiveValue((l) => l.attention)
  const reason = useLiveValue((l) => l.reason)
  const attention = needsYou(rawAttention, reason)
  if (!loaded) return <StatSkeleton />
  const oldest = attention.reduce((m, a) => (a.since > 0 && (m === 0 || a.since < m) ? a.since : m), 0)
  return (
    <StatCard icon="hour" label="Waiting for you" value={n(attention.length)} note={attention.length === 0 ? 'Nothing needs you.' : oldest ? `Oldest waiting ${ago(oldest).replace(' ago', '')}` : undefined} />
  )
}

function ArrivingStat() {
  const loaded = useLiveValue((l) => l.loaded)
  const totals = useLiveValue((l) => l.totals)
  const list = useArrivingList()
  if (!loaded) return <StatSkeleton />
  const last = list.reduce((m, a) => (a.lands !== null && a.lands > m ? a.lands : m), 0)
  const note =
    totals.downloading === 0 ? 'Nothing arriving' : totals.downRate > 0 ? `${rate(totals.downRate)}${last ? ` · last one lands ${clock(last)}` : ''}` : 'Waiting for peers'
  return <StatCard icon="down" label="Arriving now" value={n(totals.downloading)} note={note} href="/torrents?filter=arriving" />
}

function DiskStat({ home }: { home: Fetched<HomeBody> }) {
  if (home.state === 'loading') return <StatSkeleton />
  const disks = home.state === 'ready' ? (home.data.disks ?? []) : []
  const d = fullestDisk(disks)
  if (!d || d.state === 'unknown' || d.total <= 0) {
    return <StatCard icon="disk" label="Disk" value="—" note={home.state === 'failed' ? "Couldn't read the disk space" : d ? 'Not measured lately' : 'No disk is being watched'} />
  }
  const [num, unit] = bytes(d.free).split(' ')
  const others = disks.length - 1
  return (
    <StatCard icon="disk" label="Disk" value={num} unit={`${unit} free`} note={`${d.usedPercent}% of ${bytes(d.total)} used${others > 0 ? ` · and ${others} other ${others === 1 ? 'disk' : 'disks'}` : ''}`}>
      <span className={`bar wide ${d.state === 'low' ? 'w' : ''}`} aria-hidden="true">
        <i style={{ width: `${d.usedPercent}%` }} />
      </span>
    </StatCard>
  )
}

const Stats = memo(function Stats({ home }: { home: Fetched<HomeBody> }) {
  const added = exactCounts(home)
  const { can } = useClient()
  return (
    <div className={can.disks ? 'grid stats' : 'grid stats three'}>
      {added ? (
        <StatCard icon="bolt" label="Added today" value={n(added.added)} note={`${n(added.finished)} finished`} href="/torrents?added=today" />
      ) : home.state === 'failed' ? (
        <StatCard icon="bolt" label="Added today" value="—" note="Couldn't load" />
      ) : (
        <StatSkeleton />
      )}
      <WaitingStat />
      <ArrivingStat />
      {can.disks && <DiskStat home={home} />}
    </div>
  )
})

export const Home = memo(function Home() {
  const { can } = useClient()
  const now = useMinute()
  // The browser's midnight, as a number: it moves on by itself when the local day changes.
  const since = startOfDay(now).getTime() / 1000
  const [home, retryHome] = useHomeBody(since)
  const [today, retryToday] = useToday(since)
  const sentence = sinceMidnight(home)
  const week = home.state === 'ready' ? (home.data.week ?? NO_WEEK) : null
  return (
    <div className="home">
      <p className="lede">
        {sentence ?? <span className="sk-line w40 inline" aria-hidden="true" />}
      </p>
      {home.state === 'failed' && (
        <div className="notice-inline" role="alert">
          <p>Couldn't load today's numbers, {can.disks ? 'the disk or ' : ''}the week. What is arriving and what needs you below is still live.</p>
          <button type="button" className="btn sm" onClick={retryHome}>
            Try again
          </button>
        </div>
      )}
      <Stats home={home} />
      {/* Two columns: Today, Arriving and This week stack on the left; Waiting for you runs down the right. */}
      <div className="grid body">
        <Today today={today} now={now} exact={exactCounts(home)} onRetry={retryToday} />
        <Waiting />
        <Arriving />
        {week ? <Week days={week} /> : home.state === 'failed' ? <Week days={null} /> : <WeekSkeleton />}
      </div>
    </div>
  )
})
