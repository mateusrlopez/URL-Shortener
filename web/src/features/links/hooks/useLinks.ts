import { useInfiniteQuery, useQuery, type InfiniteData, type QueryClient } from '@tanstack/react-query'
import { api } from '../../../api/client'
import type { components } from '../../../api/schema.gen'

export type Link = components['schemas']['Link']
type LinkPage = components['schemas']['LinkPage']
type List = InfiniteData<LinkPage, string | undefined>

// The account is part of each key, so that what one account read is never shown
// to another.
const listKey = (owner: string) => ['links', owner, 'list'] as const
const linkKey = (owner: string, id: string) => ['links', owner, 'one', id] as const

export function useLinkList(owner: string) {
  return useInfiniteQuery({
    queryKey: listKey(owner),
    queryFn: async ({ pageParam, signal }) => {
      const query = pageParam ? { cursor: pageParam } : {}
      return (await api.GET('/links', { params: { query }, signal })).data!
    },
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.nextCursor,
  })
}

async function readLink(id: string, signal: AbortSignal): Promise<Link> {
  return (await api.GET('/links/{linkId}', { params: { path: { linkId: id } }, signal })).data!
}

const linkQuery = (owner: string, id: string) => ({
  queryKey: linkKey(owner, id),
  queryFn: ({ signal }: { signal: AbortSignal }) => readLink(id, signal),
})

export function useLink(owner: string, id: string) {
  return useQuery(linkQuery(owner, id))
}

// Changes rows of a list that was read. It never starts one: after a logout there
// is nothing to change, and nothing may come back.
function changeRows(client: QueryClient, owner: string, change: (items: Link[], page: number) => Link[]) {
  client.setQueryData<List>(listKey(owner), (list) => {
    return list && { ...list, pages: list.pages.map((page, i) => ({ ...page, items: change(page.items, i) })) }
  })
}

// The new link is the first of the list at once, and the list is read again.
export async function addCreated(client: QueryClient, owner: string, link: Link) {
  // A read that started before the creation would not have it.
  await client.cancelQueries({ queryKey: listKey(owner) })
  changeRows(client, owner, (items, page) => {
    const others = items.filter((item) => item.id !== link.id)
    return page === 0 ? [link, ...others] : others
  })
  void client.invalidateQueries({ queryKey: listKey(owner) })
}

export function readListAgain(client: QueryClient, owner: string) {
  void client.invalidateQueries({ queryKey: listKey(owner) })
}

// For a deactivation that may have happened without this browser knowing.
export function readAgain(client: QueryClient, owner: string, id: string) {
  void client.invalidateQueries({ queryKey: linkKey(owner, id) })
  readListAgain(client, owner)
}

// Deactivates and reads the link again, so that the status shown is the one the
// server has. It fails unless both work: repeating it is not an error.
export async function deactivate(client: QueryClient, owner: string, id: string) {
  await api.POST('/links/{linkId}/deactivate', { params: { path: { linkId: id } } })
  // A read that started before would answer with the old status.
  await client.cancelQueries({ queryKey: linkKey(owner, id) })
  const link = await client.fetchQuery({ ...linkQuery(owner, id), staleTime: 0, retry: false })
  await client.cancelQueries({ queryKey: listKey(owner) })
  changeRows(client, owner, (items) => items.map((item) => (item.id === id ? link : item)))
  return link
}
