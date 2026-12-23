import { accountFeature } from '../features/account'
import { linksFeature } from '../features/links'
import { metricsFeature } from '../features/metrics'
import type { Feature } from './feature'

// Each feature registers its routes in its own directory, not here.
export const features: Feature[] = [accountFeature, linksFeature, metricsFeature]
