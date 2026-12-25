import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { longDate, shortDate } from './dates'
import { addressParts, trimDestination } from './destination'
import { localInstant, zoneName } from './expiration'
import { alias, destination, expiresAt } from './fields'

describe('AC-WEB-02: the domain in bold', () => {
  it.each([
    ['https://cafe.example/menus?lang=en', 'cafe.example'],
    ['HTTP://Cafe.Example', 'Cafe.Example'],
    // A user: the domain is what comes after the last "@".
    ['https://bank.example@evil.example', 'evil.example'],
    ['https://bank.example:443@evil.example/bank.example', 'evil.example'],
    ['https://a@bank.example@evil.example', 'evil.example'],
    // Ports, IP addresses and international names, as they were typed.
    ['http://cafe.example:8443/x', 'cafe.example'],
    ['http://203.0.113.7:80/', '203.0.113.7'],
    ['http://[2001:db8::1]:8080/', '[2001:db8::1]'],
    ['https://café.example/', 'café.example'],
    ['https://xn--caf-dma.example/', 'xn--caf-dma.example'],
    // What a browser reads as a slash ends the domain.
    ['https://evil.example\\@bank.example', 'evil.example'],
    ['https://evil.example?@bank.example', 'evil.example'],
    ['https://evil.example#@bank.example', 'evil.example'],
  ])('of %s is %s, and the whole address is shown', (value, domain) => {
    const parts = addressParts(value)!

    expect(parts.domain).toBe(domain)
    expect(parts.before + parts.domain + parts.after).toBe(value)
  })

  it.each(['', 'cafe.example', 'https://', 'https://@', 'ftp://files.example', 'javascript:alert(1)'])(
    'names no domain for %j',
    (value) => expect(addressParts(value)).toBeUndefined(),
  )

  it('shows encoded what would change the order of the text', () => {
    const parts = addressParts('https://\u202Eelpmaxe.knab@evil.example/\u2066x')!

    expect(parts.before).toBe('https://%E2%80%AEelpmaxe.knab@')
    expect(parts.after).toBe('/%E2%81%A6x')
  })
})

describe('AC-WEB-02: what the browser refuses before the server', () => {
  const refused = (value: string) => destination.check(value, {})

  it.each([
    'https://cafe.example',
    'HTTPS://cafe.example/a b?c d',
    '  http://cafe.example \u00a0',
    'http://[::1]:8080',
    'https://user@cafe.example',
    // Not a space to the server: it stays, and is accepted or not by it.
    'https://cafe.example/\ufeff',
    `https://cafe.example/${'😀'.repeat(2027)}`,
  ])('leaves %j to the server', (value) => expect(refused(value)).toBeUndefined())

  it.each([
    ['', 'required'],
    ['   ', 'required'],
    ['cafe.example/menus', 'invalid_format'],
    ['ftp://files.example', 'invalid_format'],
    ['https://', 'invalid_format'],
    ['https:///path', 'invalid_format'],
    ['https://cafe.example/\u0000', 'invalid_format'],
    [`https://cafe.example/${'a'.repeat(2028)}`, 'too_long'],
  ])('refuses %j', (value, code) => expect(refused(value)).toBe(code))

  it('takes away only the spaces that the server refuses', () => {
    expect(trimDestination('\t\u00a0 https://cafe.example/a b\u0085\n')).toBe('https://cafe.example/a b')
    expect(trimDestination('https://cafe.example/\ufeff')).toBe('https://cafe.example/\ufeff')
  })

  it('checks the alias as the contract does, and takes none', () => {
    expect(alias.check('', {})).toBeUndefined()
    expect(alias.check('Winter-Menu-2026', {})).toBeUndefined()
    expect(alias.check('ab', {})).toBe('too_short')
    expect(alias.check('a'.repeat(33), {})).toBe('too_long')
    expect(alias.check(' abc', {})).toBe('invalid_format')
    expect(alias.check('café', {})).toBe('invalid_format')
  })

  it('refuses a half typed date and an instant that is not in the future', () => {
    expect(expiresAt.check('', {}, true)).toBe('invalid_format')
    expect(expiresAt.check('', {}, false)).toBeUndefined()
    expect(expiresAt.check('2000-01-01T00:00', {}, false)).toBe('not_in_future')
    expect(expiresAt.check('2999-01-01T00:00', {}, false)).toBeUndefined()
  })
})

describe('AC-WEB-02: expiration in local time, sent in UTC', () => {
  beforeEach(() => vi.stubEnv('TZ', 'America/New_York'))
  afterEach(() => vi.unstubAllEnvs())
  const sent = (value: string) => localInstant(value)?.toISOString()

  it('reads the value in the zone of the person', () => {
    expect(sent('2026-12-31T23:59')).toBe('2027-01-01T04:59:00.000Z')
    expect(sent('2027-07-01T12:00')).toBe('2027-07-01T16:00:00.000Z')
    expect(zoneName(localInstant('2026-12-31T23:59')!)).toBe('UTC−05:00')
    expect(zoneName(localInstant('2027-07-01T12:00')!)).toBe('UTC−04:00')
  })

  it('moves a time that daylight saving skips forward, with its offset', () => {
    // 02:00 becomes 03:00 on 14 March 2027.
    expect(sent('2027-03-14T02:30')).toBe('2027-03-14T07:30:00.000Z')
    expect(zoneName(localInstant('2027-03-14T02:30')!)).toBe('UTC−04:00')
  })

  it('takes the first of the two times that daylight saving repeats', () => {
    // 01:30 happens twice on 7 November 2027.
    expect(sent('2027-11-07T01:30')).toBe('2027-11-07T05:30:00.000Z')
    expect(zoneName(localInstant('2027-11-07T01:30')!)).toBe('UTC−04:00')
  })

  it('names a zone ahead of UTC', () => {
    vi.stubEnv('TZ', 'Asia/Kolkata')

    expect(zoneName(new Date())).toBe('UTC+05:30')
  })

  it.each(['', '2026-12-31', 'soon'])('has no instant for %j', (value) => expect(sent(value)).toBeUndefined())
})

describe('AC-WEB-02: dates in UTC, under another time zone', () => {
  beforeEach(() => vi.stubEnv('TZ', 'Pacific/Auckland'))
  afterEach(() => vi.unstubAllEnvs())

  it('writes the day of UTC with the month in words', () => {
    expect(shortDate('2026-12-24T23:30:00Z')).toBe('24 Dec 2026')
    expect(shortDate('2026-09-01T00:00:00Z')).toBe('1 Sep 2026')
    expect(longDate('2026-12-24T23:05:00Z')).toBe('24 December 2026 at 23:05 UTC')
  })
})
