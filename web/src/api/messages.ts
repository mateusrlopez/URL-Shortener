import { ApiError, type FieldErrorCode, type ProblemCode } from './errors'

// The types make a code added to the contract fail the type check until it has
// a message here.
const problemMessages: Record<ProblemCode, string> = {
  invalid_request: 'The request was not understood. Reload the page and try again.',
  validation_failed: 'Some fields are not valid. Check them and try again.',
  invalid_token: 'This link is not valid. It may have expired or been used already.',
  current_password_incorrect: 'The current password is incorrect.',
  invalid_credentials: 'The email or the password is incorrect.',
  unauthenticated: 'You need to log in to continue.',
  session_ended: 'Your session has ended. Log in again.',
  email_not_verified: 'Verify your email before doing this.',
  origin_not_allowed: 'This request was refused because it came from another site.',
  not_found: 'It does not exist, or it belongs to another account.',
  alias_unavailable: 'This alias is not available. Choose another one.',
  rate_limited: 'Too many requests.',
  query_timeout: 'This took too long to load. Try again in a moment.',
  internal_error: 'Something failed on the server. Try again in a moment.',
}

const fieldMessages: Record<FieldErrorCode, string> = {
  required: 'This field is required.',
  invalid_format: 'The format is not valid.',
  too_short: 'This is too short.',
  too_long: 'This is too long.',
  no_letter: 'Use at least one letter.',
  not_in_future: 'This must be in the future.',
  own_domain: 'Links to this service are not accepted.',
  blocked_domain: 'This domain is blocked.',
}

export function isProblemCode(code: unknown): code is ProblemCode {
  return typeof code === 'string' && Object.hasOwn(problemMessages, code)
}

export function isFieldErrorCode(code: unknown): code is FieldErrorCode {
  return typeof code === 'string' && Object.hasOwn(fieldMessages, code)
}

export function fieldErrorMessage(code: FieldErrorCode): string {
  return fieldMessages[code]
}

// The message to show for anything that was thrown.
export function errorMessage(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return 'Something unexpected happened. Reload the page and try again.'
  }
  if (error.kind === 'network') {
    return 'The server could not be reached. Check your connection and try again.'
  }
  if (!error.code) {
    return `The server could not answer this request (status ${error.status}). Try again in a moment.`
  }
  if (error.code === 'rate_limited') {
    return `${problemMessages.rate_limited} ${waitMessage(error.retryAfter)}`
  }
  return problemMessages[error.code]
}

function waitMessage(seconds: number | undefined): string {
  if (seconds === undefined) {
    return 'Try again later.'
  }
  const [amount, unit] = seconds < 60 ? [seconds, 'second'] : [Math.ceil(seconds / 60), 'minute']
  return `Try again in ${amount} ${unit}${amount === 1 ? '' : 's'}.`
}
