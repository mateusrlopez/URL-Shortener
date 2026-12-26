import { useState } from 'react'

// A retry clears the error of a query that has no data, and its message has to
// stay, with the focus on its button. Forgotten once there is data.
export function useHeldError(error: Error | null, hasData: boolean): Error | undefined {
  const [held, setHeld] = useState<Error>()

  if (error && !hasData && error !== held) {
    setHeld(error)
  }
  if (hasData && held) {
    setHeld(undefined)
  }
  return hasData ? undefined : held
}
