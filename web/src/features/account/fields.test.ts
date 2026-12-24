import { describe, expect, it } from 'vitest'
import { confirmation, email, newPassword } from './fields'

// An address of this many characters.
const address = (length: number) => `${'a'.repeat(length - '@b.co'.length)}@b.co`

describe('AC-AUT-01: the limits of the fields, at their exact values', () => {
  it.each([
    [address(254), undefined],
    [address(255), 'too_long'],
    // A field of type email strips the spaces itself; the rule does not count
    // on it, as the server does not.
    ['  ana@example.com  ', undefined],
    [`  ${address(254)}  `, undefined],
    ['   ', 'required'],
  ])('email %j', (value, code) => {
    expect(email.check(value, {})).toBe(code)
  })

  it.each([
    [0, 'required'],
    [11, 'too_short'],
    [12, undefined],
    [128, undefined],
    [129, 'too_long'],
  ])('a new password of %i characters', (length, code) => {
    expect(newPassword.check('p'.repeat(length), {})).toBe(code)
    expect(newPassword.check('😀'.repeat(length), {})).toBe(code)
  })
})

describe('the second password', () => {
  const rule = confirmation('password')

  it.each([
    ['a-password-of-12', undefined],
    ['', 'required'],
    ['a-password-of-13', 'mismatch'],
    // Exactly as typed: neither trimmed nor without case.
    ['A-password-of-12', 'mismatch'],
    ['a-password-of-12 ', 'mismatch'],
  ])('%j', (value, code) => {
    expect(rule.check(value, { password: 'a-password-of-12' })).toBe(code)
  })
})
