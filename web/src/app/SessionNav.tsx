import { useQueryClient } from '@tanstack/react-query'
import { useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { buttonClass, Icon, IconButton, Toast } from '../components/ui'
import { logOut, useSession } from '../features/account'
import { useAction } from '../hooks/useAction'
import { headerName } from './headerName'

// Only the last name is isolated: dir="auto" around it skips what is, and takes
// the direction of the first.
function Name({ first, last }: { first: string; last: string }) {
  return (
    <>
      {first} <bdi>{last}</bdi>
    </>
  )
}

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
      <Link to="/login" aria-label="Log in" className={buttonClass({ variant: 'plain', iconOnly: true })}>
        <Icon name="log-in" />
      </Link>
    )
  }

  const name = headerName(session.account.firstName, session.account.lastName)

  return (
    <>
      {/* Named by the full name, whatever is shown of it. */}
      <Link to="/account" aria-label={name.full} className="min-w-0 py-2">
        {/* The direction is that of the first name, so that the ellipsis is at
            the end of the name. The rest has its own, so that the point of an
            initial stays at its side. */}
        <span dir="auto" className="block truncate">
          {name.narrow === name.wide ? (
            <Name first={name.first} last={name.wide} />
          ) : (
            <>
              <span className="sm:hidden">
                <Name first={name.first} last={name.narrow} />
              </span>
              <span className="hidden sm:inline">
                <Name first={name.first} last={name.wide} />
              </span>
            </>
          )}
        </span>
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
