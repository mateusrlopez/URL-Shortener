import type { Rule } from '../../../utils/rule'
import { trimDestination } from './destination'
import { localInstant } from './expiration'

// Each check refuses only what the server also refuses, and leaves the rest to
// it. The one exception is a clock of this browser that is ahead, which makes
// an instant that is near look past.

export const destination: Rule = {
  check: (value) => {
    const address = trimDestination(value)
    if (!address) return 'required'
    // Characters, as the server counts.
    if ([...address].length > 2048) return 'too_long'
    // Absolute, with a host, and nothing that cannot go in a header.
    if (!/^https?:\/\/[^/?#]/i.test(address) || /\p{Cc}/u.test(address)) return 'invalid_format'
  },
  messages: {
    required: 'Enter the address this link should lead to.',
    invalid_format: 'Enter a full address that starts with http:// or https://.',
    too_long: 'This address is longer than 2,048 characters. Use a shorter one.',
    own_domain: 'Links cannot lead back to this service. Use another address.',
    blocked_domain: 'This domain is blocked. Use another address.',
  },
}

export const alias: Rule = {
  check: (value) => {
    // Without one, the link gets a key.
    if (!value) return
    const length = [...value].length
    if (length < 3) return 'too_short'
    if (length > 32) return 'too_long'
    if (!/^[A-Za-z0-9-]+$/.test(value)) return 'invalid_format'
  },
  messages: {
    too_short: 'Use at least 3 characters, or leave it empty.',
    too_long: 'Use at most 32 characters.',
    invalid_format: 'Use only letters, digits and hyphens, with no spaces.',
  },
}

export const expiresAt: Rule = {
  check: (value, _values, incomplete) => {
    // A date that is half typed has no value, and would be left out unnoticed.
    if (incomplete) return 'invalid_format'
    const instant = localInstant(value)
    // The present one is past.
    if (instant && instant.getTime() <= Date.now()) return 'not_in_future'
  },
  messages: {
    invalid_format: 'Enter a full date and time, or leave it empty.',
    not_in_future: 'Choose a date and time in the future.',
  },
}
