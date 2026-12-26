// What the tests of the metrics share: the two parts of the page of a link, over
// an API that the test answers.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import { vi } from 'vitest'
import { createQueryClient } from '../../../api/queryClient'
import { LinkMetrics, VisitSentence } from '..'

type Handler = (request: Request) => Response | Promise<Response>

// The server says it is 24 December 2026, 14:50 UTC.
export const serverNow = 'Thu, 24 Dec 2026 14:50:00 GMT'

export const json = (body: unknown) => Response.json(body, { headers: { Date: serverNow } })

export const problem = (status: number, code: string) =>
  new Response(JSON.stringify({ title: code, status, code }), {
    status,
    headers: { 'Content-Type': 'application/problem+json' },
  })

export const offline = () => Promise.reject(new TypeError('Failed to fetch'))

// A response that the test sends when it wants to.
export function held() {
  let answer!: (response: Response) => void
  const response = new Promise<Response>((resolve) => (answer = resolve))
  return { handler: () => response, answer: (value: Response) => answer(value) }
}

const day = 86_400_000
const firstDay = Date.UTC(2026, 10, 25)
const iso = (time: number) => new Date(time).toISOString()

// 30 days up to 24 December, with the visits given by index.
export const daily = (visits: Record<number, number> = {}) => ({
  interval: 'day',
  points: Array.from({ length: 30 }, (_, i) => ({ start: iso(firstDay + i * day), visits: visits[i] ?? 0 })),
})

// The hours of those days up to 14:00 of the last one, with the visits given by
// day and hour, as "29:14". A test that walks through the days asks for only the
// last ones, so that the chart is drawn fewer times.
export const hourly = (visits: Record<string, number> = {}, days = 30) => ({
  interval: 'hour',
  points: Array.from({ length: (days - 1) * 24 + 15 }, (_, i) => {
    const day = 30 - days + Math.floor(i / 24)
    return { start: iso(firstDay + (30 - days) * 86_400_000 + i * 3_600_000), visits: visits[`${day}:${i % 24}`] ?? 0 }
  }),
})

export const rankings = (extra: object = {}) => ({
  referrerDomains: [{ name: 'search.example', visits: 3 }, { visits: 1 }],
  browsers: [{ name: 'Chrome', visits: 4 }],
  operatingSystems: [{ name: 'Android', visits: 4 }],
  devices: [{ name: 'Mobile', visits: 4 }],
  ...extra,
})

export const visit = (second: number, extra: object = {}) => ({
  occurredAt: `2026-12-24T14:32:${String(second).padStart(2, '0')}Z`,
  maskedIp: '203.0.113.x',
  referrerDomain: 'search.example',
  browser: 'Chrome',
  operatingSystem: 'Android',
  device: 'Mobile',
  ...extra,
})

export const metricsPath = (id: string, view: string) => `/links/${id}/metrics/${view}`

export function fakeApi(id = '1') {
  const calls: { route: string; query: string }[] = []
  const handlers = new Map<string, Handler>()
  const on = (route: string, handler: Handler) => handlers.set(route, handler)
  on('summary', () => json({ totalVisits: 4812, lastVisitAt: '2026-12-24T14:32:00Z' }))
  on('timeseries?interval=day', () => json(daily({ 28: 6, 29: 4 })))
  on('timeseries?interval=hour', () => json(hourly({ '29:14': 4, '28:9': 6 })))
  on('rankings', () => json(rankings()))
  on('events', () => json({ items: [visit(2), visit(1)] }))

  vi.stubGlobal('fetch', async (request: Request) => {
    const url = new URL(request.url)
    const route = url.pathname.replace(`/api/v1/links/${id}/metrics/`, '')
    calls.push({ route, query: url.search })
    const handler = handlers.get(route === 'timeseries' ? route + url.search : route)
    return handler ? (await handler(request)).clone() : problem(404, 'not_found')
  })

  return {
    on,
    calls,
    sent: (route: string) => calls.filter((call) => `${call.route}${call.query}`.startsWith(route)),
  }
}

export function show({ owner = 'ana@mail.example', createdAt = '2026-11-03T09:12:00Z' } = {}) {
  const client = createQueryClient()
  client.setDefaultOptions({ queries: { ...client.getDefaultOptions().queries, retryDelay: 0 } })
  const onGone = vi.fn()
  const tree = (account: string) => (
    <QueryClientProvider client={client}>
      <VisitSentence owner={account} linkId="1" createdAt={createdAt} onGone={onGone} />
      <LinkMetrics owner={account} linkId="1" onGone={onGone} />
    </QueryClientProvider>
  )
  const view = render(tree(owner))
  return {
    client: client as QueryClient,
    onGone,
    unmount: view.unmount,
    as: (account: string) => view.rerender(tree(account)),
  }
}

export const button = (name: string) => screen.getByRole<HTMLButtonElement>('button', { name })
export const findButton = (name: string) => screen.findByRole<HTMLButtonElement>('button', { name })
export const items = (name: string) =>
  Array.from(screen.getByRole('list', { name }).querySelectorAll('li'), (li) => li.textContent)
export const bodyRows = () => Array.from(document.querySelectorAll('tbody tr'))
export const alerts = () => screen.queryAllByRole('alert').map((alert) => alert.textContent)
