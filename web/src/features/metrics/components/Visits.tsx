import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import { errorMessage } from '../../../api/messages'
import { Button, Card, ErrorState, Loading } from '../../../components/ui'
import { cx } from '../../../utils/cx'
import type { Event, useEvents } from '../hooks/useMetrics'
import { usePart } from '../hooks/usePart'
import { eventTime } from '../utils/format'
import { Name } from './Rankings'

const columns = [
  { title: 'Time (UTC)', width: '16%' },
  { title: 'IP address', width: '17%' },
  { title: 'Referrer domain', width: '24%' },
  { title: 'Browser', width: '16%' },
  { title: 'Operating system', width: '16%' },
  { title: 'Device', width: '11%' },
]

const cell = 'border-b border-line px-3 py-2.5 text-left align-top font-normal'
// The time stays in place while the rest scrolls.
const first = 'sticky left-0 z-1 border-r border-r-line bg-surface pl-4 whitespace-nowrap sm:border-r-0 sm:pl-6'
// The ring of a focused row is drawn by its time, which stays in place: it goes
// around what shows of the row, however far the table is scrolled.
const ring =
  '[tr:focus-visible>&]:after:pointer-events-none [tr:focus-visible>&]:after:absolute [tr:focus-visible>&]:after:inset-y-0 [tr:focus-visible>&]:after:left-0 [tr:focus-visible>&]:after:w-[100cqw] [tr:focus-visible>&]:after:border-2 [tr:focus-visible>&]:after:border-accent-strong [tr:last-child:focus-visible>&]:after:rounded-b-[calc(var(--radius-box)-1px)]'

function Value({ value, none }: { value?: string; none: string }) {
  return <td className={cx(cell, value === undefined && 'text-muted')}>{value === undefined ? none : <Name>{value}</Name>}</td>
}

function Table({ rows }: { rows: Event[] }) {
  const scroller = useRef<HTMLDivElement>(null)
  const [more, setMore] = useState(false)

  // The fade says that there is more to the right.
  function measure() {
    const element = scroller.current!
    setMore(element.scrollLeft + element.clientWidth < element.scrollWidth - 1)
  }

  useLayoutEffect(() => {
    measure()
    if (typeof ResizeObserver !== 'function') {
      return
    }
    const observer = new ResizeObserver(measure)
    observer.observe(scroller.current!)
    return () => observer.disconnect()
  }, [])

  return (
    <Card
      flush
      // The ring of the scroller goes around the card: the fixed column would
      // hide part of it.
      className="relative has-[>[role=region]:focus-visible]:outline-2 has-[>[role=region]:focus-visible]:outline-offset-2 has-[>[role=region]:focus-visible]:outline-accent-strong"
    >
      <div
        ref={scroller}
        tabIndex={0}
        role="region"
        aria-label="Individual visits"
        onScroll={measure}
        className="peer scrollbar-persistent @container overflow-x-auto rounded-[calc(var(--radius-box)-1px)] focus-visible:outline-0"
      >
        <table className="w-full min-w-225 table-fixed border-separate border-spacing-0 text-sm tabular-nums">
          <colgroup>
            {columns.map((column) => (
              <col key={column.title} style={{ width: column.width }} />
            ))}
          </colgroup>
          <thead>
            <tr>
              {columns.map((column, i) => (
                <th key={column.title} scope="col" className={cx(cell, 'text-muted', i === 0 && first)}>
                  {column.title}
                </th>
              ))}
            </tr>
          </thead>
          <tbody className="[&>tr:last-child>*]:border-b-0">
            {rows.map((row, i) => (
              <tr key={i} tabIndex={-1} data-row={i} className="focus-visible:outline-0">
                <th scope="row" className={cx(cell, first, ring)}>
                  {eventTime(row.occurredAt)}
                </th>
                <td className={cx(cell, 'whitespace-nowrap')}>{row.maskedIp}</td>
                <Value value={row.referrerDomain} none="No referrer" />
                <Value value={row.browser} none="Unknown" />
                <Value value={row.operatingSystem} none="Unknown" />
                <Value value={row.device} none="Unknown" />
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {more && (
        <span
          aria-hidden="true"
          className="pointer-events-none peer-has-[tr:focus-visible]:hidden absolute top-px right-px bottom-[0.6875rem] w-6 rounded-r-[calc(var(--radius-box)-1px)] bg-linear-to-l from-background to-transparent"
        />
      )}
    </Card>
  )
}

export function Visits({ query, onGone }: { query: ReturnType<typeof useEvents>; onGone: () => void }) {
  const place = useRef<HTMLDivElement>(null)
  const first = usePart(query, onGone, place)
  const rows = query.data?.pages.flatMap((page) => page.items) ?? []
  // The row that gets the focus, once it is on the page.
  const wanted = useRef<{ row: number; total: number; opener: Element | null }>(null)
  const [, render] = useState(0)

  useEffect(() => {
    const next = wanted.current
    if (!next || rows.length < next.total) {
      return
    }
    wanted.current = null
    const active = document.activeElement
    // Not taken from where the person went meanwhile.
    if (active !== next.opener && active !== document.body) {
      return
    }
    const row = place.current?.querySelector<HTMLElement>(`[data-row="${next.row}"]`)
    ;(row ?? place.current?.querySelector<HTMLElement>('[role="region"]'))?.focus()
  })

  async function loadMore() {
    // One click at a time.
    if (query.isFetchingNextPage) {
      return
    }
    const opener = document.activeElement
    const before = rows.length
    const { isError, data } = await query.fetchNextPage({ cancelRefetch: false })
    if (!isError && data) {
      wanted.current = { row: before, total: data.pages.flatMap((page) => page.items).length, opener }
      render((times) => times + 1)
    }
  }

  function content() {
    if (!query.data) {
      return (
        <Card>
          <div className="grid min-h-40">
            {first.failure ? (
              <ErrorState
                place="fill"
                message={`Could not load the visits. ${errorMessage(first.failure)}`}
                pending={first.pending}
                onRetry={first.retry}
              />
            ) : (
              <Loading place="fill" label="Loading the visits…" />
            )}
          </div>
        </Card>
      )
    }
    if (rows.length === 0 && !query.hasNextPage) {
      return (
        <Card>
          <p className="flex min-h-40 items-center justify-center text-muted">No visits to list.</p>
        </Card>
      )
    }
    const failed = query.isFetchNextPageError
    return (
      <>
        <Table rows={rows} />
        {query.hasNextPage && (
          <div className="flex flex-col items-center gap-3 text-center">
            {failed && (
              <p role="alert" className="text-balance text-danger">
                Could not load more visits. {errorMessage(query.error)}
              </p>
            )}
            {/* One button, so that it keeps the focus when it fails. */}
            <Button
              variant="secondary"
              className="self-stretch sm:self-center"
              pending={query.isFetchingNextPage}
              onClick={() => void loadMore()}
            >
              {failed ? 'Try again' : 'Load more'}
            </Button>
          </div>
        )}
      </>
    )
  }

  return (
    <div ref={place} tabIndex={-1} className="flex flex-col gap-4">
      {content()}
    </div>
  )
}
