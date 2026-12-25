import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect } from 'react'
import { endSession, onOtherTab, onSessionEnded, readSession, sessionKey, type Session } from '../utils/session'

export function useSession() {
  const client = useQueryClient()
  return useQuery({
    queryKey: sessionKey,
    staleTime: 30_000,
    queryFn: ({ signal }) => readSession(client, signal),
  })
}

// Follows the end of the session and what other tabs do. Used once, by the
// application.
export function useSessionSync() {
  const client = useQueryClient()

  useEffect(() => {
    const stopEnded = onSessionEnded(() => {
      // A visitor without a session had none to end.
      if (client.getQueryData<Session>(sessionKey)?.account) {
        void endSession(client, 'ended')
      }
    })
    const stopHearing = onOtherTab((message) => {
      if (message === 'verified') {
        void client.invalidateQueries({ queryKey: sessionKey })
      } else {
        // Another tab logged in or out: nothing on this one can be trusted.
        void client.resetQueries()
      }
    })
    return () => {
      stopEnded()
      stopHearing()
    }
  }, [client])
}
