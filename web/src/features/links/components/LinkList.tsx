import { useRef, useState } from 'react'
import { Link as RouterLink } from 'react-router'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import { Button, Card, CopyButton, EmptyState, ErrorState, Loading, Status, Toast } from '../../../components/ui'
import { useHeldError } from '../hooks/useHeldError'
import { useLinkList, type Link } from '../hooks/useLinks'
import { useReadAtExpiry } from '../hooks/useReadAtExpiry'
import { shownAddress } from '../utils/address'
import { shortDate } from '../utils/dates'
import { visible } from '../utils/destination'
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

  // Each link once, whatever two reads of pages may have answered.
  const links = [...new Map(list.data?.pages.flatMap((page) => page.items).map((link) => [link.id, link])).values()]
  useReadAtExpiry(links, list.dataUpdatedAt, () => void list.refetch())

  async function loadMore(opener: Element | null) {
    if (loadingMore.current) {
      return
    }
    loadingMore.current = true
    const before = links.length
    const { isError } = await list.fetchNextPage()
    loadingMore.current = false
    // To the first new row, unless the person moved on in the meantime.
    if (!isError && (document.activeElement === opener || document.activeElement === document.body)) {
      // After the rows are on the page.
      setTimeout(() => rows.current?.querySelectorAll('a')[before]?.focus())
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
              onRetry={() => void list.refetch()}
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
        <ErrorState
          place="after"
          message={failureMessage('more links', list.error)}
          pending={list.isFetchingNextPage}
          onRetry={() => void loadMore(document.activeElement)}
        />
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
  const expires = link.status === 'active' && link.expiresAt

  return (
    <li className="relative flex items-center gap-2 border-line py-3 pr-2 pl-4 not-first:border-t first:rounded-t-box last:rounded-b-box has-[a:focus-visible]:outline-2 has-[a:focus-visible]:-outline-offset-2 has-[a:focus-visible]:outline-accent-strong sm:pl-6">
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Covers the row, which all leads to the link. */}
        <RouterLink
          to={`/links/${link.id}`}
          className="font-semibold no-underline after:absolute after:inset-0 hover:underline focus-visible:outline-hidden"
        >
          <ShortAddress url={link.shortUrl} />
        </RouterLink>
        <span className="truncate text-muted">
          <span className="hidden sm:inline">{secure}</span>
          {rest}
        </span>
        <p className="mt-1 text-xs text-muted">
          <span className="inline-block">
            {shortDate(link.createdAt)}
            {expires && ','}
          </span>
          {/* The space is outside, where it is not collapsed. */}
          {expires && ' '}
          {expires && <span className="inline-block">expires {shortDate(expires)}</span>}
        </p>
      </div>
      {/* One width, so that shapes, names and icons line up from row to row. */}
      <span className="flex w-24 shrink-0">
        <Status status={link.status} />
      </span>
      {/* Above what covers the row. */}
      <CopyButton
        ref={copy}
        iconOnly
        className="relative z-10 shrink-0"
        value={link.shortUrl}
        label={`Copy ${shownAddress(link.shortUrl)}`}
        onFailure={() => onCopyFailure(copy.current!)}
      />
    </li>
  )
}
