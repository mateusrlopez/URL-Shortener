// How numbers, days and times are written. Everything is in UTC.
import { months } from '../../../utils/dates'

const two = (n: number) => String(n).padStart(2, '0')

export const count = (n: number) => n.toLocaleString('en-US')

export const visitCount = (n: number) => `${count(n)} ${n === 1 ? 'visit' : 'visits'}`

// The axis of the chart: short past ten thousand.
export const axisCount = (n: number) =>
  n >= 10_000 ? new Intl.NumberFormat('en-US', { notation: 'compact' }).format(n) : count(n)

// "24 December"
export function dayMonth(iso: string): string {
  const date = new Date(iso)
  return `${date.getUTCDate()} ${months[date.getUTCMonth()]}`
}

// "24 Dec"
export function shortDayMonth(iso: string): string {
  const date = new Date(iso)
  return `${date.getUTCDate()} ${months[date.getUTCMonth()].slice(0, 3)}`
}

// "14:05"
export function hourMinute(iso: string): string {
  const date = new Date(iso)
  return `${two(date.getUTCHours())}:${two(date.getUTCMinutes())}`
}

// "24 Dec, 14:05:09"
export const eventTime = (iso: string) =>
  `${shortDayMonth(iso)}, ${hourMinute(iso)}:${two(new Date(iso).getUTCSeconds())}`

// The year shows only when it is not that of now. Without a now, it shows.
export function dayMonthYear(iso: string, now?: string): string {
  const year = new Date(iso).getUTCFullYear()
  return now && new Date(now).getUTCFullYear() === year ? dayMonth(iso) : `${dayMonth(iso)} ${year}`
}

const day = 24 * 60 * 60 * 1000
const dayNumber = (iso: string) => Math.floor(Date.parse(iso) / day)

// "today", "yesterday" or "on 12 November", by calendar days in UTC. `now` is the
// clock of the server, and without it the day is written.
export function dayWords(iso: string, now?: string): string {
  if (now) {
    const ago = dayNumber(now) - dayNumber(iso)
    // A visit a moment after the answer was stamped, around midnight, is of today.
    if (ago <= 0) {
      return 'today'
    }
    if (ago === 1) {
      return 'yesterday'
    }
  }
  return `on\u00a0${dayMonthYear(iso, now).replaceAll(' ', '\u00a0')}`
}

// Characters that change the order in which text is shown, and so could put
// another name where the real one is. Shown encoded.
export const visible = (text: string) => text.replace(/\p{Bidi_Control}/gu, (c) => encodeURIComponent(c))
