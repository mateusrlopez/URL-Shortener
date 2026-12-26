import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { longDate, shortDate } from './dates'

describe('AC-WEB-02: dates in UTC, under another time zone', () => {
  beforeEach(() => vi.stubEnv('TZ', 'Pacific/Auckland'))
  afterEach(() => vi.unstubAllEnvs())

  it('writes the day of UTC with the month in words', () => {
    expect(shortDate('2026-12-24T23:30:00Z')).toBe('24 Dec 2026')
    expect(shortDate('2026-09-01T00:00:00Z')).toBe('1 Sep 2026')
    expect(longDate('2026-12-24T23:05:00Z')).toBe('24 December 2026 at 23:05 UTC')
  })
})
