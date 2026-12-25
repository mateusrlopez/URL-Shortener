import { useRef, useState } from 'react'

// One call at a time, with its progress and its failure. Not a mutation of the
// query cache, which would keep the passwords and tokens that were sent.
export function useAction() {
  const running = useRef(false)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<unknown>(null)

  async function run(action: () => Promise<void>) {
    // The state alone would let through two calls of the same instant.
    if (running.current) {
      return
    }
    running.current = true
    setPending(true)
    setError(null)
    try {
      await action()
    } catch (thrown) {
      setError(thrown)
    } finally {
      running.current = false
      setPending(false)
    }
  }

  // Forgets the failure, as when what asked for the action is closed.
  const reset = () => setError(null)

  return { run, reset, pending, error }
}
