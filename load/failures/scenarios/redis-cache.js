// redis-cache stopped: PostgreSQL answers, with a limit of concurrent reads.

import { randomInt } from 'node:crypto';

import { select, sum } from '../../lib/metrics.js';
import { statuses } from '../lib/client.js';
import { instances } from '../lib/environment.js';
import { events, management, newLink, normal, sharedLimits, visit } from './common.js';

const alphabet = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz';
// An address that no link has, but that could: it is read from the database.
const unknownKey = () => Array.from({ length: 7 }, () => alphabet[randomInt(62)]).join('');

export default async function redisCache(context) {
  const { environment, client, link, settings } = context;
  const started = await Promise.all(instances.map(async (name) => (await environment.state(name)).startedAt));
  await environment.stop('redis-cache');

  // Enough failures on each instance to open its breaker.
  const warm = await visit(context, link, 'cache-open', 4 * settings.breakerFailures);
  const fresh = await newLink(context);
  const first = await client.redirect(fresh.path);
  const before = await environment.scrapes();
  // One at a time: identical reads that run together are merged into one.
  const { redirected } = await visit(context, link, 'cache-read', 100, 1);
  const reads = await environment.counted(before, 'db_pool_acquires_total', { pool: 'redirect' });
  const bypassed = await environment.counted(before, 'cache_bypasses_total');
  const open = (await environment.scrapes()).map((s) => sum(s, 'cache_circuit_breaker_transitions_total', { state: 'open' }) > 0 && s.get('cache_circuit_breaker_state') !== 0);
  const total = (values) => values.reduce((a, b) => a + b, 0);
  context.report(
    'cache.redirect.postgres',
    warm.redirected === warm.answers.length && first.status === 302 && redirected === 100 && total(reads) >= 100 && total(bypassed) > 0 && open.every(Boolean),
    `${redirected} of 100 redirected, ${total(reads)} database reads, ${total(bypassed)} lookups not made, breaker open on ${open.filter(Boolean).length} instances`,
  );

  await excess(context);
  await events(context, 'cache.metrics', 'cache');
  await management(context, 'cache.management');
  const { auth, link: creation } = await sharedLimits(context);
  context.report('cache.management.limit', auth.passed && creation.passed, `${auth.detail}; link creation: ${creation.detail}`);

  await environment.start('redis-cache');
  const scraped = await environment.scrapes();
  const hits = (samples) => select(samples, 'cache_lookups_total', { result: 'hit' }).reduce((a, s) => a + s.value, 0);
  // The pause of the breaker, then one probe. Docker's DNS and the client of
  // Redis take a moment too.
  const resumed = await environment.waitFor(async () => {
    await client.many(10, 2, () => client.redirect(link.path));
    const now = await environment.scrapes();
    return now.every((s, i) => s && s.get('cache_circuit_breaker_state') === 0 && hits(s) > hits(scraped[i]));
  }, settings.breakerPauseMs + 10_000, 100);
  const still = await Promise.all(instances.map(async (name) => (await environment.state(name)).startedAt));
  const restarted = still.some((at, i) => at !== started[i]);
  context.report(
    'cache.return',
    resumed !== null && !restarted,
    resumed ? `hits on both instances ${(resumed.ms / 1000).toFixed(1)} s after it was healthy${restarted ? ', but an instance restarted' : ''}` : 'no cache hits on both instances',
  );
  await normal(context, 'cache.between', 'cache-after');
}

// excess holds the table of the links locked, so that reads stay running, and
// asks each instance for more than it may read at once. Identical reads are
// merged, so every address is different.
async function excess(context) {
  const { environment, client, settings } = context;
  if (settings.readLimit > 1000) {
    context.report('cache.redirect.excess', false, `not checked: a read limit of ${settings.readLimit} needs a load test`);
    return;
  }
  const count = 2 * settings.readLimit + 300;
  const calm = await client.many(100, 20, () => client.redirect(`/${unknownKey()}`));
  const before = await environment.scrapes();
  const release = await environment.lockTable('links', 'ACCESS EXCLUSIVE', 8);
  let answers;
  try {
    answers = await client.many(count, count, () => client.redirect(`/${unknownKey()}`));
  } finally {
    await release();
  }
  const refused = await environment.counted(before, 'redirect_reads_refused_total');
  const received = await environment.counted(before, 'http_requests_total', { route: '/{key}' });
  // A read that was made waits for the lock until the 500 ms of its pool.
  const atOnce = answers.filter((a) => a.status === 503 && a.ms < 400).length;
  const slowest = Math.max(...answers.map((a) => a.ms));
  const after = await client.redirect(`/${unknownKey()}`);
  context.report(
    'cache.redirect.excess',
    calm.every((a) => a.status === 404) && answers.every((a) => a.status === 503) &&
      // Each instance made exactly as many reads as it may, and refused the rest.
      refused.every((n, i) => n > 0 && received[i] - n === settings.readLimit) &&
      atOnce >= refused[0] + refused[1] && slowest < 2000 && after.status === 404,
    `${count} reads at once of a locked table: ${statuses(answers)}; of ${received.join(' and ')} received, refused ${refused.join(' and ')}, ${atOnce} answered within 400 ms, slowest ${slowest.toFixed(0)} ms`,
  );
}
