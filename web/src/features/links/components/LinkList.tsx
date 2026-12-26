import { useRef, useState } from 'react'
import { Link as RouterLink } from 'react-router'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import { Button, Card, CopyButton, EmptyState, ErrorState, Loading, Status, Toast } from '../../../components/ui'
import { cx } from '../../../utils/cx'
import { useHeldError } from '../../../hooks/useHeldError'
import { useLinkList, type Link } from '../hooks/useLinks'
import { useReadAtExpiry } from '../hooks/useReadAtExpiry'
import { shownAddress } from '../utils/address'
import { shortDate } from '../../../utils/dates'
import { visible } from '../utils/destination'
import { focusContent } from '../utils/focus'
import { ShortAddress } from './ShortAddress'

function failureMessage(what: string, error: unknown) {
  const network = error instanceof ApiError && error.kind === 'network'
  return `Could not load ${what}. ${network ? 'Check your connection and try again.' : errorMessage(error)}`
}

export function LinkList({ owner }: { owner: string }) {
  const list = useLinkList(owner)
  const failure = useHeldError(list.error, list.data !== undefined)
  // The button whose copy failed, to give the focus back to.
  const [copyFailed, setCopyFailed] = useState<HTMLElement>()
  const rows = useRef<HTMLUListElement>(null)
  const loadingMore = useRef(false)
  const moreFailed = useRef<HTMLDivElement>(null)

  // Each link once, whatever two reads of pages may have answered.
  const links = [...new Map(list.data?.pages.flatMap((page) => page.items).map((link) => [link.id, link])).values()]
  useReadAtExpiry(links, () => void list.refetch())

  async function loadMore(opener: Element | null) {
    if (loadingMore.current) {
      return
    }
    loadingMore.current = true
    const before = links.length
    const { isError } = await list.fetchNextPage()
    loadingMore.current = false
    // To the first new row, or to the retry that took the place of the button,
    // unless the person moved on in the meantime.
    if (document.activeElement === opener || document.activeElement === document.body) {
      // After what arrived is on the page.
      setTimeout(() => {
        const next = isError ? moreFailed.current?.querySelector('button') : rows.current?.querySelectorAll('a')[before]
        next?.focus()
      })
    }
  }

  async function retry() {
    const opener = document.activeElement
    const { isSuccess } = await list.refetch()
    if (isSuccess) {
      focusContent(opener)
    }
  }

  return (
    <>
      <h2 className="mt-5">Your links</h2>
      <Card flush>
        {list.data === undefined ? (
          failure ? (
            <ErrorState
              place="within"
              message={failureMessage('your links', failure)}
              pending={list.isFetching}
              onRetry={() => void retry()}
            />
          ) : (
            <Loading label="Loading your links…" />
          )
        ) : links.length === 0 ? (
          <div className="px-4">
            <EmptyState title="No links yet">Paste a destination above to create your first link.</EmptyState>
          </div>
        ) : (
          <ul ref={rows} aria-label="Your links">
            {links.map((link) => (
              <Row key={link.id} link={link} onCopyFailure={setCopyFailed} />
            ))}
          </ul>
        )}
      </Card>
      {list.isFetchNextPageError ? (
        <div ref={moreFailed}>
          <ErrorState
            place="after"
            message={failureMessage('more links', list.error)}
            pending={list.isFetchingNextPage}
            onRetry={() => void loadMore(document.activeElement)}
          />
        </div>
      ) : (
        list.hasNextPage && (
          <Button
            variant="secondary"
            className="sm:self-center"
            pending={list.isFetchingNextPage}
            onClick={(event) => void loadMore(event.currentTarget)}
          >
            Load more
          </Button>
        )
      )}
      {copyFailed && (
        <Toast
          onClose={() => {
            setCopyFailed(undefined)
            copyFailed.focus()
          }}
        >
          Copying failed. Open the link and copy its address by hand.
        </Toast>
      )}
    </>
  )
}

function Row({ link, onCopyFailure }: { link: Link; onCopyFailure: (button: HTMLElement) => void }) {
  const copy = useRef<HTMLButtonElement>(null)
  // The narrow screen leaves out "https://", to fit more of the rest.
  const [, secure = '', rest] = /^(https:\/\/)?(.*)$/is.exec(visible(link.destination))!
  // The date of the second half of the line, and what happened or happens then.
  const [word, ends] =
    link.status === 'deactivated'
      ? ['deactivated', link.deactivatedAt]
      : [link.status === 'expired' ? 'expired' : 'expires', link.expiresAt]

  return (
    <li className="relative grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 border-line py-3 pr-2 pl-4 not-first:border-t first:rounded-t-box last:rounded-b-box has-[a:focus-visible]:outline-2 has-[a:focus-visible]:-outline-offset-2 has-[a:focus-visible]:outline-accent-strong sm:grid-cols-[minmax(0,1fr)_auto_auto] sm:pl-6">
      <div className="col-start-1 row-start-1 flex min-w-0 flex-col">
        {/* Covers the row, which all leads to the link. */}
        <RouterLink
          to={`/links/${link.id}`}
          aria-label={shownAddress(link.shortUrl)}
          className={cx(
            'font-semibold no-underline after:absolute after:inset-0 hover:underline focus-visible:outline-hidden',
            link.status !== 'active' && 'text-muted',
          )}
        >
          <ShortAddress url={link.shortUrl} />
        </RouterLink>
        <span className="truncate text-muted">
          <span className="hidden sm:inline">{secure}</span>
          {rest}
        </span>
        <p className="mt-1 text-xs text-muted">
          <span className="inline-block">
            Created {shortDate(link.createdAt)}
            {ends && ','}
          </span>
          {/* The space is outside, where it is not collapsed. */}
          {ends && ' '}
          {ends && (
            <span className="inline-block">
              {word} {shortDate(ends)}
            </span>
          )}
        </p>
      </div>
      {/* Below the dates on the narrow screen. From sm up a column of one width,
          so that shapes, names and icons line up from row to row. */}
      <span className="col-start-1 row-start-2 mt-1 flex sm:col-start-2 sm:row-start-1 sm:mt-0 sm:w-24">
        <Status status={link.status} />
      </span>
      {/* Above what covers the row. */}
      <CopyButton
        ref={copy}
        iconOnly
        className="relative z-10 col-start-2 row-span-2 row-start-1 sm:col-start-3 sm:row-span-1"
        value={link.shortUrl}
        label={`Copy ${shownAddress(link.shortUrl)}`}
        onFailure={() => onCopyFailure(copy.current!)}
      />
    </li>
  )
}
