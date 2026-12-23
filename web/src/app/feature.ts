import type { RouteObject } from 'react-router'

// What a feature adds to the application. Its routes are relative to "/" and
// render inside the layout.
export interface Feature {
  routes: RouteObject[]
  navigation: { to: string; label: string }[]
}
