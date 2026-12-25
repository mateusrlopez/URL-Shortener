import { useEffect, useRef } from 'react'
import { ApiError } from '../../../api/errors'
import { errorMessage } from '../../../api/messages'
import { Dialog, Notice } from '../../../components/ui'
import type { Link } from '../hooks/useLinks'
import { ShortAddress } from './ShortAddress'

interface Props {
  link: Link
  open: boolean
  pending: boolean
  // Why the deactivation could not be confirmed, or null.
  error: unknown
  onConfirm: () => void
  onCancel: () => void
}

// What is refused before it runs says so; anything else may have happened.
function failureMessage(error: unknown) {
  return error instanceof ApiError && (error.code === 'origin_not_allowed' || error.code === 'rate_limited')
    ? errorMessage(error)
    : 'Could not confirm the deactivation. The link may still be active. Try again.'
}

export function DeactivateDialog({ link, error, ...props }: Props) {
  const failed = useRef<HTMLDivElement>(null)

  // With no room for it, the text scrolls, and the failure is at its end.
  useEffect(() => {
    if (error !== null) {
      failed.current?.scrollIntoView?.({ block: 'nearest' })
    }
  }, [error])

  return (
    <Dialog {...props} title="Deactivate this link?" confirmLabel="Deactivate link">
      <p>
        <b className="font-semibold">
          <ShortAddress url={link.shortUrl} />
        </b>{' '}
        will stop redirecting. This can take up to 5 seconds.
      </p>
      <p>This is permanent. The link cannot be activated again.</p>
      {link.alias && (
        <p>
          After 90 days, anyone can create a new link with the alias <b className="font-semibold">{link.alias}</b>.
        </p>
      )}
      {error !== null && (
        <div ref={failed} className="shrink-0">
          <Notice variant="error">{failureMessage(error)}</Notice>
        </div>
      )}
    </Dialog>
  )
}
