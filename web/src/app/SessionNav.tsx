import { useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { errorMessage } from '../api/messages'
import { logOut, useSession } from '../features/account/session'
import { useAction } from '../features/account/useAction'
import { Button, Notice } from '../ui'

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

  if (!session) {
    return null
  }
  if (!session.account) {
    return (
      <Link to="/login" className="ml-auto inline-flex min-h-10 items-center">
        Log in
      </Link>
    )
  }

  return (
    <>
      <div className="ml-auto flex min-w-0 flex-1 items-center justify-end gap-3">
        <Link to="/account" className="min-w-0 truncate py-2">
          {session.account.email}
        </Link>
        <Button
          variant="secondary"
          className="shrink-0"
          pending={leaving.pending}
          onClick={() => {
            setAskedOn(page)
            void leaving.run(async () => {
              await logOut(client)
              navigate('/login')
            })
          }}
        >
          Log out
        </Button>
      </div>
      {leaving.error !== null && askedOn === page && (
        <div className="mt-2 w-full">
          <Notice variant="error">{errorMessage(leaving.error)}</Notice>
        </div>
      )}
    </>
  )
}
