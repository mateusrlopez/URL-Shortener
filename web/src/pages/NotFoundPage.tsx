import { Link } from 'react-router'
import { buttonClass, PageMessage, PageState } from '../components/ui'
import { usePageTitle } from '../hooks/usePageTitle'

export function NotFoundPage() {
  usePageTitle('Page not found')

  return (
    <PageState>
      <PageMessage title="Page not found">There is nothing at this address.</PageMessage>
      <Link to="/" className={buttonClass({ variant: 'secondary' })}>
        Go to the home page
      </Link>
    </PageState>
  )
}
