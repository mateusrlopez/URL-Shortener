import { Link } from 'react-router'
import { usePageTitle } from '../hooks/usePageTitle'

export function NotFoundPage() {
  usePageTitle('Page not found')

  return (
    <>
      <h1>Page not found</h1>
      <p>There is nothing at this address.</p>
      <p className="mt-4">
        <Link to="/">Go to the home page</Link>
      </p>
    </>
  )
}
