import { describe, expect, it, vi } from 'vitest'
import { api } from './client'
import { ApiError } from './errors'
import { errorMessage } from './messages'

function answer(response: Response) {
  const fetchStub = vi.fn<typeof fetch>().mockResolvedValue(response)
  vi.stubGlobal('fetch', fetchStub)
  return fetchStub
}

function problem(status: number, body: object, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/problem+json', ...headers },
  })
}

async function failure(call: Promise<unknown>): Promise<ApiError> {
  const error = await call.then(
    () => undefined,
    (thrown: unknown) => thrown,
  )
  expect(error).toBeInstanceOf(ApiError)
  return error as ApiError
}

const getAccount = () => api.GET('/account')
const logIn = () => api.POST('/auth/login', { body: { email: 'a@example.com', password: 'secret' } })

describe('API client', () => {
  it('calls the API of the same origin, with its cookies', async () => {
    const fetchStub = answer(Response.json({ email: 'a@example.com', emailVerified: true }))

    const { data } = await getAccount()

    expect(data).toEqual({ email: 'a@example.com', emailVerified: true })
    const request = fetchStub.mock.calls[0][0] as Request
    expect(request.url).toBe(`${window.location.origin}/api/v1/account`)
    expect(request.credentials).toBe('same-origin')
  })

  it.each([202, 204])('accepts a %i without a body', async (status) => {
    answer(new Response(null, { status }))

    await expect(logIn()).resolves.toMatchObject({ response: { status } })
  })
})

describe('AC-WEB-06 (partial): API errors', () => {
  it('keeps the status, the code and the field errors of a problem', async () => {
    answer(
      problem(422, {
        title: 'Validation failed',
        status: 422,
        code: 'validation_failed',
        errors: [{ field: 'email', code: 'invalid_format' }],
      }),
    )

    const error = await failure(logIn())

    expect(error).toMatchObject({
      kind: 'problem',
      status: 422,
      code: 'validation_failed',
      fieldErrors: [{ field: 'email', code: 'invalid_format' }],
    })
    expect(errorMessage(error)).toBe('Some fields are not valid. Check them and try again.')
  })

  it('keeps Retry-After and says how long to wait', async () => {
    answer(problem(429, { status: 429, code: 'rate_limited' }, { 'Retry-After': '90' }))

    const error = await failure(logIn())

    expect(error).toMatchObject({ code: 'rate_limited', retryAfter: 90 })
    expect(errorMessage(error)).toBe('Too many requests. Try again in 2 minutes.')
  })

  it.each([
    ['no Retry-After', {}],
    ['a Retry-After that is a date', { 'Retry-After': 'Wed, 23 Dec 2026 12:00:00 GMT' }],
  ])('says to try later after a 429 with %s', async (_, headers) => {
    answer(problem(429, { status: 429, code: 'rate_limited' }, headers))

    const error = await failure(logIn())

    expect(error.retryAfter).toBeUndefined()
    expect(errorMessage(error)).toBe('Too many requests. Try again later.')
  })

  it('leaves out a field error that does not follow the contract', async () => {
    answer(
      problem(422, {
        status: 422,
        code: 'validation_failed',
        errors: [{ field: 'email', code: 'new_field_code' }, { code: 'required' }, null, { field: 'password', code: 'too_short' }],
      }),
    )

    const error = await failure(logIn())

    expect(error.fieldErrors).toEqual([{ field: 'password', code: 'too_short' }])
  })

  it.each([
    ['an HTML page from a proxy', 502, '<html><h1>502 Bad Gateway</h1></html>', 'text/html'],
    ['a body over the limit of a proxy', 413, '<html>Too Large</html>', 'text/html'],
    ['an empty body', 500, '', 'application/problem+json'],
    ['a broken problem', 500, '{"code":', 'application/problem+json'],
    ['a problem that is not an object', 500, 'null', 'application/problem+json'],
    ['an unknown code', 500, '{"code":"new_code"}', 'application/problem+json'],
    ['JSON that is not a problem', 500, '{"code":"internal_error"}', 'application/json'],
  ])('turns %s into a generic error', async (_, status, body, contentType) => {
    answer(new Response(body || null, { status, headers: { 'Content-Type': contentType } }))

    const error = await failure(getAccount())

    expect(error).toMatchObject({ kind: 'unexpected_response', status, code: undefined, fieldErrors: [] })
    expect(errorMessage(error)).toContain(`status ${status}`)
  })

  it.each([
    ['an HTML page', '<html></html>'],
    ['an empty body', ''],
  ])('turns a 200 with %s into a generic error', async (_, body) => {
    answer(new Response(body, { status: 200, headers: { 'Content-Type': 'text/html' } }))

    const error = await failure(getAccount())

    expect(error).toMatchObject({ kind: 'unexpected_response', status: 200 })
  })

  it('turns a network failure into a generic error', async () => {
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(new TypeError('Failed to fetch')))

    const error = await failure(getAccount())

    expect(error).toMatchObject({ kind: 'network', status: undefined })
    expect(errorMessage(error)).toContain('could not be reached')
  })

  it('leaves a cancelled request as an abort', async () => {
    const aborted = new DOMException('Aborted', 'AbortError')
    vi.stubGlobal('fetch', vi.fn().mockRejectedValue(aborted))
    const controller = new AbortController()
    controller.abort()

    await expect(api.GET('/account', { signal: controller.signal })).rejects.toBe(aborted)
  })
})
