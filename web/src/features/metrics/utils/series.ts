import type { components } from '../../../api/schema.gen'
import { dayMonth, shortDayMonth, visitCount } from './format'

export type Point = components['schemas']['TimeSeriesPoint']

export const totalOf = (points: Point[]) => points.reduce((sum, point) => sum + point.visits, 0)

// One bar of the chart. A bar without visits is an hour that has not come.
export interface Bar {
  // For screen readers, the value above the chart and the announcement.
  label: string
  // Under the axis.
  tick: string
  visits?: number
  // The day or the hour in progress.
  soFar: boolean
}

export const barValue = ({ visits, soFar }: Bar) =>
  visits === undefined ? 'Not yet' : `${visitCount(visits)}${soFar ? ' so far' : ''}`

export const barText = (bar: Bar) => `${bar.label}: ${barValue(bar)}`

// The last point of a series is the day or the hour in progress.
export function dayBars(points: Point[]): Bar[] {
  return points.map((point, i) => ({
    label: dayMonth(point.start),
    tick: shortDayMonth(point.start),
    visits: point.visits,
    soFar: i === points.length - 1,
  }))
}

// The points of an hourly series, one list for each day in UTC.
export function byDay(points: Point[]): Point[][] {
  const days = new Map<string, Point[]>()
  for (const point of points) {
    const date = new Date(point.start).toISOString().slice(0, 10)
    const day = days.get(date)
    if (day) {
      day.push(point)
    } else {
      days.set(date, [point])
    }
  }
  return [...days.values()]
}

// The 24 hours of a day. In the latest one, the series ends at the hour in
// progress, and the hours after it have not come.
export function hourBars(day: Point[], latest: boolean): Bar[] {
  const visits = new Map(day.map((point) => [new Date(point.start).getUTCHours(), point.visits]))
  const last = new Date(day[day.length - 1].start).getUTCHours()
  return Array.from({ length: 24 }, (_, hour) => {
    const two = String(hour).padStart(2, '0')
    return {
      label: `${two}:00 to ${two}:59`,
      tick: `${two}:00`,
      visits: latest && hour > last ? undefined : (visits.get(hour) ?? 0),
      soFar: latest && hour === last,
    }
  })
}

// A step and a top for the axis, in whole visits.
export function axis(max: number): number[] {
  if (max <= 0) {
    return [0]
  }
  if (max === 1) {
    return [0, 1]
  }
  const rough = max / 4
  const power = 10 ** Math.floor(Math.log10(rough))
  const scaled = rough / power
  const nice = scaled <= 1 ? 1 : scaled <= 2 ? 2 : scaled <= 2.5 && power >= 10 ? 2.5 : scaled <= 5 ? 5 : 10
  const step = Math.max(1, Math.ceil(nice * power))
  return Array.from({ length: Math.ceil(max / step) + 1 }, (_, i) => i * step)
}
