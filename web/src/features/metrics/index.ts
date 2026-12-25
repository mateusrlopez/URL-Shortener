import type { Feature } from '../../app/feature'

export { LinkMetrics, type LinkMetricsProps } from './components/LinkMetrics'
export { VisitSentence, type VisitSentenceProps } from './components/VisitSentence'

// No route of its own: the page of a link shows these.
export const metricsFeature: Feature = { routes: [], navigation: [] }
