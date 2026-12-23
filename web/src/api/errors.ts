import { isFieldErrorCode, isProblemCode } from './messages'
import type { components } from './schema.gen'

export type ProblemCode = components['schemas']['ProblemCode']
export type FieldError = components['schemas']['FieldError']
export type FieldErrorCode = components['schemas']['FieldErrorCode']

// - problem: the API answered with a code of the contract.
// - unexpected_response: something else answered, such as a proxy with its own
//   page, or the body did not follow the contract.
// - network: there was no complete answer.
export type ApiErrorKind = 'problem' | 'unexpected_response' | 'network'

interface ApiErrorDetails {
  status?: number
  code?: ProblemCode
  fieldErrors?: FieldError[]
  retryAfter?: number
  cause?: unknown
}

export class ApiError extends Error {
  readonly kind: ApiErrorKind
  readonly status?: number
  readonly code?: ProblemCode
  readonly fieldErrors: FieldError[]
  // Seconds.
  readonly retryAfter?: number

  constructor(kind: ApiErrorKind, details: ApiErrorDetails = {}) {
    super(`API request failed: ${details.code ?? kind}`, { cause: details.cause })
    this.name = 'ApiError'
    this.kind = kind
    this.status = details.status
    this.code = details.code
    this.fieldErrors = details.fieldErrors ?? []
    this.retryAfter = details.retryAfter
  }
}

// Builds the error of a response that is not a success.
export function errorFromResponse(response: Response, body: string): ApiError {
  const details = {
    status: response.status,
    retryAfter: parseRetryAfter(response.headers.get('Retry-After')),
  }
  const mediaType = response.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase()
  const problem = mediaType === 'application/problem+json' ? parseObject(body) : undefined

  if (!problem || !isProblemCode(problem.code)) {
    return new ApiError('unexpected_response', details)
  }
  return new ApiError('problem', {
    ...details,
    code: problem.code,
    fieldErrors: Array.isArray(problem.errors) ? problem.errors.filter(isFieldError) : [],
  })
}

function parseObject(body: string): Record<string, unknown> | undefined {
  try {
    const value: unknown = JSON.parse(body)
    return isObject(value) ? value : undefined
  } catch {
    return undefined
  }
}

function isObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null
}

function isFieldError(value: unknown): value is FieldError {
  return isObject(value) && typeof value.field === 'string' && isFieldErrorCode(value.code)
}

// The contract sends whole seconds. Anything else is ignored.
function parseRetryAfter(header: string | null): number | undefined {
  return header !== null && /^\d+$/.test(header) ? Number(header) : undefined
}
