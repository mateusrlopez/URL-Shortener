import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useState, type ReactNode } from 'react'
import { Link as RouterLink, useParams } from 'react-router'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import {
  Button,
  buttonClass,
  Card,
  CopyButton,
  ErrorState,
  Loading,
  Notice,
  PageMessage,
  PageState,
  Status,
} from '../../../components/ui'
import { useAction } from '../../../hooks/useAction'
import { usePageTitle } from '../../../hooks/usePageTitle'
import { useSession } from '../../account'
import { DeactivateDialog } from '../components/DeactivateDialog'
import { ShortAddress } from '../components/ShortAddress'
import { useHeldError } from '../hooks/useHeldError'
import { deactivate, readListAgain, useLink, type Link } from '../hooks/useLinks'
import { useReadAtExpiry } from '../hooks/useReadAtExpiry'
import { longDate } from '../utils/dates'
import { visible } from '../utils/destination'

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
  useReadAtExpiry(query.data ? [query.data] : [], query.dataUpdatedAt, () => void query.refetch())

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
        onRetry={() => void query.refetch()}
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

  // The button that asked is gone: the focus goes to the page. After the dialog
  // has closed, which gives the focus back to where it was.
  useEffect(() => {
    if (done) {
      document.getElementById('content')?.focus()
    }
  }, [done])

  function confirm() {
    void action.run(async () => {
      try {
        const read = await deactivate(client, owner, link.id)
        setAsking(false)
        // A link that expired first stays expired.
        setDone(read.status === 'deactivated')
      } catch (error) {
        if (isNotFound(error)) {
          readListAgain(client, owner)
          onGone()
          return
        }
        throw error
      }
    })
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <h1 className="mb-0 min-w-0 text-lg sm:text-lg">
          <ShortAddress url={link.shortUrl} />
        </h1>
        <Status status={link.status} />
      </div>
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
          {active && <Fact name="Expires">{link.expiresAt ? longDate(link.expiresAt) : 'Never'}</Fact>}
          {link.status === 'expired' && link.expiresAt && <Fact name="Expired">{longDate(link.expiresAt)}</Fact>}
        </dl>
      </Card>
      <DeactivateDialog
        link={link}
        open={asking}
        pending={action.pending}
        error={action.error}
        onConfirm={confirm}
        onCancel={() => {
          setAsking(false)
          action.reset()
        }}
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
