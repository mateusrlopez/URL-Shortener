import type { Feature } from '../../app/feature'
import { LinkPage } from './pages/LinkPage'
import { LinksPage } from './pages/LinksPage'

export const linksFeature: Feature = {
  routes: [],
  protectedRoutes: [
    { index: true, Component: LinksPage },
    { path: 'links/:linkId', Component: LinkPage },
  ],
  navigation: [],
}
