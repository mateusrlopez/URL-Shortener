import { usePageTitle } from '../hooks/usePageTitle'

export function ReloadingPage() {
  usePageTitle('Reloading pages')

  return (
    <>
      <h1>Reloading pages</h1>
      <p>Every page of this application can be reloaded, bookmarked or opened directly by its address.</p>
    </>
  )
}
