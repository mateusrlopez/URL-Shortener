import { Fragment, useState } from 'react'
import { Navigate, Outlet, useLocation } from 'react-router'
import { errorMessage } from '../api/messages'
import { loginPath } from '../features/account/returnTo'
import { useSession } from '../features/account/session'
import { ErrorState, Loading } from '../ui'

// The routes under this one need a session. Without one they lead to the login,
// which comes back to the requested page.
export function RequireSession() {
  const session = useSession()
  const location = useLocation()
  const [failure, setFailure] = useState<Error>()

  // A retry clears the error of the query, and its message has to stay.
  if (session.error && session.error !== failure) {
    setFailure(session.error)
  }

  if (session.data) {
    const { data } = session
    if (data.account) {
      // Another account starts the page again, with nothing typed before.
      return (
        <Fragment key={data.account.email}>
          <Outlet />
        </Fragment>
      )
    }
    // After leaving on purpose there is nowhere to come back to.
    const chosen = data.reason === 'logged-out' || data.reason === 'password-changed'
    return <Navigate to={chosen ? '/login' : loginPath(location)} replace />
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
        // Emptied while retrying, so that the same failure is announced again.
        // The space keeps the line.
        message={session.isFetching ? '\u00a0' : errorMessage(failure)}
        pending={session.isFetching}
        onRetry={() => void retry()}
      />
    )
  }
  return <Loading page />
}
