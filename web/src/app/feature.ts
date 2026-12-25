import type { RouteObject } from 'react-router'

// What a feature adds to the application. Its routes are relative to "/" and
// render inside the layout.
export interface Feature {
  routes: RouteObject[]
  // Like routes, but only with a session: without one they lead to the login,
  // which comes back to the requested page.
  protectedRoutes?: RouteObject[]
  navigation: { to: string; label: string }[]
}
