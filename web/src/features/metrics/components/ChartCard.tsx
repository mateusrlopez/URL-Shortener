import { Component, lazy, Suspense, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import { errorMessage } from '../../../api/messages'
import { Card, ErrorState, IconButton, Loading, Toggle } from '../../../components/ui'
import { useSeries } from '../hooks/useMetrics'
import { usePart } from '../hooks/usePart'
import { dayMonth, visitCount } from '../utils/format'
import { byDay, dayBars, hourBars, totalOf, type Point } from '../utils/series'

// Recharts is loaded only where there is a chart.
const Plot = lazy(() => import('./Plot'))

const loading = <Loading place="fill" label="Loading the chart…" />

// Its message is narrower than the card.
function Failure(props: { message: string; pending?: boolean; onRetry: () => void }) {
  return (
    <div className="mx-auto h-full max-w-card">
      <ErrorState place="fill" {...props} />
    </div>
  )
}

// The code of the chart may fail to arrive, and only a new load of the page asks
// for it again.
class PlotBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }

  static getDerivedStateFromError() {
    return { failed: true }
  }

  render() {
    if (!this.state.failed) {
      return this.props.children
    }
    return (
      <Failure
        message={`Could not load the chart. ${errorMessage(undefined)}`}
        onRetry={() => window.location.reload()}
      />
    )
  }
}

export interface ChartCardProps {
  owner: string
  linkId: string
  // The daily series, which the section reads for its total.
  days: { data?: Point[]; part: ReturnType<typeof usePart> }
  // Where the focus goes after a retry.
  place: RefObject<HTMLDivElement | null>
  onGone: () => void
}

type View = 'day' | 'hour'

export function ChartCard({ owner, linkId, days, place, onGone }: ChartCardProps) {
  const [view, setView] = useState<View>('day')
  // How many days before the latest one, by hour.
  const [back, setBack] = useState(0)
  // The hours are read only when they are chosen.
  const hourly = useSeries(owner, linkId, 'hour', view === 'hour')
  const hours = usePart(hourly, onGone, place)
  const hourDays = hourly.data ? byDay(hourly.data) : []
  const latest = Math.max(0, hourDays.length - 1)
  const index = Math.max(0, latest - back)
  const day = hourDays[index]

  const previous = useRef<HTMLButtonElement>(null)
  const next = useRef<HTMLButtonElement>(null)
  const pressed = useRef<'previous' | 'next'>(null)

  // An arrow that becomes disabled gives the focus to the other one.
  useLayoutEffect(() => {
    if (pressed.current === 'previous' && index === 0) {
      next.current?.focus()
    } else if (pressed.current === 'next' && index === latest) {
      previous.current?.focus()
    }
    pressed.current = null
  }, [index, latest])

  function move(direction: 'previous' | 'next') {
    pressed.current = direction
    setBack(latest - index + (direction === 'previous' ? 1 : -1))
  }

  function choose(chosen: View) {
    if (chosen !== view) {
      setView(chosen)
      // By hour, it opens on the latest day.
      setBack(0)
    }
  }

  const part = view === 'day' ? days.part : hours
  const points = view === 'day' ? days.data : hourly.data

  function content() {
    if (!points) {
      return part.failure ? (
        <Failure
          message={`Could not load the chart. ${errorMessage(part.failure)}`}
          pending={part.pending}
          onRetry={part.retry}
        />
      ) : (
        loading
      )
    }
    const bars = view === 'day' ? dayBars(points) : day && hourBars(day, index === latest)
    if (!bars) {
      return null
    }
    const name = view === 'day' ? 'Visits per day' : `Visits per hour on ${dayMonth(day[0].start)}`
    return (
      <PlotBoundary>
        <Suspense fallback={loading}>
          <Plot
            // Another view or day starts with no bar chosen.
            key={name}
            name={name}
            bars={bars}
            ticks={
              view === 'day'
                ? { narrow: [0, 14, 29], wide: [0, 7, 14, 21, 29] }
                : { narrow: [0, 6, 12, 18, 23], wide: [0, 3, 6, 9, 12, 15, 18, 21, 23] }
            }
            empty={view === 'hour' && totalOf(day) === 0 ? `No visits on ${dayMonth(day[0].start)}.` : undefined}
          />
        </Suspense>
      </PlotBoundary>
    )
  }

  return (
    <Card className="flex flex-col gap-4">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <Toggle
          label="Group visits"
          className="self-start sm:self-auto"
          options={[
            { value: 'day', label: 'By day' },
            { value: 'hour', label: 'By hour' },
          ]}
          value={view}
          onChange={choose}
        />
        <div className="flex min-h-10.5 items-center gap-2">
          {view === 'hour' && day ? (
            <>
              <IconButton ref={previous} icon="previous" label="Previous day" disabled={index === 0} onClick={() => move('previous')} />
              <div aria-live="polite" className="flex-1 text-center sm:w-55 sm:flex-none">
                <strong className="block font-semibold">
                  {index === latest && 'Today, '}
                  {dayMonth(day[0].start)}
                </strong>
                <span className="block text-xs text-muted tabular-nums">
                  {totalOf(day) === 0 ? 'No visits' : visitCount(totalOf(day))}
                  {index === latest && totalOf(day) > 0 && ' so far'}
                </span>
              </div>
              <IconButton ref={next} icon="next" label="Next day" disabled={index === latest} onClick={() => move('next')} />
            </>
          ) : (
            <p className="text-sm text-muted">{view === 'day' ? 'Visits per day' : 'Visits per hour'}</p>
          )}
        </div>
      </div>
      <div ref={place} tabIndex={-1} className="relative h-65 sm:h-75">
        {content()}
      </div>
    </Card>
  )
}
