// What the tests of the account screens share: the application, over an API that
// the test answers.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { StrictMode } from 'react'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { vi } from 'vitest'
import { features } from '../../../app/features'
import { createQueryClient } from '../../../api/queryClient'
import { createRoutes } from '../../../app/routes'

type Handler = (request: Request) => Response | Promise<Response>

export const empty = (status = 204) => new Response(null, { status })

export function problem(status: number, code: string, extra: object = {}, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify({ title: code, status, code, ...extra }), {
    status,
    headers: { 'Content-Type': 'application/problem+json', ...headers },
  })
}

export function invalid(field: string, code: string) {
  return problem(422, 'validation_failed', { errors: [{ field, code }] })
}

export const offline = () => Promise.reject(new TypeError('Failed to fetch'))

// A response that the test sends when it wants to.
export function held() {
  let answer!: (response: Response) => void
  const response = new Promise<Response>((resolve) => (answer = resolve))
  return { handler: () => response, answer: (value: Response) => answer(value) }
}

export interface Call {
  route: string
  body: unknown
}

// The API of one browser: its session, and what each route answers.
export function fakeApi(initial: { session?: 'none' | 'valid' | 'expired'; email?: string; firstName?: string; lastName?: string; verified?: boolean } = {}) {
  const state = {
    session: initial.session ?? 'none',
    email: initial.email ?? 'ana@mail.example',
    firstName: initial.firstName ?? 'Ana',
    lastName: initial.lastName ?? 'Souza',
    verified: initial.verified ?? true,
  }
  const calls: Call[] = []
  const handlers = new Map<string, Handler>()
  const unauthenticated = () => problem(401, 'unauthenticated')
  handlers.set('GET /account', () =>
    state.session === 'valid' ? Response.json({
          firstName: state.firstName,
          lastName: state.lastName,
          email: state.email,
          emailVerified: state.verified,
        }) : unauthenticated(),
  )
  handlers.set('POST /auth/refresh', () => {
    if (state.session === 'none') {
      return problem(401, 'session_ended')
    }
    state.session = 'valid'
    return empty()
  })
  handlers.set('POST /auth/login', () => {
    state.session = 'valid'
    return empty()
  })
  handlers.set('POST /auth/logout', () => {
    state.session = 'none'
    return empty()
  })

  // The home page is the links, which these tests do not look at.
  handlers.set('GET /links', () => Response.json({ items: [] }))

  vi.stubGlobal('fetch', async (request: Request) => {
    const route = `${request.method} ${new URL(request.url).pathname.replace('/api/v1', '')}`
    const text = await request.clone().text()
    calls.push({ route, body: text ? JSON.parse(text) : undefined })
    const handler = handlers.get(route)
    if (!handler) {
      throw new Error(`no answer for ${route}`)
    }
    // A response can be read only once.
    return (await handler(request)).clone()
  })

  return {
    state,
    calls,
    on: (route: string, handler: Handler) => handlers.set(route, handler),
    sent: (route: string) => calls.filter((call) => call.route === route),
  }
}

export function openApp(path: string) {
  const client = createQueryClient()
  client.setDefaultOptions({
    queries: { ...client.getDefaultOptions().queries, retryDelay: 0 },
    mutations: client.getDefaultOptions().mutations,
  })
  const router = createMemoryRouter(createRoutes(features), { initialEntries: [path] })
  render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
  const address = () => router.state.location.pathname + router.state.location.search + router.state.location.hash
  return { client, router, address }
}

export const heading = (name: string) => screen.findByRole('heading', { level: 1, name })
export const field = (label: string) => screen.getByLabelText<HTMLInputElement>(label)
export const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })
