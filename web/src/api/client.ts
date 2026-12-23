import createClient from 'openapi-fetch'
import { ApiError, errorFromResponse } from './errors'
import type { paths } from './schema.gen'

// The session is in HttpOnly cookies, which the browser sends by itself:
// nothing here reads or stores a token.
export const api = createClient<paths>({
  // Same origin. Absolute, because Request refuses a relative URL in tests.
  baseUrl: new URL('/api/v1', window.location.origin).href,
  credentials: 'same-origin',
  fetch: apiFetch,
})

// Every failure is thrown as an ApiError, so a call only returns on success. A
// cancelled request stays an abort.
async function apiFetch(request: Request): Promise<Response> {
  let response: Response
  let body: string
  try {
    response = await fetch(request)
    body = await response.text()
  } catch (cause) {
    if (request.signal.aborted) {
      throw cause
    }
    throw new ApiError('network', { cause })
  }

  if (!response.ok) {
    throw errorFromResponse(response, body)
  }
  if (!followsContract(response.status, body)) {
    throw new ApiError('unexpected_response', { status: response.status })
  }
  return new Response(body || null, response)
}

// A 200 or a 201 of the contract always has a JSON body, and no success has a
// body of another kind.
function followsContract(status: number, body: string): boolean {
  if (body === '') {
    return status !== 200 && status !== 201
  }
  try {
    JSON.parse(body)
    return true
  } catch {
    return false
  }
}
