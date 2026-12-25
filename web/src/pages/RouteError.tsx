import { useRouteError } from 'react-router'
import { errorMessage } from '../api/messages'
import { buttonClass, PageMessage, PageState } from '../components/ui'
import { usePageTitle } from '../hooks/usePageTitle'

export function RouteError() {
  const error = useRouteError()
  usePageTitle('Something went wrong')

  return (
    <PageState>
      <div role="alert" className="flex flex-col items-center gap-4">
        <PageMessage title="Something went wrong">{errorMessage(error)}</PageMessage>
      </div>
      {/* A full load, so that nothing of the broken state survives. */}
      <a href="/" className={buttonClass({ variant: 'secondary' })}>
        Go to the home page
      </a>
    </PageState>
  )
}
