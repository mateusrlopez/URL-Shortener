import type { RouteObject } from 'react-router'
import type { Feature } from './feature'
import { AppLayout } from './AppLayout'
import { RequireSession } from './RequireSession'
import { HomePage } from '../pages/HomePage'
import { NotFoundPage } from '../pages/NotFoundPage'
import { ReloadingPage } from '../pages/ReloadingPage'
import { RouteError } from '../pages/RouteError'

export function createRoutes(features: Feature[]): RouteObject[] {
  return [
    {
      path: '/',
      element: <AppLayout navigation={features.flatMap((feature) => feature.navigation)} />,
      // Only for a failure of the layout itself.
      errorElement: (
        <main className="mx-auto flex min-h-dvh max-w-page flex-col px-4 py-6 wrap-anywhere sm:py-9">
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
            { element: <RequireSession />, children: features.flatMap((feature) => feature.protectedRoutes ?? []) },
            { path: '*', element: <NotFoundPage /> },
          ],
        },
      ],
    },
  ]
}
