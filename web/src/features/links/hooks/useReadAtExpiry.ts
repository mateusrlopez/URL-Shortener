import { useEffect, useRef } from 'react'
import type { Link } from './useLinks'

// The longest wait of setTimeout.
const longest = 2 ** 31 - 1
// Between reads while the clock here says expired and the server not yet.
const again = 5000

// The status comes from the API: when an active link on the screen reaches its
// expiration, it is read again.
export function useReadAtExpiry(links: Link[], readAt: number, read: () => void) {
  const next = Math.min(
    ...links.filter((link) => link.status === 'active' && link.expiresAt).map((link) => Date.parse(link.expiresAt!)),
  )
  const latest = useRef(read)
  useEffect(() => {
    latest.current = read
  })

  useEffect(() => {
    if (next === Infinity) {
      return
    }
    const wait = next - Date.now()
    const timer = setTimeout(() => latest.current(), Math.min(wait > 0 ? wait + 500 : again, longest))
    return () => clearTimeout(timer)
  }, [next, readAt])
}
