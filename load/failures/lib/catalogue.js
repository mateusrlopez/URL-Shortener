// Every check there is, declared before anything runs: a check that the run
// never reports counts as failed, never as passed.

export const columns = ['Redirect', 'Metrics', 'Management'];

// The rows of the table in docs/architecture.md, "Failure behavior", with the
// text of each cell. A test compares them with the document.
export const table = {
  '`redis-cache`': ['PostgreSQL, `503` for the excess', 'Normal', 'Normal'],
  '`redis-state`': ['Normal', 'Drops and counts', 'Local limit per instance'],
  PostgreSQL: ['Cache for up to 5 s, then `503`', 'Pile up in the stream up to the cap', 'Unavailable'],
  'One Go instance': [
    'The other takes over. NGINX sends a failed `GET` or `HEAD` through the instances once more, and keeps the failures of each domain apart, so that a slow management route never takes an instance from the redirects',
    'Loses only its buffer',
    'The other takes over. A `POST` in flight may get a `502` and is not retried',
  ],
  Mailpit: ['Normal', 'Normal', 'Account is created, email can be resent'],
};

const [cache, state, database, instance, mail] = Object.keys(table);
const redirect = (row) => `${row} / Redirect`;
const metrics = (row) => `${row} / Metrics`;
const management = (row) => `${row} / Management`;

export const scenarios = ['baseline', 'redis-cache', 'redis-state', 'postgres', 'mailpit', 'instance'];

const check = (scenario, id, tags, title) => ({ scenario, id, tags: [tags].flat(), title });

export const checks = [
  check('baseline', 'base.redirect', 'normal', 'GET and HEAD redirect, unknown is 404, deactivated is 410'),
  check('baseline', 'base.metrics', 'normal', 'events are stored within 2 s, none dropped'),
  check('baseline', 'base.management', 'normal', 'account, email, login, link, deactivation and dashboard work'),
  check('baseline', 'base.limit.auth', ['normal', 'AC-LIM-01', 'AC-LIM-04'], 'each authentication route accepts its limit, shared by the instances'),
  check('baseline', 'base.limit.link', ['normal', 'AC-LIM-02', 'AC-LIM-04'], 'link creation accepts its limit, shared by the instances'),

  check('redis-cache', 'cache.redirect.postgres', [redirect(cache), 'AC-OPS-01'], 'redirects continue through PostgreSQL, and the breaker stops the calls to the cache'),
  check('redis-cache', 'cache.redirect.excess', [redirect(cache), 'AC-OPS-01'], 'reads over the limit of an instance get 503 at once, and no request waits without limit'),
  check('redis-cache', 'cache.metrics', metrics(cache), 'events are stored within 2 s, none dropped'),
  check('redis-cache', 'cache.management', management(cache), 'account, email, login, link, deactivation and dashboard work'),
  check('redis-cache', 'cache.management.limit', management(cache), 'the limits stay shared by the instances'),
  check('redis-cache', 'cache.return', 'AC-OPS-02', 'caching resumes on both instances, without a restart'),
  check('redis-cache', 'cache.between', 'between', 'the environment is back to normal'),

  check('redis-state', 'state.redirect', [redirect(state), 'AC-OPS-04'], 'GET and HEAD redirect, unknown is 404, deactivated is 410'),
  check('redis-state', 'state.metrics', [metrics(state), 'AC-OPS-04', 'AC-EVT-06'], 'every event is dropped and counted'),
  check('redis-state', 'state.limit.auth', [management(state), 'AC-OPS-05', 'AC-LIM-01', 'AC-LIM-03'], 'each instance enforces the limit of each authentication route on its own'),
  check('redis-state', 'state.limit.link', [management(state), 'AC-OPS-05', 'AC-LIM-02', 'AC-LIM-03'], 'each instance enforces the limit of link creation on its own'),
  check('redis-state', 'state.management.login', [management(state)], 'a login with valid input works'),
  check('redis-state', 'state.return.limit', ['AC-LIM-04', 'return'], 'the limits are shared again'),
  check('redis-state', 'state.return.events', 'return', 'events are stored again'),
  check('redis-state', 'state.between', 'between', 'the environment is back to normal'),

  check('postgres', 'database.redirect.cached', [redirect(database), 'AC-OPS-03'], 'a cached link redirects until 5 s after it was read, then gets 503'),
  check('postgres', 'database.redirect.uncached', [redirect(database), 'AC-OPS-03', 'AC-EVT-01'], 'what is not cached gets 503 within the limit, also an unknown address'),
  check('postgres', 'database.metrics.pending', metrics(database), 'events pile up in the stream, none dropped'),
  check('postgres', 'database.management', management(database), 'every management operation fails with a server error'),
  check('postgres', 'database.return.events', [metrics(database), 'return'], 'what was pending is stored after PostgreSQL returns'),
  check('postgres', 'database.return.service', 'return', 'redirects and management work again, without a restart'),
  check('postgres', 'database.between', 'between', 'the environment is back to normal'),

  check('mailpit', 'mail.redirect', redirect(mail), 'GET and HEAD redirect, unknown is 404, deactivated is 410'),
  check('mailpit', 'mail.metrics', metrics(mail), 'events are stored within 2 s, none dropped'),
  check('mailpit', 'mail.management.created', management(mail), 'sign-up is accepted, the account is created and can log in'),
  check('mailpit', 'mail.management.resent', management(mail), 'the email can be resent, arrives once Mailpit is back and verifies'),
  check('mailpit', 'mail.between', 'between', 'the environment is back to normal'),

  check('instance', 'instance.stop.redirect', [redirect(instance), 'AC-OPS-06'], 'SIGTERM under load: every GET and HEAD redirects'),
  check('instance', 'instance.stop.metrics', [metrics(instance), 'AC-OPS-06'], 'SIGTERM under load: no event is lost'),
  check('instance', 'instance.stop.management', [management(instance), 'AC-OPS-06'], 'SIGTERM under load: no GET fails, a POST gets its answer or 502'),
  check('instance', 'instance.stop.return', ['AC-OPS-06', 'return'], 'the stopped instance serves both domains again'),
  check('instance', 'instance.kill.redirect', [redirect(instance), 'AC-OPS-06'], 'SIGKILL under load: every GET and HEAD redirects'),
  check('instance', 'instance.kill.metrics', [metrics(instance), 'AC-OPS-06'], 'SIGKILL under load: no more events lost than a buffer holds'),
  check('instance', 'instance.kill.management', [management(instance), 'AC-OPS-06'], 'SIGKILL under load: no GET fails, a POST gets its answer or 502'),
  check('instance', 'instance.kill.return', ['AC-OPS-06', 'return'], 'the killed instance serves both domains again'),
  check('instance', 'instance.published', [metrics(instance), 'AC-EVT-08', 'AC-EVT-05'], 'events that a killed instance had taken from the stream are taken over by the other and counted once'),
  check('instance', 'instance.inflight.redirect', [redirect(instance), 'AC-OPS-06'], 'killed with requests in flight: every GET and HEAD is answered by the other'),
  check('instance', 'instance.inflight.management', [management(instance), 'AC-OPS-06'], 'killed with requests in flight: GET answered, POST gets 502 and is not sent again'),
  check('instance', 'instance.secondpass', redirect(instance), 'a GET or HEAD stuck on an instance that leaves DNS goes through once more, a POST does not'),
  check('instance', 'instance.domains', redirect(instance), 'failures of management take no instance from the redirects, and the opposite'),
  check('instance', 'instance.between', 'between', 'the environment is back to normal'),
];
