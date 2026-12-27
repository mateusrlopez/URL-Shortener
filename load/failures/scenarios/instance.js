// The loss of one Go instance: stopped or killed under load, killed with work
// and requests in hand, and what NGINX does about requests that fail.

import { statuses } from '../lib/client.js';
import { instances } from '../lib/environment.js';
import { attempts, lossBound, Unmet } from '../lib/judge.js';
import { isRedirect, newLink, normal, serving, settledEvents, signIn, stored, visit } from './common.js';

export default async function instance(context) {
  await context.environment.forgetLimits();
  await signIn(context);
  await underLoad(context, 'stop', 'app-1');
  await underLoad(context, 'kill', 'app-2');
  await published(context);
  await inFlight(context);
  await secondPass(context);
  await domains(context);
  await normal(context, 'instance.between', 'instance-normal');
}

const post = (context) => context.client.api('POST', '/auth/logout');

// underLoad stops or kills an instance under a steady stream of requests, brings
// it back, and says what was lost.
async function underLoad(context, verb, name) {
  const { environment, client, settings, cookie } = context;
  const link = await newLink(context);
  const phase = `instance-${verb}`;
  const referrer = client.referrer(phase);
  let sent = 0;
  const since = new Date().toISOString();
  const stream = client.steady(
    {
      // Each GET has a mark of its own, to find its event.
      get: () => {
        const mark = `${referrer}${sent++}`;
        return client.redirect(link.path, { headers: { Referer: mark } }).then((answer) => ({ mark, ...answer }));
      },
      head: () => client.redirect(link.path, { method: 'HEAD', headers: { Referer: referrer } }),
      read: () => client.api('GET', '/account', { cookie }),
      list: () => client.api('GET', '/links', { cookie }),
      post: () => post(context),
    },
    // Enough GETs that the lost instance holds events at any moment.
    { workers: { get: 8 } },
  );
  let downAt;
  const started = performance.now();
  try {
    await environment.sleep(3000);
    await (verb === 'stop' ? environment.stop(name) : environment.kill(name));
    downAt = performance.now();
    await environment.sleep(5000);
  } finally {
    await stream.stop();
  }
  const seconds = (performance.now() - started) / 1000;
  const of = (...kinds) => stream.answers.filter((a) => kinds.includes(a.kind));
  const after = (answers) => answers.filter((a) => a.sentAt > downAt).length;

  const visits = of('get', 'head');
  const failed = visits.filter((a) => !isRedirect(a, link));
  context.report(
    `instance.${verb}.redirect`,
    failed.length === 0 && after(visits) > 50,
    `${visits.length} GET and HEAD, ${after(visits)} after the ${verb}, ${failed.length} failed${failed.length ? ` (${statuses(failed)})` : ''}`,
  );

  const reads = of('read', 'list').filter((a) => a.status !== 200);
  const posts = of('post');
  const lost502 = posts.filter((a) => a.status === 502).length;
  const wrong = posts.filter((a) => a.status !== 204 && a.status !== 502).length;
  context.report(
    `instance.${verb}.management`,
    reads.length === 0 && wrong === 0 && after(posts) > 10,
    `${of('read', 'list').length} GET, ${reads.length} failed; ${posts.length} POST, ${lost502} got 502, ${wrong} another error`,
  );

  const answered = of('get').filter((a) => a.status === 302).map((a) => a.mark);
  const found = await settledEvents(context, phase, answered);
  // What NGINX sent to both instances may have an event from each.
  const resent = (await lines(context, since)).filter((l) => l.server === 's.localhost' && l.method === 'GET' && attempts(l.upstream_connect_time).sent > 1).length;
  const perSecond = answered.length / seconds;
  const bound = verb === 'stop' ? 0 : lossBound(perSecond, instances.length, settings.batchWaitMs, 300);
  context.report(
    `instance.${verb}.metrics`,
    found.settled && answered.length > 100 && found.lost <= bound && found.extra <= resent,
    `${answered.length} redirects (${perSecond.toFixed(0)}/s, ${(stream.answers.length / seconds).toFixed(0)} requests/s in all), ${found.stored} events stored, ${found.lost} visits lost, at most ${bound} allowed, ${found.extra} extra events for ${resent} GETs sent twice${found.settled ? '' : ', still arriving'}`,
  );

  await environment.start(name);
  const back = await serving(context, [name]);
  context.report(`instance.${verb}.return`, back !== null, back ? `${name} served redirects and management ${(back.ms / 1000).toFixed(1)} s after it was healthy` : `${name} got no traffic`);
}

