import { describe, expect, it } from 'vitest'
import { ApiError } from '../api/errors'
import { createQueryClient, shouldRetry } from './queryClient'

describe('query defaults', () => {
  it('retries a query once without an answer or after a server failure', () => {
    for (const error of [new ApiError('network'), new ApiError('unexpected_response', { status: 502 })]) {
      expect(shouldRetry(0, error)).toBe(true)
      expect(shouldRetry(1, error)).toBe(false)
    }
  })

  it.each([
    ['a 4xx', new ApiError('problem', { status: 404, code: 'not_found' })],
    ['a 429', new ApiError('problem', { status: 429, code: 'rate_limited' })],
    ['a query over its time limit', new ApiError('problem', { status: 503, code: 'query_timeout' })],
    ['a success that does not follow the contract', new ApiError('unexpected_response', { status: 200 })],
    ['an error of the interface', new TypeError('bug')],
  ])('never retries %s', (_, error) => {
    expect(shouldRetry(0, error)).toBe(false)
  })

  it('never retries a mutation', () => {
    expect(createQueryClient().getDefaultOptions().mutations?.retry).toBe(false)
  })
})
