import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { api } from '../../../api/client'
import { ApiError } from '../../../api/errors'
import type { components } from '../../../api/schema.gen'

type Interval = components['schemas']['TimeSeriesInterval']
export type Event = components['schemas']['Event']

// Each request costs the server, so a part is read when the page of the link is
// opened and on "Try again", never by time, focus or reconnection. Leaving the
// page drops what was read.
const once = {
  staleTime: Infinity,
  gcTime: 0,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
} as const

// The account is part of each key, so that what one account read is never shown
// to another.
const key = (owner: string, id: string, ...part: string[]) => ['metrics', owner, id, ...part]

export function useSummary(owner: string, id: string) {
  return useQuery({
    ...once,
    queryKey: key(owner, id, 'summary'),
    queryFn: async ({ signal }) => {
      const { data, response } = await api.GET('/links/{linkId}/metrics/summary', {
        params: { path: { linkId: id } },
        signal,
      })
      // The clock of the server, which says what today is: that of the browser
      // may be wrong.
      const date = Date.parse(response.headers.get('Date') ?? '')
      return { ...data!, now: Number.isNaN(date) ? undefined : new Date(date).toISOString() }
    },
  })
}

export function useSeries(owner: string, id: string, interval: Interval, enabled = true) {
  return useQuery({
    ...once,
    enabled,
    queryKey: key(owner, id, 'series', interval),
    queryFn: async ({ signal }) => {
      const { data } = await api.GET('/links/{linkId}/metrics/timeseries', {
        params: { path: { linkId: id }, query: { interval } },
        signal,
      })
      return data!.points
    },
  })
}

export function useRankings(owner: string, id: string) {
  return useQuery({
    ...once,
    queryKey: key(owner, id, 'rankings'),
    queryFn: async ({ signal }) =>
      (await api.GET('/links/{linkId}/metrics/rankings', { params: { path: { linkId: id } }, signal })).data!,
  })
}

export function useEvents(owner: string, id: string) {
  return useInfiniteQuery({
    ...once,
    queryKey: key(owner, id, 'events'),
    queryFn: async ({ pageParam, signal }) => {
      const query = pageParam ? { cursor: pageParam } : {}
      return (
        await api.GET('/links/{linkId}/metrics/events', { params: { path: { linkId: id }, query }, signal })
      ).data!
    },
    initialPageParam: undefined as string | undefined,
    // An empty later page is the end of the list: the server removes old days.
    getNextPageParam: (page, pages) => (pages.length > 1 && page.items.length === 0 ? undefined : page.nextCursor),
  })
}

export const isNotFound = (error: unknown) => error instanceof ApiError && error.code === 'not_found'