// published kills an instance that has taken events from the stream and not yet
// stored them. The table of the events is locked, so that the storage of both
// consumers waits.
async function published(context) {
  const { environment, settings } = context;
  if (!(await serving(context))) throw new Unmet('the instances do not serve');
  const link = await newLink(context);
  // Only the events of this check may be in the stream.
  if (!(await environment.waitFor(async () => (await environment.redisState('XLEN', 'events')) === '0', 20_000))) throw new Unmet('events are still pending');
  const release = await environment.lockTable('access_events', 'SHARE', 8);
  let holders = 0;
  let redirected = 0;
  let inStream = 0;
  try {
    // In small steps, so that each consumer takes some of them.
    await environment.waitFor(async () => {
      redirected += (await visit(context, link, 'instance-published', 10)).redirected;
      // Nothing is left in a buffer, which the killed instance may lose. With
      // the table locked, nothing leaves the stream either.
      if (!(await environment.waitFor(async () => Number(await environment.redisState('XLEN', 'events')) === redirected, 2000, 50))) return false;
      // consumer, pending entries: a line each.
      const summary = (await environment.redisState('--raw', 'XPENDING', 'events', 'consumers')).split('\n');
      holders = summary.slice(3).filter((_, i) => i % 2 === 0).filter(Boolean).length;
      return holders >= 2;
    }, 4000, 300);
    inStream = Number(await environment.redisState('XLEN', 'events'));
    await environment.kill('app-1');
  } finally {
    await release();
  }
  const emptied = await environment.waitFor(async () => (await environment.redisState('XLEN', 'events')) === '0', settings.claimAfterMs + 20_000, 500);
  const found = await stored(context, 'instance-published');
  const total = Number(await environment.sql(`SELECT total FROM link_totals WHERE link_id = '${link.id}'`));
  // What the killed instance had still in its buffer is its own to lose.
  context.report(
    'instance.published',
    holders >= 2 && inStream === redirected && emptied !== null && found === redirected && total === redirected,
    `${holders} consumers held events at the kill; ${found} of ${redirected} stored, total of the link ${total}, stream empty ${emptied ? `after ${(emptied.ms / 1000).toFixed(1)} s` : 'never'}`,
  );
  await environment.start('app-1');
  if (!(await serving(context))) throw new Unmet('app-1 does not serve again');
}

// lines reads what NGINX logged since then.
async function lines(context, since) {
  return (await context.environment.logs('nginx', since))
    .split('\n')
    .filter((line) => line.startsWith('{'))
    .map((line) => JSON.parse(line));
}

// hold sends GET, HEAD and POST to both domains, each several times, and does
// not wait for them.
function hold(context, link) {
  const { client, cookie } = context;
  const send = (kind, one) => Array.from({ length: 4 }, () => one().then((a) => ({ kind, ...a })));
  return [
    ...send('redirect', () => client.redirect(link.path, { timeout: 30_000 })),
    ...send('head', () => client.redirect(link.path, { method: 'HEAD', timeout: 30_000 })),
    ...send('redirect-post', () => client.redirect('/healthz', { method: 'POST', timeout: 30_000 })),
    ...send('read', () => client.api('GET', '/account', { cookie, timeout: 30_000 })),
    ...send('post', () => client.api('POST', '/auth/logout', { timeout: 30_000 })),
  ];
}

const sentTwice = (log) => log.filter((l) => l.method === 'POST' && attempts(l.upstream_connect_time).sent > 1).length;

