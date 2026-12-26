import { useEffect, useRef, type RefObject } from 'react'
import { useHeldError } from '../../../hooks/useHeldError'
import { isNotFound } from './useMetrics'

interface Query {
  data: unknown
  error: Error | null
  isFetching: boolean
  refetch: () => Promise<{ isSuccess: boolean }>
}

// One part of the metrics: its failure, which stays while it is retried, and
// where the focus goes when the retry takes its button away.
export function usePart(query: Query, onGone: () => void, place: RefObject<HTMLDivElement | null>) {
  const failure = useHeldError(query.error, query.data !== undefined)
  const gone = isNotFound(query.error) || isNotFound(failure)

  const tell = useRef(onGone)
  useEffect(() => {
    tell.current = onGone
  })
  useEffect(() => {
    if (gone) {
      tell.current()
    }
  }, [gone])

  async function retry() {
    const opener = document.activeElement
    const { isSuccess } = await query.refetch()
    // Not taken from where the person went meanwhile.
    if (isSuccess && (document.activeElement === opener || document.activeElement === document.body)) {
      place.current?.focus({ preventScroll: true })
    }
  }

  return { failure, pending: query.isFetching, retry: () => void retry() }
}
