// "Normal" is checked too, before any failure.

import { events, management, redirects, sharedLimits } from './common.js';

export default async function baseline(context) {
  await redirects(context, 'base.redirect');
  await events(context, 'base.metrics', 'base');
  await management(context, 'base.management');
  const { auth, link } = await sharedLimits(context);
  context.report('base.limit.auth', auth.passed, auth.detail);
  context.report('base.limit.link', link.passed, link.detail);
}
