import { useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import type { Middleware } from 'openapi-fetch'
import { useEffect } from 'react'
import { api } from '../../api/client'
import { ApiError } from '../../api/errors'
import type { components } from '../../api/schema.gen'

type Account = components['schemas']['Account']

// Why there is no session, to say so on the login screen.
export type SessionEnd = 'logged-out' | 'password-changed' | 'ended'

export type Session = { account: Account } | { account: null; reason?: SessionEnd }

export const sessionKey = ['session'] as const

// Held by whatever replaces or clears the cookies, in every tab of this origin,
// so that a refresh never answers after a logout or a login and brings the
// session before it back. Not reentrant.
function withSessionLock<T>(run: () => Promise<T>): Promise<T> {
  // then() only unwraps the type of the lock's answer.
  return navigator.locks ? navigator.locks.request('session', run).then((value) => value) : run()
}

// --- Refresh of an expired access token ------------------------------------

const endedListeners = new Set<() => void>()
// A refresh that hangs would hold the lock, and with it the refresh, login and
// logout of every tab. Longer than NGINX waits for an instance (10 s), so that
// only a stalled connection reaches it: a refresh given up on while the server
// still answers would lose the new token.
export const refreshTimeLimit = 15_000
let refreshing: Promise<void> | undefined
// Counts the refreshes that worked, so that a request sent before one of them
// is only sent again, without another refresh.
let generation = 0

// Past the time limit it is a network failure like any other.
async function requestRefresh() {
  const limit = new AbortController()
  const timer = setTimeout(() => limit.abort(), refreshTimeLimit)
  try {
    await api.POST('/auth/refresh', { signal: limit.signal })
  } catch (error) {
    throw limit.signal.aborted ? new ApiError('network', { cause: error }) : error
  } finally {
    clearTimeout(timer)
  }
}

function refresh(): Promise<void> {
  refreshing ??= withSessionLock(requestRefresh)
    .then(
      () => {
        generation++
      },
      (error: unknown) => {
        // Only this answer ends the session: no network or a 5xx does not.
        if (error instanceof ApiError && error.code === 'session_ended') {
          endedListeners.forEach((listener) => listener())
        }
        throw error
      },
    )
    .finally(() => {
      refreshing = undefined
    })
  return refreshing
}

const sent = new WeakMap<Request, { copy: Request; generation: number }>()

// One refresh and one new attempt. The new attempt goes straight to fetch, so
// its failure never comes back here.
const refreshMiddleware: Middleware = {
  onRequest({ request }) {
    // Before the body is consumed.
    sent.set(request, { copy: request.clone(), generation })
  },
  async onError({ request, error, options }) {
    const first = sent.get(request)
    if (!first || !(error instanceof ApiError) || error.code !== 'unauthenticated') {
      return
    }
    if (first.generation === generation) {
      await refresh()
    }
    return options.fetch(first.copy)
  },
}

api.use(refreshMiddleware)

// --- The session in the cache, and in the other tabs ------------------------

export function useSession() {
  const client = useQueryClient()
  return useQuery({
    queryKey: sessionKey,
    staleTime: 30_000,
    queryFn: async ({ signal }): Promise<Session> => {
      try {
        const { data } = await api.GET('/account', { signal })
        return { account: data! }
      } catch (error) {
        if (error instanceof ApiError && error.code === 'session_ended') {
          // Keeps the reason it ended for.
          const known = client.getQueryData<Session>(sessionKey)
          return known && !known.account ? known : { account: null }
        }
        throw error
      }
    },
  })
}

const channel = typeof BroadcastChannel === 'function' ? new BroadcastChannel('session') : undefined

// - changed: another session, or none.
// - verified: the same session, whose account may now be verified.
type Message = 'changed' | 'verified'

function tellOtherTabs(message: Message = 'changed') {
  channel?.postMessage(message)
}

// Reads the account again, here and in the other tabs, and leaves alone what
// was typed and cached.
export function accountVerified(client: QueryClient) {
  void client.invalidateQueries({ queryKey: sessionKey })
  tellOtherTabs('verified')
}

// The session is over in this tab: nothing of the account stays in the cache.
async function clearSession(client: QueryClient, reason: SessionEnd) {
  await client.cancelQueries()
  client.removeQueries({ predicate: (query) => query.queryKey[0] !== sessionKey[0] })
  client.getMutationCache().clear()
  client.setQueryData<Session>(sessionKey, { account: null, reason })
}

export async function endSession(client: QueryClient, reason: SessionEnd) {
  await clearSession(client, reason)
  tellOtherTabs()
}

export async function logIn(client: QueryClient, email: string, password: string) {
  await withSessionLock(() => api.POST('/auth/login', { body: { email, password } }))
  client.getMutationCache().clear()
  tellOtherTabs()
  // Drops what belonged to whoever was here before, and reads the account.
  await client.resetQueries()
}

export async function logOut(client: QueryClient) {
  await withSessionLock(() => api.POST('/auth/logout'))
  await endSession(client, 'logged-out')
}

// Follows the end of the session and what other tabs do. Used once, by the
// layout.
export function useSessionSync() {
  const client = useQueryClient()

  useEffect(() => {
    function ended() {
      // A visitor without a session had none to end.
      if (client.getQueryData<Session>(sessionKey)?.account) {
        void endSession(client, 'ended')
      }
    }
    function heard({ data }: MessageEvent<Message>) {
      if (data === 'verified') {
        void client.invalidateQueries({ queryKey: sessionKey })
      } else {
        // Another tab logged in or out: nothing on this one can be trusted.
        void client.resetQueries()
      }
    }
    endedListeners.add(ended)
    channel?.addEventListener('message', heard)
    return () => {
      endedListeners.delete(ended)
      channel?.removeEventListener('message', heard)
    }
  }, [client])
}
