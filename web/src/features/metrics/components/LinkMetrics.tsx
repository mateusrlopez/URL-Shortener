import { useId, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react'
import { useEvents, useRankings, useSeries, useSummary } from '../hooks/useMetrics'
import { usePart } from '../hooks/usePart'
import { count, dayMonth } from '../utils/format'
import { totalOf } from '../utils/series'
import { ChartCard } from './ChartCard'
import { RankingCards } from './Rankings'
import { Visits } from './Visits'

export interface LinkMetricsProps {
  owner: string
  linkId: string
  onGone: () => void
}

// Around a part that a retry may leave with nothing to show: the focus that is
// in it when it goes is moved to `to`, and not dropped on the body.
function Removable({ to, children }: { to: RefObject<HTMLElement | null>; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null)

  useLayoutEffect(() => {
    const element = box.current!
    const target = to
    // Runs while the part is still on the page.
    return () => {
      if (element.contains(document.activeElement)) {
        target.current?.focus()
      }
    }
  }, [to])

  return (
    <div ref={box} className="contents">
      {children}
    </div>
  )
}

// The last 30 days, with the chart and the rankings, and the individual visits.
// Each request fails and is retried on its own.
export function LinkMetrics({ owner, linkId, onGone }: LinkMetricsProps) {
  const series = useSeries(owner, linkId, 'day')
  const chart = useRef<HTMLDivElement>(null)
  const days = usePart(series, onGone, chart)
  const rankings = useRankings(owner, linkId)
  const events = useEvents(owner, linkId)
  // Read by the sentence too: its clock gives the dates before the series does.
  const now = useSummary(owner, linkId).data?.now
  const recent = useId()
  const summary = useRef<HTMLElement>(null)

  const points = series.data
  const total = points && totalOf(points)
  // With no visits in the 30 days, one sentence replaces the chart and the
  // rankings. The list may still have some: then it shows.
  const none = total === 0
  // A list that failed stays while it is tried again, which clears its error.
  const failed = events.errorUpdateCount > 0 && !events.data
  const listed = !none || failed || !!events.data?.pages.some((page) => page.items.length > 0)

  let range = ''
  if (points?.length) {
    range = `${dayMonth(points[0].start)} to ${dayMonth(points[points.length - 1].start)}`
  } else if (now) {
    const today = Date.parse(now)
    range = `${dayMonth(new Date(today - 29 * 86_400_000).toISOString())} to ${dayMonth(now)}`
  }

  return (
    <div className="flex flex-col gap-4">
      <section ref={summary} tabIndex={-1} aria-labelledby={recent} className="mt-5 flex flex-col gap-1">
        <h2 id={recent}>Last 30 days</h2>
        {/* The total is that of the series, and of no other answer. */}
        <p className="min-h-12 sm:min-h-6">
          {total === undefined ? (
            // Nothing to say yet: the line keeps its height.
            range && `From ${range}, in UTC.`
          ) : (
            <>
              {total === 0 ? 'No visits' : <strong className="font-semibold tabular-nums">{count(total)} {total === 1 ? 'visit' : 'visits'}</strong>} from {range}, in UTC.
            </>
          )}
        </p>
      </section>
      {!none && (
        <Removable to={summary}>
          <ChartCard owner={owner} linkId={linkId} days={{ data: points, part: days }} place={chart} onGone={onGone} />
          <RankingCards query={rankings} onGone={onGone} />
        </Removable>
      )}
      {listed && (
        <Removable to={summary}>
          <section className="flex flex-col gap-4">
            <div className="mt-5 flex flex-col gap-1">
              <h2>Individual visits</h2>
              <p className="text-muted">
                Newest first. Part of each IP address is hidden. Visits are kept for about 30 days.
              </p>
            </div>
            <Visits query={events} onGone={onGone} />
          </section>
        </Removable>
      )}
    </div>
  )
}
