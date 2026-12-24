import { useEffect, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

const prefix = '#token='

// The token of an email link. It is kept in memory only, and leaves the address
// bar and the history at once.
export function useEmailToken(): string | undefined {
  const { hash, pathname, search } = useLocation()
  const navigate = useNavigate()
  const incoming = hash.startsWith(prefix) ? hash.slice(prefix.length) : undefined
  const [token, setToken] = useState(incoming)

  // Another link opened in the same tab.
  if (incoming && incoming !== token) {
    setToken(incoming)
  }

  useEffect(() => {
    if (incoming !== undefined) {
      navigate({ pathname, search }, { replace: true })
    }
  }, [incoming, pathname, search, navigate])

  return token || undefined
}
