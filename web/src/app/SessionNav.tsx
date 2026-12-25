import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { buttonClass, Icon, IconButton, Toast, Tooltip } from '../components/ui'
import { logOut, useSession } from '../features/account'
import { useAction } from '../hooks/useAction'

// The end of the header. Nothing until the session is known.
export function SessionNav() {
  const session = useSession().data
  const client = useQueryClient()
  const navigate = useNavigate()
  const leaving = useAction()
  const { pathname, key: page } = useLocation()
  // Where the last logout was asked for: its failure does not follow to other
  // pages.
  const [askedOn, setAskedOn] = useState<string>()
  const logoutButton = useRef<HTMLButtonElement>(null)

  // Forgotten on leaving, or the Back button would bring the failure with it.
  if (askedOn !== undefined && askedOn !== page) {
    setAskedOn(undefined)
  }

  if (!session) {
    return null
  }
  if (!session.account) {
    // The login page has no use for a way to itself.
    return pathname === '/login' ? null : (
      <Tooltip text="Log in">
        <Link to="/login" aria-label="Log in" className={buttonClass({ variant: 'plain', iconOnly: true })}>
          <Icon name="log-in" />
        </Link>
      </Tooltip>
    )
  }

  return (
    <>
      <Link to="/account" title={session.account.email} className="min-w-0 truncate py-2">
        {session.account.email}
      </Link>
      <IconButton
        ref={logoutButton}
        icon="log-out"
        label="Log out"
        pending={leaving.pending}
        onClick={() => {
          setAskedOn(page)
          void leaving.run(async () => {
            await logOut(client)
            navigate('/login')
          })
        }}
      />
      {leaving.error !== null && askedOn === page && (
        <Toast
          onClose={() => {
            setAskedOn(undefined)
            // The close button leaves with the toast.
            logoutButton.current?.focus()
          }}
        >
          Could not log out. You are still logged in.
        </Toast>
      )}
    </>
  )
}
