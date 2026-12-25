import type { FieldErrorCode } from '../api/errors'

// What a field of a form accepts, and how to say how to fix it. The limits are
// those of api/openapi.yaml: checking here keeps a mistake from spending one of
// the few attempts of the rate limit. The server has the last word.
export interface Rule {
  // incomplete: something was typed that the browser gives no value for, as in a
  // date without its year.
  check: (value: string, values: Record<string, string>, incomplete?: boolean) => Failure | undefined
  messages: Partial<Record<Failure, string>>
  // The field that this one types again. It is checked once that one is right,
  // and is not sent.
  repeats?: string
}

// 'mismatch' is of the browser only: the server never sees a second password.
type Failure = FieldErrorCode | 'mismatch'
