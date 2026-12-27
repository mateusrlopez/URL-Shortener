// What several failures check in the same way: a redirect, the events and
// management that behave as usual, the limits, and the return to normal.

import { statuses } from '../lib/client.js';
import { instances } from '../lib/environment.js';
import { limitShared, settle, Unmet, visitsLost } from '../lib/judge.js';

// The API routes as the counters name them.
const api = 'app.localhost/api/v1';
const destination = 'https://example.com/failures/a?b=1';
export const lifetimeMs = 5000;
// The routes limited by address. The password change needs a session.
const authRoutes = ['signup', 'verify-email', 'resend-verification', 'login', 'password-recovery', 'password-reset', 'password-change'];

export async function newLink(context, extra = {}) {
  const created = await context.client.createLink(context.cookie, { destination, ...extra });
  if (created.status !== 201) throw new Unmet(`a link could not be created: ${created.status}`);
  const link = JSON.parse(created.body);
  return { id: link.id, path: link.alias ? `/a/${link.alias}` : `/${link.key}`, destination };
}

// newAlias creates a link with an alias, which no earlier run has used.
export function newAlias(context) {
  context.aliases = (context.aliases ?? 0) + 1;
  return newLink(context, { alias: `f-${context.client.run}-${context.aliases}` });
}

// reached waits until NGINX sends both domains to every instance. Just after
// instances were recreated it may still hold their old addresses, and a POST
// that fails there is not sent again. GETs, which need no account and no link.
async function reached(context) {
  const { client, environment } = context;
  const before = await environment.scrapes();
  return environment.waitFor(async () => {
    await client.many(4, 1, () => client.api('GET', '/account'));
    await client.many(4, 1, () => client.redirect('/zzzzzzz'));
    const after = await environment.scrapes();
    return after.every((samples, i) => samples && [`${api}/account`, '/{key}'].every((route) => grew(before[i], samples, { route })));
  }, 30_000);
}

// prepare creates the account and the links that the failures are checked with.
export async function prepare(context) {
  const { client, environment } = context;
  if (!(await reached(context))) throw new Unmet('NGINX does not reach both instances');
  await environment.forgetLimits();
  const account = client.newAccount();
  const signed = await client.signUp(account);
  const tokens = signed.status === 202 ? await client.verifications(account.email, 1) : null;
  const verified = tokens ? (await client.verify(tokens[0])).status : null;
  if (verified !== 204) throw new Unmet(`an account could not be created and verified: sign-up ${signed.status}, ${tokens ? `verification ${verified}` : 'no email'}`);
  context.account = account;
  await signIn(context);
  context.link = await newLink(context);
  context.ended = await newLink(context);
  const ended = await client.api('POST', `/links/${context.ended.id}/deactivate`, { cookie: context.cookie });
  if (ended.status >= 300) throw new Unmet(`a link could not be deactivated: ${ended.status}`);
}

export async function signIn(context) {
  const session = await context.client.logIn(context.account);
  if (session.status !== 204) throw new Unmet(`the account of the run could not log in: ${session.status}`);
  context.cookie = session.cookie;
}

export const isRedirect = (answer, link) =>
  answer.status === 302 && answer.headers.location === link.destination && answer.headers['cache-control'] === 'no-store';

// visit sends count GETs of the link, marked as those of phase.
export async function visit(context, link, phase, count, width = 4) {
  const referrer = context.client.referrer(phase);
  const answers = await context.client.many(count, width, () => context.client.redirect(link.path, { headers: { Referer: referrer } }));
  return { answers, redirected: answers.filter((a) => isRedirect(a, link)).length };
}

export async function stored(context, phase) {
  return Number(
    await context.environment.sql(`SELECT count(*) FROM access_events WHERE occurred_at > now() - interval '1 hour' AND referrer = '${context.client.referrer(phase)}'`),
  );
}

export async function waitStored(context, phase, count, limitMs) {
  return context.environment.waitFor(async () => (await stored(context, phase)) >= count, limitMs, 150);
}

// settledEvents reads the events of a phase once nothing more can arrive, and
// says which of the answered visits have none. Each visit was sent with the
// mark of the phase and its own number as Referer.
export async function settledEvents(context, phase, answered) {
  const { environment, settings } = context;
  const prefix = context.client.referrer(phase);
  const statement = `SELECT referrer, count(*) FROM access_events WHERE occurred_at > now() - interval '1 hour' AND referrer LIKE '${prefix}%' GROUP BY referrer`;
  const found = await settle({
    read: async () => {
      // The stream first: what leaves it is in the database by then.
      const waiting = Number(await environment.redisState('XLEN', 'events'));
      const rows = (await environment.sql(statement))
        .split('\n')
        .filter(Boolean)
        .map((line) => line.split('|'))
        .map(([mark, events]) => ({ mark, events: Number(events) }));
      return { rows, waiting, count: rows.reduce((total, row) => total + row.events, 0) };
    },
    done: ({ rows }) => visitsLost(answered, rows).lost === 0,
    now: () => performance.now(),
    sleep: (ms) => environment.sleep(ms),
    // Twice what an event takes from a buffer to the database.
    stableMs: 2 * (settings.batchWaitMs + settings.publishTimeoutMs + settings.consumerBatchWaitMs),
    limitMs: settings.claimAfterMs + 20_000,
  });
  return { ...visitsLost(answered, found.rows), stored: found.count, settled: found.settled };
}

