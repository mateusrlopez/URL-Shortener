// What the tests of the link screens share: the application, over an API that the
// test answers.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { StrictMode } from 'react'
import { createMemoryRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { vi } from 'vitest'
import { features } from '../../../app/features'
import { createRoutes } from '../../../app/routes'
import { createQueryClient } from '../../../api/queryClient'
import type { Link } from '../hooks/useLinks'

type Handler = (request: Request) => Response | Promise<Response>

export function problem(status: number, code: string, extra: object = {}, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify({ title: code, status, code, ...extra }), {
    status,
    headers: { 'Content-Type': 'application/problem+json', ...headers },
  })
}

export const invalid = (field: string, code: string) =>
  problem(422, 'validation_failed', { errors: [{ field, code }] })

export const offline = () => Promise.reject(new TypeError('Failed to fetch'))

// A response that the test sends when it wants to.
export function held() {
  let answer!: (response: Response) => void
  const response = new Promise<Response>((resolve) => (answer = resolve))
  return { handler: () => response, answer: (value: Response) => answer(value) }
}

export function aLink(id: string, extra: Partial<Link> = {}): Link {
  return {
    id,
    key: `key${id}`.padEnd(7, 'x'),
    destination: `https://cafe.example/${id}`,
    shortUrl: `http://s.localhost:8080/${`key${id}`.padEnd(7, 'x')}`,
    status: 'active',
    createdAt: '2026-12-24T14:05:00Z',
    ...extra,
  }
}

export const page = (items: Link[], nextCursor?: string) => Response.json({ items, nextCursor })

export interface Call {
  route: string
  query: string
  body: unknown
}

// The API of one browser with a session, and the links of its account.
export function fakeApi(initial: { verified?: boolean; links?: Link[] } = {}) {
  const state = {
    email: 'ana@mail.example',
    session: true,
    verified: initial.verified ?? true,
    links: initial.links ?? [],
  }
  const calls: Call[] = []
  const handlers = new Map<string, Handler>()
  handlers.set('GET /account', () =>
    state.session
      ? Response.json({ firstName: 'Ana', lastName: 'Souza', email: state.email, emailVerified: state.verified })
      : problem(401, 'unauthenticated'),
  )
  handlers.set('POST /auth/refresh', () => problem(401, 'session_ended'))
  handlers.set('POST /auth/logout', () => {
    state.session = false
    return new Response(null, { status: 204 })
  })
  handlers.set('POST /auth/login', () => {
    state.session = true
    return new Response(null, { status: 204 })
  })
  handlers.set('GET /links', () => page(state.links))

  vi.stubGlobal('fetch', async (request: Request) => {
    const url = new URL(request.url)
    const route = `${request.method} ${url.pathname.replace('/api/v1', '')}`
    const text = await request.clone().text()
    calls.push({ route, query: url.search, body: text ? JSON.parse(text) : undefined })
    // Each link that the account has is read by its ID.
    const link = state.links.find((candidate) => route === `GET /links/${candidate.id}`)
    const handler = handlers.get(route) ?? (link ? () => Response.json(link) : undefined)
    if (!handler) {
      return problem(404, 'not_found')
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

export function openApp(path = '/') {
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
  const address = () => router.state.location.pathname + router.state.location.search
  return { client, router, address }
}

// jsdom has the element, but not what showModal and close do.
export function stubDialog() {
  HTMLDialogElement.prototype.showModal = function () {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function () {
    this.removeAttribute('open')
  }
}

export const field = (label: string) => screen.getByLabelText<HTMLInputElement>(label)
export const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })
export const findButton = (name: string) => screen.findByRole<HTMLButtonElement>('button', { name })
export const rows = () => screen.queryAllByRole('listitem')
