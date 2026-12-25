import { Link } from 'react-router'
import { usePageTitle } from '../hooks/usePageTitle'

export function HomePage() {
  usePageTitle()

  return (
    <>
      <h1>URL Shortener</h1>
      <p className="text-muted">A local lab for short links.</p>
      <p className="mt-4">
        <Link to="/help/reloading">About reloading pages</Link>
      </p>
    </>
  )
}
