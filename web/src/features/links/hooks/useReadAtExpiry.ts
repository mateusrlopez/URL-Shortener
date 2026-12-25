import { useEffect, useRef } from 'react'
import type { Link } from './useLinks'

// The longest wait of setTimeout.
const longest = 2 ** 31 - 1
// While the link is still active after its expiration, because the read failed
// or the clock here is ahead, it is read again, each time after twice as long.
const firstAgain = 5000
const longestAgain = 5 * 60_000

// The status comes from the API: when an active link on the screen reaches its
// expiration, it is read again. Nothing runs while the tab is hidden.
export function useReadAtExpiry(links: Link[], read: () => void) {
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
    let timer: ReturnType<typeof setTimeout>
    let again = firstAgain

    function schedule() {
      clearTimeout(timer)
      if (document.hidden) {
        return
      }
      const wait = next - Date.now()
      let delay = Math.min(wait + 500, longest)
      if (wait <= 0) {
        delay = again
        again = Math.min(again * 2, longestAgain)
      }
      timer = setTimeout(() => {
        if (Date.now() >= next) {
          latest.current()
        }
        schedule()
      }, delay)
    }

    // What expired while nothing ran is read at once.
    function handleVisibility() {
      if (!document.hidden && Date.now() >= next) {
        latest.current()
      }
      schedule()
    }

    schedule()
    document.addEventListener('visibilitychange', handleVisibility)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', handleVisibility)
    }
  }, [next])
}
