import { Fragment, useState } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router'
import { errorMessage } from '../api/messages'
import { ErrorState, Loading } from '../components/ui'
import { loginPath, useSession } from '../features/account'

// The routes under this one need a session. Without one they lead to the login,
// which comes back to the requested page.
export function RequireSession() {
  const session = useSession()
  const location = useLocation()
  const [failure, setFailure] = useState<Error>()
  const [shown, setShown] = useState(false)

  // A retry clears the error of the query, and its message has to stay.
  if (session.error && !session.data && session.error !== failure) {
    setFailure(session.error)
  }
  // Solved: it must not come back the next time the session is read.
  if (session.data && failure) {
    setFailure(undefined)
  }

  if (session.data) {
    const { data } = session
    if (data.account) {
      if (!shown) {
        setShown(true)
      }
      // Another account starts the page again, with nothing typed before.
      return (
        <Fragment key={data.account.email}>
          <Outlet />
        </Fragment>
      )
    }
    // After leaving on purpose there is nowhere to come back to.
    const chosen = data.reason === 'logged-out' || data.reason === 'password-changed'
    // A redirect before the page was ever shown takes nothing from the screen,
    // so the focus stays where it is: on the body in a first load, or on the
    // content after a navigation, which has already moved it there.
    return <Navigate to={chosen ? '/login' : loginPath(location)} replace state={{ keepFocus: !shown }} />
  }
  // Stays on the screen while retrying, so that the focus stays on the button.
  if (failure) {
    async function retry() {
      const { isSuccess } = await session.refetch()
      // The button is gone: the focus goes to the content that replaced it.
      if (isSuccess) {
        document.getElementById('content')?.focus()
      }
    }
    return (
      <ErrorState
        page
        title="Could not load your account"
        message={errorMessage(failure)}
        attempt={session.errorUpdateCount}
        pending={session.isFetching}
        onRetry={() => void retry()}
      />
    )
  }
  return <Loading page label="Loading your account…" />
}