async function inFlight(context) {
  const { environment } = context;
  if (!(await serving(context))) throw new Unmet('the instances do not serve');
  const link = await newLink(context);
  const since = new Date().toISOString();
  await environment.pause('app-1');
  const requests = hold(context, link);
  // Long enough to be sent, short of the 2 s of s.localhost.
  await environment.sleep(400);
  await environment.kill('app-1');
  const answers = await Promise.all(requests);
  const log = await lines(context, since);
  const of = (kind) => answers.filter((a) => a.kind === kind);
  const retried = (server) => log.filter((l) => l.server === server && l.method !== 'POST' && attempts(l.upstream_connect_time).sent > 1).length;

  const visits = [...of('redirect'), ...of('head')];
  context.report(
    'instance.inflight.redirect',
    visits.every((a) => isRedirect(a, link)) && retried('s.localhost') > 0,
    `${statuses(visits)}; ${retried('s.localhost')} sent to the other instance`,
  );
  const reads = of('read');
  const posts = [...of('post'), ...of('redirect-post')];
  const lost = posts.filter((a) => a.status === 502).length;
  const wrong = posts.filter((a) => ![204, 405, 502].includes(a.status)).length;
  context.report(
    'instance.inflight.management',
    reads.every((a) => a.status === 200) && retried('app.localhost') > 0 && lost > 0 && wrong === 0 && sentTwice(log) === 0,
    `GET ${statuses(reads)}; POST ${statuses(posts)}, ${sentTwice(log)} sent twice`,
  );
  await environment.start('app-1');
  if (!(await serving(context))) throw new Unmet('app-1 does not serve again');
}

// secondPass takes an instance out of DNS while requests are stuck on it, as
// happens when one dies and does not answer. NGINX is then left with one server
// in the group and no retry, and only the second pass reaches the other one.
// Each domain has its own.
//
// NGINX reads the name again every 2 s. On app.localhost a request waits 10 s,
// so one attempt is enough. On s.localhost it waits 2 s, so an attempt may
// miss: its requests then take the usual retry, and the experiment is repeated
// until both a GET and a HEAD took the second pass. A request that fails, in
// any attempt, fails the check: without the second pass the stuck ones get 502.
async function secondPass(context) {
  const attemptsAllowed = 8;
  const passed = { GET: 0, HEAD: 0, app: 0 };
  const seen = [];
  const seenApp = [];
  const wrong = [];
  let lost = 0;
  let tried = 0;
  while (tried < attemptsAllowed && !wrong.length && !(passed.GET && passed.HEAD && passed.app)) {
    tried++;
    const found = await unlisted(context);
    passed.GET += found.passes('s.localhost', 'GET');
    passed.HEAD += found.passes('s.localhost', 'HEAD');
    passed.app += found.passes('app.localhost', 'GET');
    for (const answer of found.visits) {
      seen.push(answer);
      const good = answer.method === 'GET' ? isRedirect(answer, found.link) : answer.status === 302;
      if (!good) wrong.push(`${answer.method} ${answer.status}`);
    }
    seenApp.push(...found.reads);
    wrong.push(...found.reads.filter((a) => a.status !== 200).map((a) => `GET on app.localhost ${a.status}`));
    // Go answers 405 to a POST of /healthz.
    lost += found.posts.filter((a) => a.status === 502).length;
    wrong.push(...found.posts.filter((a) => a.status !== 405 && a.status !== 502).map((a) => `POST ${a.status}`));
    if (found.passes('s.localhost', 'POST')) wrong.push('a POST took the second pass');
    if (sentTwice(found.log)) wrong.push('a POST was sent twice');
  }
  context.report(
    'instance.secondpass',
    wrong.length === 0 && passed.GET > 0 && passed.HEAD > 0 && passed.app > 0 && lost > 0,
    `s.localhost: GET and HEAD ${statuses(seen)}, ${passed.GET} GET and ${passed.HEAD} HEAD took the second pass; app.localhost: GET ${statuses(seenApp)}, ${passed.app} took it; ${tried} attempts; ${lost} POST got 502${wrong.length ? `; wrong: ${[...new Set(wrong)].join(', ')}` : ''}`,
  );
}

