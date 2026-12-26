import { useLayoutEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Bar, BarChart, CartesianGrid, Rectangle, XAxis, YAxis } from 'recharts'
import { axisCount } from '../utils/format'
import { axis, barText, barValue, type Bar as ChartBar } from '../utils/series'

export interface PlotProps {
  // "Visits per day", or "Visits per hour on 24 December".
  name: string
  bars: ChartBar[]
  // The ones of the axis, on a narrow and on a wide chart.
  ticks: { narrow: number[]; wide: number[] }
  // Said in the chart when no bar has visits.
  empty?: string
}

// The space above the bars, which the value takes, and under them.
const top = 60
const bottom = 28

// The size of the box, which jsdom does not have.
function useSize() {
  const box = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState({ width: 0, height: 0 })

  useLayoutEffect(() => {
    const element = box.current!
    const measure = () =>
      setSize({ width: element.clientWidth || 600, height: element.clientHeight || 300 })
    measure()
    if (typeof ResizeObserver !== 'function') {
      return
    }
    const observer = new ResizeObserver(measure)
    observer.observe(element)
    return () => observer.disconnect()
  }, [])

  return { box, ...size }
}

// The hours that have not come, hatched and named. Late in the day there is
// little room, and the name is written upwards.
function NotYet({ x, y, width, height }: { x: number; y: number; width: number; height: number }) {
  const cx = x + width / 2
  const cy = y + height / 2
  const upwards = width < 60
  return (
    <g data-not-yet>
      <rect x={x} y={y} width={width} height={height} fill="url(#not-yet)" />
      <g transform={upwards ? `rotate(-90 ${cx} ${cy})` : undefined}>
        <rect x={cx - 30} y={cy - 11} width="60" height={Math.min(22, upwards ? width : 22)} rx="4" className="fill-surface" />
        <text x={cx} y={cy + 4} textAnchor="middle" className="fill-muted text-xs">
          Not yet
        </text>
      </g>
    </g>
  )
}