// redirects checks the answers a visitor gets when the redirect works.
export async function redirects(context, id) {
  const { client, link, ended } = context;
  const got = await client.many(10, 2, () => client.redirect(link.path));
  const fresh = await newLink(context);
  const first = await client.redirect(fresh.path);
  const head = await client.redirect(link.path, { method: 'HEAD' });
  // By alias, twice: the second may come from the cache.
  const named = await newAlias(context);
  const byAlias = [await client.redirect(named.path), await client.redirect(named.path)];
  const unknown = await client.redirect('/zzzzzzz');
  const gone = await client.redirect(ended.path);
  const all = [...got, first, head, ...byAlias, unknown, gone];
  const slowest = Math.max(...all.map((a) => a.ms));
  const passed =
    got.every((a) => isRedirect(a, link)) && isRedirect(first, fresh) && isRedirect(head, link) && head.body === '' &&
    byAlias.every((a) => isRedirect(a, named)) && unknown.status === 404 && gone.status === 410 && slowest < 2000;
  context.report(id, passed, `${statuses(all)}, slowest ${slowest.toFixed(0)} ms`);
}

// events checks that the pipeline behaves as usual: every visit is stored
// within 2 s (AC-EVT-04), a HEAD leaves no event and nothing is dropped.
export async function events(context, id, phase) {
  const { client, environment, link } = context;
  const before = await environment.scrapes();
  const { redirected } = await visit(context, link, phase, 40);
  await client.redirect(link.path, { method: 'HEAD', headers: { Referer: client.referrer(phase) } });
  const sentAt = performance.now();
  await waitStored(context, phase, redirected, 2000);
  const seconds = (performance.now() - sentAt) / 1000;
  const found = await stored(context, phase);
  const dropped = (await environment.counted(before, 'events_dropped_total')).reduce((a, b) => a + b, 0);
  const passed = redirected === 40 && found === 40 && dropped === 0;
  context.report(id, passed, `${redirected} redirects, ${found} stored after ${seconds.toFixed(1)} s, ${dropped} dropped`);
}

// management goes through the flow of an account: sign-up, both emails,
// verification, login, a link, its deactivation and the dashboard.
export async function management(context, id) {
  const { client, environment } = context;
  await environment.forgetLimits();
  const steps = [];
  const expect = (what, passed) => {
    if (!passed) steps.push(what);
    return passed;
  };
  const account = client.newAccount();
  flow: {
    if (!expect('sign-up', (await client.signUp(account)).status === 202)) break flow;
    if (!expect('verification email', await client.verifications(account.email, 1))) break flow;
    if (!expect('resend', (await client.resend(account)).status === 202)) break flow;
    const tokens = await client.verifications(account.email, 2);
    if (!expect('resent email', tokens)) break flow;
    if (!expect('verification', (await client.verify(tokens[0])).status === 204)) break flow;
    const session = await client.logIn(account);
    if (!expect('login', session.status === 204)) break flow;
    const { cookie } = session;
    expect('account', (await client.api('GET', '/account', { cookie })).status === 200);
    const created = await client.createLink(cookie, { destination });
    if (!expect('link creation', created.status === 201)) break flow;
    const link = JSON.parse(created.body);
    const path = `/${link.key}`;
    const listed = await client.api('GET', '/links', { cookie });
    expect('list', listed.status === 200 && listed.body.includes(link.id));
    expect('redirect of the new link', (await client.redirect(path)).status === 302);
    const counted = await environment.waitFor(async () => {
      const summary = await client.api('GET', `/links/${link.id}/metrics/summary`, { cookie });
      return summary.status === 200 && (JSON.parse(summary.body).totalVisits === 1);
    }, 3000);
    expect('dashboard', counted);
    expect('deactivation', (await client.api('POST', `/links/${link.id}/deactivate`, { cookie })).status < 300);
    expect('410 within 5 s of the deactivation', await environment.waitFor(async () => (await client.redirect(path)).status === 410, lifetimeMs + 500));
    expect('logout', (await client.api('POST', '/auth/logout', { cookie })).status === 204);
  }
  context.report(id, steps.length === 0, steps.length ? `failed: ${steps.join(', ')}` : 'every step answered as usual');
}

