import { Fragment, useRef } from 'react'
import { errorMessage } from '../../../api/messages'
import type { components } from '../../../api/schema.gen'
import { Card, ErrorState, Loading } from '../../../components/ui'
import { cx } from '../../../utils/cx'
import { useRankings } from '../hooks/useMetrics'
import { usePart } from '../hooks/usePart'
import { count, visible } from '../utils/format'

type Rankings = components['schemas']['Rankings']

const lists: { key: keyof Rankings; title: string; none: string }[] = [
  { key: 'referrerDomains', title: 'Referrer domains', none: 'No referrer' },
  { key: 'browsers', title: 'Browsers', none: 'Unknown browser' },
  { key: 'operatingSystems', title: 'Operating systems', none: 'Unknown system' },
  { key: 'devices', title: 'Devices', none: 'Unknown device' },
]

const grid = 'grid grid-cols-1 gap-4 sm:grid-cols-2'

// A long name breaks after its dots. Untrusted: text only, never a link.
export function Name({ children }: { children: string }) {
  const parts = visible(children).split('.')
  return (
    <bdi dir="ltr">
      {parts.map((part, i) => (
        <Fragment key={i}>
          {part}
          {i < parts.length - 1 && (
            <>
              .<wbr />
            </>
          )}
        </Fragment>
      ))}
    </bdi>
  )
}

function Ranking({ title, none, entries }: { title: string; none: string; entries: Rankings[keyof Rankings] }) {
  const max = Math.max(1, ...entries.map((entry) => entry.visits))
  return (
    <Card className="flex flex-col gap-2">
      <div className="flex items-baseline justify-between gap-2">
        <h3 className="font-semibold">{title}</h3>
        {entries.length === 10 && <span className="text-xs text-muted">Top 10</span>}
      </div>
      <ol aria-label={title} className="flex flex-col">
        {entries.map((entry, i) => (
          <li
            key={i}
            className="grid min-h-8 grid-cols-[minmax(0,2fr)_minmax(0,1fr)_3.75rem] items-center gap-2 py-1.5 text-sm sm:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)_4.75rem] sm:gap-3"
          >
            <span className={cx('wrap-anywhere', entry.name === undefined && 'text-muted')}>
              {entry.name === undefined ? none : <Name>{entry.name}</Name>}
            </span>
            <span aria-hidden="true" className="block h-2">
              <span
                className="block h-2 min-w-0.5 rounded-[0.125rem] bg-accent"
                style={{ width: `${(entry.visits / max) * 100}%` }}
              />
            </span>
            <span className="justify-self-end whitespace-nowrap tabular-nums">{count(entry.visits)}</span>
          </li>
        ))}
      </ol>
    </Card>
  )
}

export function RankingCards({
  query,
  onGone,
}: {
  query: ReturnType<typeof useRankings>
  onGone: () => void
}) {
  const place = useRef<HTMLDivElement>(null)
  const { failure, pending, retry } = usePart(query, onGone, place)

  function content() {
    if (query.data) {
      const data = query.data
      return (
        <div className={grid}>
          {lists.map(({ key, title, none }) => (
            <Ranking key={key} title={title} none={none} entries={data[key]} />
          ))}
        </div>
      )
    }
    if (failure) {
      return (
        <Card>
          <div className="grid min-h-40">
            <ErrorState
              place="fill"
              message={`Could not load the rankings. ${errorMessage(failure)}`}
              pending={pending}
              onRetry={retry}
            />
          </div>
        </Card>
      )
    }
    return (
      <div className={grid}>
        {lists.map(({ key, title }) => (
          <Card key={key} className="flex flex-col gap-2">
            <h3 className="font-semibold">{title}</h3>
            <div className="h-40">
              <Loading place="fill" />
            </div>
          </Card>
        ))}
      </div>
    )
  }

  return (
    <div ref={place} tabIndex={-1}>
      {content()}
    </div>
  )
}
