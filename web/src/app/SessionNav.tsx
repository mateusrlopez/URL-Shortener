import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { errorMessage } from '../api/messages'
import { logOut, useSession } from '../features/account/session'
import { useAction } from '../features/account/useAction'
import { buttonClass, Icon, IconButton, Toast, Tooltip } from '../ui'

// The part of the header that depends on the session. Nothing until it is known.
export function SessionNav() {
  const session = useSession().data
  const client = useQueryClient()
  const navigate = useNavigate()
  const leaving = useAction()
  const page = useLocation().key
  // Where the last logout was asked for: its failure does not follow to other
  // pages.
  const [askedOn, setAskedOn] = useState<string>()
  const logoutButton = useRef<HTMLButtonElement>(null)

  if (!session) {
    return null
  }
  if (!session.account) {
    return (
      <div className="ml-auto">
        <Tooltip text="Log in">
          <Link to="/login" aria-label="Log in" className={buttonClass({ variant: 'secondary', iconOnly: true })}>
            <Icon name="log-in" />
          </Link>
        </Tooltip>
      </div>
    )
  }

  return (
    <>
      <div className="ml-auto flex min-w-0 flex-1 items-center justify-end gap-3">
        <Link to="/account" className="min-w-0 truncate py-2">
          {session.account.email}
        </Link>
        <IconButton
          ref={logoutButton}
          icon="log-out"
          label="Log out"
          tooltip="Log out"
          pending={leaving.pending}
          onClick={() => {
            setAskedOn(page)
            void leaving.run(async () => {
              await logOut(client)
              navigate('/login')
            })
          }}
        />
      </div>
      {leaving.error !== null && askedOn === page && (
        <Toast
          onClose={() => {
            setAskedOn(undefined)
            // The close button leaves with the toast.
            logoutButton.current?.focus()
          }}
        >
          {errorMessage(leaving.error)}
        </Toast>
      )}
    </>
  )
}
