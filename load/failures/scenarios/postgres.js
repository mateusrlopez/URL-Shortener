// PostgreSQL stopped: the cache answers for up to 5 s, the events wait in the
// stream and management fails.

import { select } from '../../lib/metrics.js';
import { statuses } from '../lib/client.js';
import { cacheWindow } from '../lib/judge.js';
import { isRedirect, lifetimeMs, newAlias, newLink, normal, signIn, stored, visit, waitStored } from './common.js';

export default async function postgres(context) {
  const { environment, client, settings } = context;
  await environment.forgetLimits();
  await signIn(context);
  // Never visited, so that the first GET is the read that fills the cache. One
  // by key and one by alias.
  const links = [await newLink(context), await newAlias(context)];
  const [cached] = links;
  const uncached = await newLink(context);
  const referrer = client.referrer('database');
  const get = (link) => client.redirect(link.path, { headers: { Referer: referrer } }).then((answer) => ({ link, ...answer }));
  const before = await environment.scrapes();

  const filled = await Promise.all(links.map(get));
  const stopping = environment.stop('postgres').then(() => performance.now());
  const samples = [...filled];
  let downAt;
  let burst = Promise.resolve([]);
  try {
    stopping.then((at) => (downAt = at), () => {});
    // While the entries are alive: many visits, whose events have nowhere to go.
    burst = client.many(300, 8, (i) => get(links[i % 2]));
    burst.catch(() => {});
    const last = Math.max(...filled.map((a) => a.answeredAt));
    while (performance.now() < last + lifetimeMs + 2000) {
      for (const link of links) samples.push(await get(link));
      await environment.sleep(50);
    }
  } finally {
    // Also after an interruption: a stop still running would undo the restore.
    await Promise.allSettled([stopping, burst]);
  }
  await stopping;
  samples.push(...(await burst));
  const windows = links.map((link, i) =>
    cacheWindow({
      filledSent: filled[i].sentAt, filledAnswered: filled[i].answeredAt, downAt, lifetimeMs, marginMs: 300,
      samples: samples.filter((s) => s.link === link),
    }),
  );
  context.report(
    'database.redirect.cached',
    windows.every((w) => w.passed) && filled.every((a) => isRedirect(a, a.link)),
    `by key: ${windows[0].detail}; by alias: ${windows[1].detail}`,
  );

  const refused = [
    await client.redirect(uncached.path, { headers: { Referer: referrer } }),
    await client.redirect(cached.path, { headers: { Referer: referrer } }),
    await client.redirect('/zzzzzzz'),
    await client.redirect(uncached.path, { method: 'HEAD' }),
  ];
  const slowest = Math.max(...refused.map((a) => a.ms));
  context.report('database.redirect.uncached', refused.every((a) => a.status === 503) && slowest < 2000, `${statuses(refused)}, slowest ${slowest.toFixed(0)} ms`);

  const redirected = samples.filter((a) => isRedirect(a, a.link)).length;
  let pending = 0;
  let gauge = [];
  await environment.waitFor(async () => {
    pending = Number(await environment.redisState('XLEN', 'events'));
    gauge = (await environment.scrapes()).map((s) => select(s, 'events_pending')[0]?.value);
    return pending >= redirected && gauge.every((n) => n >= redirected);
  }, 10_000);
  const drops = (await environment.counted(before, 'events_dropped_total')).reduce((a, b) => a + b, 0);
  context.report(
    'database.metrics.pending',
    redirected > 100 && pending === redirected && gauge.every((n) => n === redirected) && drops === 0,
    `${redirected} redirects, ${pending} pending in the stream, events_pending ${gauge.join(' and ')}, ${drops} dropped; the cap of 100,000 is not reached`,
  );

  await management(context);

  await environment.start('postgres');
  // A consumer that gave up a batch takes it again after the claim time.
  const emptied = await environment.waitFor(async () => (await environment.redisState('XLEN', 'events')) === '0', settings.claimAfterMs + 20_000, 500);
  const found = await stored(context, 'database');
  const total = Number(await environment.sql(`SELECT sum(total) FROM link_totals WHERE link_id IN (${links.map((l) => `'${l.id}'`).join(', ')})`));
  const dropsAfter = (await environment.counted(before, 'events_dropped_total')).reduce((a, b) => a + b, 0);
  context.report(
    'database.return.events',
    emptied !== null && found === redirected && total === redirected && dropsAfter === 0,
    `${found} of ${redirected} stored, total of the links ${total}, ${dropsAfter} dropped, stream empty ${emptied ? `after ${(emptied.ms / 1000).toFixed(1)} s` : 'never'}`,
  );

  const works = await environment.waitFor(async () => isRedirect(await client.redirect(uncached.path), uncached), 15_000);
  const listed = await client.api('GET', '/links', { cookie: context.cookie });
  const session = await client.logIn(context.account);
  const after = await visit(context, cached, 'database-after', 4);
  const again = await waitStored(context, 'database-after', 4, 10_000);
  context.report(
    'database.return.service',
    works !== null && listed.status === 200 && session.status === 204 && after.redirected === 4 && again !== null,
    `redirect ${works ? 'works' : 'fails'}, list ${listed.status}, login ${session.status}`,
  );
  await normal(context, 'database.between', 'database-normal');
}

