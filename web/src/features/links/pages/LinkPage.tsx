import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link as RouterLink, useParams } from 'react-router'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import {
  Button,
  buttonClass,
  Card,
  CopyButton,
  ErrorState,
  Icon,
  Loading,
  Notice,
  PageMessage,
  PageState,
  Status,
} from '../../../components/ui'
import { useAction } from '../../../hooks/useAction'
import { usePageTitle } from '../../../hooks/usePageTitle'
import { useSession } from '../../account'
import { LinkMetrics, VisitSentence } from '../../metrics'
import { DeactivateDialog } from '../components/DeactivateDialog'
import { ShortAddress } from '../components/ShortAddress'
import { useHeldError } from '../../../hooks/useHeldError'
import { deactivate, readAgain, useLink, type Link } from '../hooks/useLinks'
import { useReadAtExpiry } from '../hooks/useReadAtExpiry'
import { longDate } from '../../../utils/dates'
import { shownAddress } from '../utils/address'
import { visible } from '../utils/destination'
import { focusContent } from '../utils/focus'

export function LinkPage() {
  usePageTitle('Link')
  const account = useSession().data?.account
  const { linkId } = useParams()
  // The route requires a session and has the ID. Another link starts over.
  return account && linkId ? <OneLink key={linkId} owner={account.email} id={linkId} /> : null
}

const isNotFound = (error: unknown) => error instanceof ApiError && error.code === 'not_found'

function OneLink({ owner, id }: { owner: string; id: string }) {
  const query = useLink(owner, id)
  const failure = useHeldError(query.error, query.data !== undefined)
  const [gone, setGone] = useState(false)
  useReadAtExpiry(query.data ? [query.data] : [], () => void query.refetch())

  async function retry() {
    const opener = document.activeElement
    const { isSuccess } = await query.refetch()
    if (isSuccess) {
      focusContent(opener)
    }
  }

  if (gone || isNotFound(query.error) || isNotFound(failure)) {
    return (
      <PageState>
        <div role="alert" className="flex flex-col items-center gap-4">
          <PageMessage title="Link not found">It does not exist, or it belongs to another account.</PageMessage>
        </div>
        <RouterLink to="/" className={buttonClass({ variant: 'secondary' })}>
          Go to your links
        </RouterLink>
      </PageState>
    )
  }
  if (query.data) {
    return <Details owner={owner} link={query.data} onGone={() => setGone(true)} />
  }
  if (failure) {
    return (
      <ErrorState
        page
        title="Could not load this link"
        message={errorMessage(failure)}
        attempt={query.errorUpdateCount}
        pending={query.isFetching}
        onRetry={() => void retry()}
      />
    )
  }
  return <Loading page label="Loading the link…" />
}

function Details({ owner, link, onGone }: { owner: string; link: Link; onGone: () => void }) {
  const client = useQueryClient()
  const action = useAction()
  const [asking, setAsking] = useState(false)
  const [done, setDone] = useState(false)
  const active = link.status === 'active'
  // A link that stops being active under the dialog leaves nothing to confirm.
  // The status on the page says why.
  const open = asking && (active || action.pending)
  // From the dialog until the person gives up, or the focus finds its place.
  const asked = useRef(false)

  // When the dialog leaves and the button that asked for it is gone too, the
  // focus goes to the page. After the dialog has closed, which gives the focus
  // back to where it was. The new status may arrive after that.
  useEffect(() => {
    if (open) {
      asked.current = true
    } else if (asked.current && !active) {
      asked.current = false
      document.getElementById('content')?.focus()
    }
  }, [open, active])

  function cancel() {
    asked.current = false
    setAsking(false)
    // It could not be confirmed, and may have happened.
    if (action.error !== null) {
      readAgain(client, owner, link.id)
      action.reset()
    }
  }

  function confirm() {
    void action.run(async () => {
      try {
        const read = await deactivate(client, owner, link.id)
        setAsking(false)
        // A link that expired first stays expired.
        setDone(read.status === 'deactivated')
      } catch (error) {
        if (isNotFound(error)) {
          onGone()
          return
        }
        throw error
      }
    })
  }

  return (
    <div className="flex flex-col gap-4">
      {/* The margins take back part of the space around, which the area to
          touch already gives. */}
      <RouterLink
        to="/"
        className="-mt-3 -mb-2 inline-flex min-h-10 items-center gap-1 self-start text-muted no-underline hover:underline"
      >
        <Icon name="back" />
        Your links
      </RouterLink>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <h1 className="mb-0 min-w-0 text-2xl sm:text-2xl" aria-label={shownAddress(link.shortUrl)}>
          <ShortAddress url={link.shortUrl} />
        </h1>
        <Status status={link.status} />
      </div>
      <VisitSentence owner={owner} linkId={link.id} createdAt={link.createdAt} onGone={onGone} />
      {done && <Notice variant="success">Link deactivated. It stops redirecting within 5 seconds.</Notice>}
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start">
        <CopyButton
          className="items-stretch sm:items-start"
          variant={active ? 'primary' : 'secondary'}
          value={link.shortUrl}
          label="Copy address"
        />
        {active && (
          <Button variant="secondary" onClick={() => setAsking(true)}>
            Deactivate
          </Button>
        )}
      </div>
      <Card>
        <dl className="flex flex-col gap-3">
          {/* Untrusted: text only, never an address to follow. */}
          <Fact name="Destination">{visible(link.destination)}</Fact>
          <Fact name="Created">{longDate(link.createdAt)}</Fact>
          {link.deactivatedAt && <Fact name="Deactivated">{longDate(link.deactivatedAt)}</Fact>}
          {active && <Fact name="Expires">{link.expiresAt ? longDate(link.expiresAt) : 'Never'}</Fact>}
          {link.status === 'expired' && link.expiresAt && <Fact name="Expired">{longDate(link.expiresAt)}</Fact>}
        </dl>
      </Card>
      <LinkMetrics owner={owner} linkId={link.id} onGone={onGone} />
      <DeactivateDialog
        link={link}
        open={open}
        pending={action.pending}
        error={action.error}
        onConfirm={confirm}
        onCancel={cancel}
      />
    </div>
  )
}

function Fact({ name, children }: { name: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-1 gap-x-4 sm:grid-cols-[10rem_minmax(0,1fr)]">
      <dt className="text-sm text-muted sm:leading-6">{name}</dt>
      <dd>{children}</dd>
    </div>
  )
}