// limited sends requests of one subject on one route, twice the limit and a few
// more, and returns what each instance accepted and refused by its own
// counters. A server error is neither: it is counted apart.
export async function limited(context, route, limit, one) {
  const { client, environment } = context;
  const label = { route, method: route.endsWith('password') ? 'PUT' : 'POST' };
  const before = await environment.scrapes();
  const answers = await client.many(2 * limit + 6, 1, one);
  const total = await environment.counted(before, 'http_requests_total', label);
  const refused = await environment.counted(before, 'http_requests_total', { ...label, code: '429' });
  const failed = answers.filter((a) => !(a.status > 0 && a.status < 500));
  const without = answers.filter((a) => a.status === 429 && !(Number(a.headers['retry-after']) > 0));
  return {
    counted: instances.map((instance, i) => ({ instance, accepted: total[i] - refused[i], refused: refused[i] })),
    problems: [
      ...(failed.length ? [`${failed.length} requests got ${statuses(failed)}`] : []),
      ...(without.length ? ['a 429 without Retry-After'] : []),
    ],
  };
}

// judged adds to the verdict of judge what was wrong with the answers.
function judged(judge, limit, { counted, problems }, route) {
  const verdict = judge(limit, counted, route);
  return { passed: verdict.passed && problems.length === 0, detail: [verdict.detail, ...problems].join('; ') };
}

export const authRoute = (name) => `${api}${name === 'password-change' ? '/account/password' : `/auth/${name}`}`;

// authLimits runs limited on every authentication route. The body is empty, so
// that a request costs no password and sends no email: one that the limit
// accepts counts whatever its answer. judge says what each route must show.
export async function authLimits(context, judge) {
  const { client, settings } = context;
  const failed = [];
  let example;
  for (const name of authRoutes) {
    const change = name === 'password-change';
    const path = change ? '/account/password' : `/auth/${name}`;
    const found = await limited(context, authRoute(name), settings.authLimit, () =>
      client.api(change ? 'PUT' : 'POST', path, { body: {}, cookie: change ? context.cookie : undefined }),
    );
    const verdict = judged(judge, settings.authLimit, found, authRoute(name));
    example ??= verdict.detail;
    if (!verdict.passed) failed.push(`${name} (${verdict.detail})`);
  }
  const detail = failed.length ? failed.join('; ') : `${authRoutes.length} routes, limit ${settings.authLimit}, each: ${example}`;
  return { passed: failed.length === 0, detail };
}

export async function linkLimit(context, judge) {
  const { client, settings } = context;
  const route = `${api}/links`;
  const found = await limited(context, route, settings.linkLimit, () => client.createLink(context.cookie, {}));
  return judged(judge, settings.linkLimit, found, route);
}

// sharedLimits checks, from empty counters, that the instances share them.
export async function sharedLimits(context) {
  await context.environment.forgetLimits();
  const auth = await authLimits(context, limitShared);
  await context.environment.forgetLimits();
  const link = await linkLimit(context, limitShared);
  await context.environment.forgetLimits();
  return { auth, link };
}

// serving waits until NGINX sends both domains to every instance, by the
// counters of each one.
export async function serving(context, names = instances, limitMs = 30_000) {
  const { client, environment } = context;
  const routes = [{ route: '/{key}' }, { route: `${api}/account` }];
  const before = await environment.scrapes();
  return environment.waitFor(async () => {
    await client.many(4, 1, () => client.redirect(context.link.path));
    await client.many(4, 1, () => client.api('GET', '/account', { cookie: context.cookie }));
    const after = await environment.scrapes();
    return names.every((name) => {
      const i = instances.indexOf(name);
      if (!after[i]) return false;
      return routes.every((labels) => grew(before[i], after[i], labels));
    });
  }, limitMs);
}

// grew also holds for an instance that restarted since before, whose counters
// started again.
function grew(before, after, { route }) {
  const read = (samples) =>
    [...(samples ?? [])].filter(([name]) => name.startsWith('http_requests_total{') && name.includes(`route="${route}"`)).reduce((a, [, v]) => a + v, 0);
  const restarted = !before || before.get('process_start_time_seconds') !== after.get('process_start_time_seconds');
  return read(after) > (restarted ? 0 : read(before));
}

// normal checks, between two failures, that nothing of the last one is left:
// every component healthy and serving, the breaker closed, no event waiting and
// new ones stored.
export async function normal(context, id, phase) {
  const { environment, settings } = context;
  const problems = await environment.unhealthy();
  if (!problems.length && !(await serving(context))) problems.push('an instance does not serve');
  if (!problems.length) {
    const drained = await environment.waitFor(async () => (await environment.redisState('XLEN', 'events')) === '0', settings.claimAfterMs + 20_000, 500);
    if (!drained) problems.push('events are still pending');
    const closed = await environment.waitFor(async () => {
      await context.client.redirect(context.link.path);
      return (await environment.scrapes()).every((s) => s?.get('cache_circuit_breaker_state') === 0);
    }, 15_000);
    if (!closed) problems.push('a circuit breaker is not closed');
    // A consumer that was waiting after a failure takes up to 5 s to try again.
    let n = 0;
    const flowing = await environment.waitFor(async () => {
      const probe = `${phase}-${n++}`;
      const { redirected } = await visit(context, context.link, probe, 4);
      return redirected === 4 && (await waitStored(context, probe, 4, 2000)) !== null;
    }, 20_000);
    if (!flowing) problems.push('events are not stored within 2 s');
  }
  context.report(id, problems.length === 0, problems.join(', '));
}
