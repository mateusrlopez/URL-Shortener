import type { RouteObject } from 'react-router'
import type { Feature } from './feature'
import { Layout } from '../components/layout/Layout'
import { HomePage } from '../pages/HomePage'
import { NotFoundPage } from '../pages/NotFoundPage'
import { ReloadingPage } from '../pages/ReloadingPage'
import { RouteError } from '../pages/RouteError'

export function createRoutes(features: Feature[]): RouteObject[] {
  return [
    {
      path: '/',
      element: <Layout navigation={features.flatMap((feature) => feature.navigation)} />,
      // Only for a failure of the layout itself.
      errorElement: (
        <main className="mx-auto max-w-page px-4 py-6 wrap-anywhere sm:py-9">
          <RouteError />
        </main>
      ),
      children: [
        {
          // A page that fails keeps the layout around the message.
          errorElement: <RouteError />,
          children: [
            { index: true, element: <HomePage /> },
            { path: 'help/reloading', element: <ReloadingPage /> },
            ...features.flatMap((feature) => feature.routes),
            { path: '*', element: <NotFoundPage /> },
          ],
        },
      ],
    },
  ]
}
