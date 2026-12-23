import { QueryClient } from '@tanstack/react-query'
import { ApiError } from '../api/errors'

// One more attempt, and only for what may succeed the next time: no answer at
// all, or a failure of the server. A query that exceeded its time limit would
// only load the database again.
export function shouldRetry(failureCount: number, error: unknown): boolean {
  if (failureCount >= 1 || !(error instanceof ApiError) || error.code === 'query_timeout') {
    return false
  }
  return error.kind === 'network' || (error.status !== undefined && error.status >= 500)
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetry },
      // A repeated mutation could apply twice.
      mutations: { retry: false },
    },
  })
}
