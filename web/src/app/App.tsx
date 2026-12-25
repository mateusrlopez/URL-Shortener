import { QueryClientProvider } from '@tanstack/react-query'
import { useState } from 'react'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { features } from './features'
import { createQueryClient } from '../api/queryClient'
import { createRoutes } from './routes'

export function App() {
  const [router] = useState(() => createBrowserRouter(createRoutes(features)))
  const [queryClient] = useState(createQueryClient)

  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}
