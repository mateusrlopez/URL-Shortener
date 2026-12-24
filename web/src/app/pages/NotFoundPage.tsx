import { Link } from 'react-router'
import { buttonClass, Icon, PageState } from '../../ui'
import { usePageTitle } from '../usePageTitle'

export function NotFoundPage() {
  usePageTitle('Page not found')

  return (
    <PageState>
      <Icon name="warning" large className="text-danger" />
      <h1 className="mb-0!">Page not found</h1>
      <p className="text-2xl">There is nothing at this address.</p>
      <Link to="/" className={buttonClass({ variant: 'secondary' })}>
        Go to the home page
      </Link>
    </PageState>
  )
}
