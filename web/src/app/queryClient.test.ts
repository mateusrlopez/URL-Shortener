import { onlineManager } from '@tanstack/react-query'
import { afterEach, describe, expect, it } from 'vitest'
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

  it('applies the retry rule to queries and never retries a mutation', () => {
    const { queries, mutations } = createQueryClient().getDefaultOptions()

    expect(queries?.retry).toBe(shouldRetry)
    expect(mutations?.retry).toBe(false)
  })
})

describe('AC-WEB-06 (partial): a browser that reports being offline', () => {
  afterEach(() => onlineManager.setOnline(true))

  const fail = () => Promise.reject(new ApiError('network'))

  it('still sends a query, and its error reaches the caller', async () => {
    onlineManager.setOnline(false)

    const query = createQueryClient().fetchQuery({ queryKey: ['offline'], queryFn: fail, retryDelay: 0 })

    await expect(query).rejects.toMatchObject({ kind: 'network' })
  })

  it('still sends a mutation, and its error reaches the caller', async () => {
    onlineManager.setOnline(false)
    const client = createQueryClient()

    const mutation = client.getMutationCache().build(client, { mutationFn: fail }).execute(undefined)

    await expect(mutation).rejects.toMatchObject({ kind: 'network' })
  })
})
