import { useRef } from 'react'
import { errorMessage } from '../../../api/messages'
import { ErrorState, Loading } from '../../../components/ui'
import { useSummary } from '../hooks/useMetrics'
import { usePart } from '../hooks/usePart'
import { dayMonthYear, dayWords, hourMinute, visitCount } from '../utils/format'

export interface VisitSentenceProps {
  // The account, so that one never sees what another read.
  owner: string
  linkId: string
  createdAt: string
  // The API says that the link is not there.
  onGone: () => void
}

// The visits since the link was created, in one sentence. "today" and
// "yesterday" are days in UTC by the clock of the server, taken from the answer.
export function VisitSentence({ owner, linkId, createdAt, onGone }: VisitSentenceProps) {
  const query = useSummary(owner, linkId)
  const place = useRef<HTMLDivElement>(null)
  const { failure, pending, retry } = usePart(query, onGone, place)

  function content() {
    if (query.data) {
      const { totalVisits, lastVisitAt, now } = query.data
      const since = dayMonthYear(createdAt, now).replaceAll(' ', '\u00a0')
      return (
        <p className="text-sentence sm:text-sentence-wide">
          {totalVisits === 0 ? (
            `No visits since ${since}.`
          ) : (
            <>
              <strong className="font-semibold whitespace-nowrap text-accent-strong">{visitCount(totalVisits)}</strong>
              {` since ${since}`}
              {lastVisitAt &&
                `${totalVisits === 1 ? ': it was' : ', the last one'} ${dayWords(lastVisitAt, now)} at\u00a0${hourMinute(lastVisitAt)}\u00a0UTC`}
              .
            </>
          )}
        </p>
      )
    }
    if (failure) {
      return (
        <ErrorState
          place="line"
          message={`Could not load the visit total. ${errorMessage(failure)}`}
          pending={pending}
          onRetry={retry}
        />
      )
    }
    return <Loading place="line" label="Loading visits…" />
  }

  // The height of the sentence is taken before it arrives.
  return (
    <div
      ref={place}
      tabIndex={-1}
      className="flex min-h-27 flex-col data-center:justify-center sm:min-h-10"
      data-center={query.data ? undefined : true}
    >
      {content()}
    </div>
  )
}
