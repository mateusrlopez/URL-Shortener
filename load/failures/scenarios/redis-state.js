// redis-state stopped: the redirect goes on, its events are dropped and counted,
// and each instance limits requests in its own memory.

import { instances } from '../lib/environment.js';
import { accounting, limitPerInstance, Unmet } from '../lib/judge.js';
import { authLimits, authRoute, linkLimit, normal, redirects, serving, sharedLimits, stored, visit, waitStored } from './common.js';

export default async function redisState(context) {
  const { environment, link } = context;
  // An earlier run may have left counts in the memory of an instance.
  for (const name of instances) {
    await environment.stop(name);
    await environment.start(name);
  }
  if (!(await serving(context))) throw new Unmet('the instances do not serve after a restart');
  await environment.forgetLimits();
  await environment.stop('redis-state');
  const down = await environment.scrapes();

  await redirects(context, 'state.redirect');

  const before = await environment.scrapes();
  const dropped = async () => (await environment.counted(before, 'events_dropped_total', { location: 'stream', reason: 'failed' })).reduce((a, b) => a + b, 0);
  // The GETs of the check above were counted before this scrape, or are
  // published within 100 ms: wait for the counter to stand still.
  let last = -1;
  await environment.waitFor(async () => {
    const now = await dropped();
    const still = now === last;
    last = now;
    return still;
  }, 10_000, 700);
  const settled = await environment.scrapes();
  const { redirected } = await visit(context, link, 'state', 200);
  const counted = async () => (await environment.counted(settled, 'events_dropped_total')).reduce((a, b) => a + b, 0);
  await environment.waitFor(async () => (await counted()) >= redirected, 10_000, 300);
  const drops = await counted();
  const failed = (await environment.counted(settled, 'events_dropped_total', { location: 'stream', reason: 'failed' })).reduce((a, b) => a + b, 0);

  // A login with valid input, which the limit counts on one instance.
  const session = await context.client.logIn(context.account);
  const account = await context.client.api('GET', '/account', { cookie: session.cookie });
  context.report('state.management.login', session.status === 204 && account.status === 200, `login ${session.status}, account ${account.status}`);

  // While it is down. What was accepted above is already counted on the
  // instance that took it.
  const used = {};
  for (const [route, code] of [[authRoute('login'), '204'], ['app.localhost/api/v1/links', '201']]) {
    used[route] = await environment.counted(down, 'http_requests_total', { route, code });
  }
  const judge = (limit, counts, route) => limitPerInstance(limit, counts, used[route]);
  const auth = await authLimits(context, judge);
  const creation = await linkLimit(context, judge);
  context.report('state.limit.auth', auth.passed, auth.detail);
  context.report('state.limit.link', creation.passed && used['app.localhost/api/v1/links'].some((n) => n > 0), creation.detail);

  await environment.start('redis-state');
  // Nothing of what was dropped appears late.
  const after = await visit(context, link, 'state-after', 1);
  await environment.waitFor(async () => (await visit(context, link, 'state-back', 4)).redirected === 4 && (await waitStored(context, 'state-back', 4, 2000)) !== null, 20_000);
  const kept = await stored(context, 'state');
  const sum = accounting({ sent: redirected, stored: kept, dropped: drops });
  context.report('state.metrics', redirected === 200 && kept === 0 && failed === drops && sum.passed, `${sum.detail}, ${failed} of them in the stream as failed`);

  // The client of Redis of an instance may need a moment to connect again, and
  // counts in memory until then. Waited for apart, so that the limits are then
  // checked once.
  const back = await environment.waitFor(() => bothCountShared(context), 30_000, 1000);
  const shared = await sharedLimits(context);
  context.report(
    'state.return.limit',
    back !== null && shared.auth.passed && shared.link.passed,
    `${back ? 'both instances count in redis-state again' : 'an instance still counts apart'}; ${shared.auth.detail}; link creation: ${shared.link.detail}`,
  );
  const again = await visit(context, link, 'state-again', 20);
  await waitStored(context, 'state-again', 20, 10_000);
  const found = await stored(context, 'state-again');
  context.report('state.return.events', after.redirected === 1 && again.redirected === 20 && found === 20, `${again.redirected} redirects, ${found} stored`);
  await normal(context, 'state.between', 'state-after-normal');
}

// bothCountShared sends a few requests that both instances take, and asks
// redis-state whether it counted every one.
async function bothCountShared(context) {
  const { client, environment } = context;
  const route = { route: authRoute('password-recovery') };
  await environment.forgetLimits();
  const before = await environment.scrapes();
  await client.many(4, 1, () => client.api('POST', '/auth/password-recovery', { body: {} }));
  const taken = await environment.counted(before, 'http_requests_total', route);
  const count = await environment.redisState(
    'eval', "local n = 0 for _, key in ipairs(redis.call('KEYS', 'ratelimit:v1:password-recovery:*')) do n = n + redis.call('LLEN', key) end return n", '0');
  return taken.every((n) => n > 0) && Number(count) === 4;
}