// The bars, drawn by Recharts. The drawing is hidden from screen readers, which
// get the list below. The value of one bar shows on hover, touch and the arrow
// keys.
export default function Plot({ name, bars, ticks, empty }: PlotProps) {
  const { box, width, height } = useSize()
  const tip = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<number>()
  const [said, setSaid] = useState('')

  // The keys go up to the last bar that has come.
  const reached = bars.filter((bar) => bar.visits !== undefined).length
  const axisTicks = axis(Math.max(0, ...bars.map((bar) => bar.visits ?? 0)))
  const max = axisTicks[axisTicks.length - 1] || 1
  const narrow = width < 480
  const left = Math.max(...axisTicks.map((tick) => axisCount(tick).length)) * 7.5 + 10
  const plotWidth = Math.max(0, width - left - 2)
  const plotHeight = Math.max(0, height - top - bottom)
  const slot = plotWidth / bars.length
  const barSize = Math.max(2, slot * (narrow ? 0.72 : 0.7))

  function show(index: number) {
    setAt(index)
    setSaid(barText(bars[index]))
  }

  function point(event: PointerEvent) {
    const rect = event.currentTarget.getBoundingClientRect()
    const x = event.clientX - rect.left - left
    show(Math.max(0, Math.min(bars.length - 1, Math.floor(x / slot) || 0)))
  }

  function press(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      setAt(undefined)
      return
    }
    const move = { ArrowLeft: -1, ArrowRight: 1, Home: -bars.length, End: bars.length }[event.key]
    if (move === undefined || event.altKey || event.ctrlKey || event.metaKey) {
      return
    }
    event.preventDefault()
    show(Math.max(0, Math.min(reached - 1, (at ?? reached - 1) + move)))
  }

  const shown = at !== undefined && at < bars.length ? bars[at] : undefined

  // The value stays over its bar, inside the chart.
  useLayoutEffect(() => {
    const element = tip.current
    if (element && at !== undefined) {
      const x = left + at * slot + slot / 2
      const free = width - element.offsetWidth - 1
      element.style.left = `${Math.round(Math.max(0, Math.min(free, x - element.offsetWidth / 2)))}px`
    }
  })

  const shownTicks = narrow ? ticks.narrow : ticks.wide
  const data = bars.map((bar, i) => ({ i, visits: bar.visits }))

  return (
    <div
      ref={box}
      tabIndex={0}
      role="group"
      aria-label={`${name}. Use the left and right arrow keys to read each bar.`}
      className="relative h-full touch-pan-y rounded-control"
      onPointerMove={point}
      onPointerDown={point}
      onPointerLeave={(event) => {
        // A touch leaves as soon as the finger is lifted.
        if (event.pointerType !== 'touch') {
          setAt(undefined)
        }
      }}
      onFocus={() => {
        if (at === undefined) {
          show(reached - 1)
        }
      }}
      onBlur={() => setAt(undefined)}
      onKeyDown={press}
    >
      {width > 0 && (
        <div aria-hidden="true" className="tabular-nums">
          <BarChart
            width={width}
            height={height}
            data={data}
            margin={{ top, right: 2, bottom: 0, left: 0 }}
            accessibilityLayer={false}
          >
            <defs>
              <pattern id="not-yet" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <rect width="1" height="8" fill="var(--color-line)" />
              </pattern>
            </defs>
            <CartesianGrid vertical={false} syncWithTicks stroke="var(--color-line)" />
            <XAxis
              dataKey="i"
              height={bottom}
              axisLine={false}
              tickLine={false}
              ticks={shownTicks}
              interval={0}
              tick={({ x, y, payload }: { x: number | string; y: number | string; payload: { value: number } }) => {
                const i = payload.value
                const first = i === 0
                const last = i === bars.length - 1
                return (
                  <text
                    x={first ? left : last ? width - 2 : x}
                    y={Number(y) + 12}
                    textAnchor={first ? 'start' : last ? 'end' : 'middle'}
                    className="fill-muted text-xs"
                  >
                    {bars[i].tick}
                  </text>
                )
              }}
            />
            <YAxis
              width={left}
              domain={[0, max]}
              ticks={axisTicks}
              interval={0}
              axisLine={false}
              tickLine={false}
              tickFormatter={axisCount}
              tick={{ fill: 'var(--color-muted)', className: 'text-xs' }}
            />
            {reached < bars.length && (
              <NotYet
                x={left + reached * slot}
                y={top}
                width={(bars.length - reached) * slot}
                height={plotHeight}
              />
            )}
            {shown && <rect x={left + at! * slot} y={top} width={slot} height={plotHeight} className="fill-line" />}
            <Bar
              dataKey="visits"
              barSize={barSize}
              radius={[3, 3, 0, 0]}
              isAnimationActive={false}
              // A bar with visits is never less than 2 px.
              minPointSize={(value) => (value ? 2 : 0)}
              shape={(props) => (
                <Rectangle
                  {...props}
                  data-bar={(props.payload as { i: number }).i}
                  fill={(props.payload as { i: number }).i === at ? 'var(--color-accent-strong)' : 'var(--color-accent)'}
                />
              )}
            />
          </BarChart>
        </div>
      )}
      <ul aria-label={name} className="absolute size-px overflow-hidden whitespace-nowrap [clip-path:inset(50%)]">
        {bars.map((bar) => (
          <li key={bar.label}>{barText(bar)}</li>
        ))}
      </ul>
      {empty && (
        <p className="pointer-events-none absolute inset-x-0 top-[40%] px-4 text-center text-muted">{empty}</p>
      )}
      {shown && (
        <div
          ref={tip}
          aria-hidden="true"
          data-value
          className="pointer-events-none absolute top-0 rounded-control border border-field bg-surface px-2 py-[0.1875rem] text-sm whitespace-nowrap tabular-nums"
        >
          <span className="text-muted">{shown.label}</span>
          <strong className="block font-semibold">{barValue(shown)}</strong>
        </div>
      )}
      <span role="status" className="sr-only">
        {said}
      </span>
    </div>
  )
}
