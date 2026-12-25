import { useRouteError } from 'react-router'
import { errorMessage } from '../api/messages'
import { usePageTitle } from '../hooks/usePageTitle'

export function RouteError() {
  const error = useRouteError()
  usePageTitle('Something went wrong')

  return (
    <div role="alert">
      <h1>Something went wrong</h1>
      <p className="text-danger">{errorMessage(error)}</p>
      {/* A full load, so that nothing of the broken state survives. */}
      <p className="mt-4">
        <a href="/">Go to the home page</a>
      </p>
    </div>
  )
}
