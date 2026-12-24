import { useEffect, useState } from 'react'

// Screen readers often skip a status that appears with its text already in it:
// the live region has to be on the page first. False until it is, so that the
// text is added afterwards.
export function useFilled(): boolean {
  const [filled, setFilled] = useState(false)

  useEffect(() => {
    const timer = setTimeout(() => setFilled(true), 100)
    return () => clearTimeout(timer)
  }, [])

  return filled
}
