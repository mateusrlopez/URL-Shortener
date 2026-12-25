import type { FieldErrorCode } from '../../../api/errors'

// What a field of a form accepts, and how to say how to fix it. The limits are
// those of api/openapi.yaml: checking here keeps a mistake from spending one of
// the few attempts of the rate limit. The server has the last word.
export interface Rule {
  check: (value: string, values: Record<string, string>) => Failure | undefined
  messages: Partial<Record<Failure, string>>
  // The field that this one types again. It is checked once that one is right,
  // and is not sent.
  repeats?: string
}

// 'mismatch' is of the browser only: the server never sees a second password.
type Failure = FieldErrorCode | 'mismatch'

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