// management sends every operation that needs the database, with valid input, so
// that nothing but the database can refuse it.
async function management(context) {
  const { client, account, cookie, link } = context;
  const fresh = client.newAccount();
  const token = 'A'.repeat(43);
  const operations = {
    'sign-up': () => client.signUp(fresh),
    'verify email': () => client.verify(token),
    resend: () => client.resend(account),
    login: () => client.api('POST', '/auth/login', { body: { email: account.email, password: account.password } }),
    refresh: () => client.api('POST', '/auth/refresh', { cookie: cookie }),
    logout: () => client.api('POST', '/auth/logout', { cookie }),
    recovery: () => client.api('POST', '/auth/password-recovery', { body: { email: account.email } }),
    'password reset': () => client.api('POST', '/auth/password-reset', { body: { token, password: fresh.password } }),
    account: () => client.api('GET', '/account', { cookie }),
    'change name': () => client.api('PUT', '/account/name', { cookie, body: { firstName: 'Other', lastName: 'Person' } }),
    'change password': () => client.api('PUT', '/account/password', { cookie, body: { currentPassword: account.password, newPassword: fresh.password } }),
    'create link': () => client.createLink(cookie, { destination: link.destination }),
    'list links': () => client.api('GET', '/links', { cookie }),
    'get link': () => client.api('GET', `/links/${link.id}`, { cookie }),
    deactivate: () => client.api('POST', `/links/${link.id}/deactivate`, { cookie }),
    summary: () => client.api('GET', `/links/${link.id}/metrics/summary`, { cookie }),
    'time series': () => client.api('GET', `/links/${link.id}/metrics/timeseries?interval=day`, { cookie }),
    rankings: () => client.api('GET', `/links/${link.id}/metrics/rankings`, { cookie }),
    events: () => client.api('GET', `/links/${link.id}/metrics/events`, { cookie }),
  };
  const answers = [];
  for (const [name, send] of Object.entries(operations)) answers.push({ name, ...(await send()) });
  // A request without a session needs no database, so it is not sent here.
  const wrong = answers.filter((a) => !(a.status >= 500));
  const slowest = Math.max(...answers.map((a) => a.ms));
  context.report(
    'database.management',
    wrong.length === 0 && slowest < 10_000,
    wrong.length ? `not a server error: ${wrong.map((a) => `${a.name} ${a.status}`).join(', ')}` : `${answers.length} operations: ${statuses(answers)}, slowest ${slowest.toFixed(0)} ms`,
  );
}
