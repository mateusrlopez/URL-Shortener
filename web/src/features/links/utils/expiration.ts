// The value of a datetime-local field is a time of the person's clock, without a
// zone. In the hour that daylight saving skips, the browser moves it forward by
// what was skipped; in the hour that repeats, it takes the first of the two.
// The hint and what is sent both come from here, so they cannot differ.
export function localInstant(value: string): Date | undefined {
  const match = /^(\d{4,})-(\d\d)-(\d\d)T(\d\d):(\d\d)(?::(\d\d))?/.exec(value)
  if (!match) {
    return undefined
  }
  const [, year, month, day, hours, minutes, seconds = '0'] = match
  const instant = new Date()
  instant.setFullYear(Number(year), Number(month) - 1, Number(day))
  instant.setHours(Number(hours), Number(minutes), Number(seconds), 0)
  return Number.isNaN(instant.getTime()) ? undefined : instant
}

// The offset of the person's zone at that instant, as in "UTC−03:00".
export function zoneName(instant: Date): string {
  const offset = -instant.getTimezoneOffset()
  const two = (n: number) => String(n).padStart(2, '0')
  return `UTC${offset < 0 ? '−' : '+'}${two(Math.floor(Math.abs(offset) / 60))}:${two(Math.abs(offset) % 60)}`
}
