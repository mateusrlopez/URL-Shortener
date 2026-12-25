import { Layout } from '../components/layout/Layout'
import { useSessionSync } from '../features/account'
import type { Feature } from './feature'
import { SessionNav } from './SessionNav'

// The layout with what depends on the session, which the shared layout cannot
// know about.
export function AppLayout({ navigation }: { navigation: Feature['navigation'] }) {
  useSessionSync()

  return <Layout navigation={navigation} account={<SessionNav />} />
}
