import { useRouteError } from 'react-router'
import { errorMessage } from '../api/messages'
import { buttonClass, Icon, PageState } from '../ui'
import { usePageTitle } from './usePageTitle'

export function RouteError() {
  const error = useRouteError()
  usePageTitle('Something went wrong')

  return (
    <PageState role="alert">
      <Icon name="warning" large className="text-danger" />
      <h1 className="mb-0!">Something went wrong</h1>
      <p className="text-2xl text-danger">{errorMessage(error)}</p>
      {/* A full load, so that nothing of the broken state survives. */}
      <a href="/" className={buttonClass({ variant: 'secondary' })}>
        Go to the home page
      </a>
    </PageState>
  )
}