// unlisted is one attempt. The instance is paused, so that what reaches it
// stays there, and then disconnected from the network, which takes it out of
// DNS.
async function unlisted(context) {
  const { environment, client, cookie } = context;
  if (!(await serving(context))) throw new Unmet('the instances do not serve');
  const link = await newLink(context);
  const since = new Date().toISOString();
  const send = (method) => client.redirect(method === 'POST' ? '/healthz' : link.path, { method, timeout: 30_000 }).then((a) => ({ method, ...a }));
  const requests = [];
  const reads = [];
  await environment.pause('app-1');
  // Sent from before the instance leaves DNS, and late enough that the name is
  // read again while the first ones still wait.
  let cut;
  const timer = setTimeout(() => {
    cut = environment.disconnect('app-1');
    // Caught here as well, so that a failure waits for the await below.
    cut.catch(() => {});
  }, 1500);
  try {
    for (let i = 0; i < 25; i++) {
      requests.push(send('GET'), send('HEAD'), send('POST'));
      reads.push(client.api('GET', '/account', { cookie, timeout: 30_000 }));
      await environment.sleep(100);
    }
  } finally {
    // The disconnection never outlives this: not yet begun, it never does, and
    // begun, it ends before the environment is restored.
    clearTimeout(timer);
    await cut?.catch(() => {});
  }
  if (!cut) throw new Error('app-1 was not disconnected in time');
  await cut;
  const answers = await Promise.all(requests);
  const read = await Promise.all(reads);
  const log = await lines(context, since);
  await environment.reconnect('app-1');
  await environment.unpause('app-1');
  return {
    link,
    log,
    reads: read,
    visits: answers.filter((a) => a.method !== 'POST'),
    posts: answers.filter((a) => a.method === 'POST'),
    passes: (server, method) => log.filter((l) => l.server === server && l.method === method && attempts(l.upstream_connect_time).secondPass).length,
  };
}

// domains puts a stand-in in place of each instance, so that a route of one
// domain can fail while the other one is served.
async function domains(context) {
  const { environment, client } = context;
  const found = [];
  const problems = [];
  await environment.stop('app-1');
  await environment.stop('app-2');
  try {
    const names = [await environment.standIn('app-1'), await environment.standIn('app-2')];
    const standIn = (domain, path) => client.request(domain, path, { timeout: 30_000 });
    // Both have answered through a domain once its group has both.
    const both = async (domain, path, limitMs) => {
      const seen = new Set();
      return environment.waitFor(async () => {
        const answer = await standIn(domain, path);
        if (answer.status === 200) seen.add(/^Stand-in: (.*)$/m.exec(answer.body)?.[1]);
        return seen.size === 2;
      }, limitMs, 50);
    };
    for (const [domain, path] of [['app.localhost', '/api/echo'], ['s.localhost', '/echo']]) {
      if (!(await both(domain, path, 30_000))) throw new Unmet(`${domain} does not reach both stand-ins`);
    }
    const cases = [
      ['app.localhost', '/api/slow', 's.localhost', '/echo'],
      ['app.localhost', '/api/drop', 's.localhost', '/echo'],
      ['s.localhost', '/drop', 'app.localhost', '/api/echo'],
    ];
    for (const [domain, path, other, otherPath] of cases) {
      // NGINX counts the 1 s of fail_timeout in whole seconds, so an earlier
      // failure may skip an instance for up to 2 s.
      await environment.sleep(2500);
      const kind = path.split('/').pop();
      for (const name of names) await environment.docker(['exec', name, 'rm', '-f', `/tmp/${kind}`]);
      let running = true;
      const failing = Promise.all(Array.from({ length: 4 }, () => client.request(domain, path, { method: 'POST', timeout: 30_000 }))).finally(() => (running = false));
      const others = [];
      while (running) {
        others.push(await standIn(other, otherPath));
        await environment.sleep(50);
      }
      // At once, while an instance that failed is still skipped.
      const still = await both(other, otherPath, 700);
      const answered = await failing;
      let counted = 0;
      for (const name of names) counted += Number((await environment.docker(['exec', name, 'sh', '-c', `test -s /tmp/${kind} && echo 1 || echo 0`])).trim());
      const failed = others.filter((a) => a.status !== 200).length;
      if (!answered.every((a) => a.status === 502)) problems.push(`${domain}${path}: ${statuses(answered)}`);
      if (counted !== 2) problems.push(`${domain}${path} failed on ${counted} instances only`);
      if (failed || !still) problems.push(`after ${domain}${path}, ${failed} requests to ${other} failed${still ? '' : ' and an instance was skipped'}`);
      found.push(`${domain}${path} failed on both, none of ${others.length} requests to ${other}`);
    }
  } finally {
    await environment.removeStandIns();
    await environment.start('app-1');
    await environment.start('app-2');
  }
  context.report('instance.domains', problems.length === 0, problems.join('; ') || found.join('; '));
}
