import type { Rule } from '../../../utils/rule'

export const email: Rule = {
  check: (value) => {
    const address = value.trim()
    if (!address) return 'required'
    if ([...address].length > 254) return 'too_long'
    // Never stricter than the server.
    if (!/^[^\s@]+@[^\s@]+$/.test(address)) return 'invalid_format'
  },
  messages: {
    required: 'Enter your email.',
    invalid_format: 'Enter an address such as name@mail.example.',
    too_long: 'Use at most 254 characters.',
  },
}

// The same checks, in the same order, as the server, which has the last word
// (AC-AUT-16). Spaces at the ends do not count, and characters are code points.
function personName(missing: string): Rule {
  return {
    check: (value) => {
      const name = value.replace(/^ +| +$/g, '')
      if (!name) return 'required'
      if ([...name].length > 50) return 'too_long'
      // Letters of any script, each with the marks that follow it.
      if (!/^(?:\p{L}\p{M}*|[ '’-])*$/u.test(name)) return 'invalid_format'
      if (!/\p{L}/u.test(name)) return 'no_letter'
    },
    messages: {
      required: missing,
      too_long: 'Use at most 50 characters.',
      invalid_format: 'Use only letters, spaces, hyphens and apostrophes.',
      no_letter: 'Use at least one letter.',
    },
  }
}

export const firstName = personName('Enter your first name.')
export const lastName = personName('Enter your last name.')

export const newPassword: Rule = {
  check: (value) => {
    // Characters, not UTF-16 units, as the server counts.
    const length = [...value].length
    if (!length) return 'required'
    if (length < 12) return 'too_short'
    if (length > 128) return 'too_long'
  },
  messages: {
    required: 'Choose a password.',
    too_short: 'Use at least 12 characters.',
    too_long: 'Use at most 128 characters.',
  },
}

// A password that already exists: only its presence is checked.
export function existingPassword(required: string): Rule {
  return { check: (value) => (value ? undefined : 'required'), messages: { required } }
}

// The same password typed again, compared exactly as typed.
export function confirmation(of: string): Rule {
  return {
    repeats: of,
    check: (value, values) => {
      if (!value) return 'required'
      if (value !== values[of]) return 'mismatch'
    },
    messages: {
      required: 'Type the new password again.',
      mismatch: 'The passwords differ. Type the same one in both fields.',
    },
  }
}
