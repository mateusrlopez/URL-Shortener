// The numbers of one scenario, from the summary of k6 and the scrapes.

import { failureKinds } from './outcome.js';
import { delta, parse, quantile, restarted, select, sum } from './metrics.js';

export const route = '/{key}';

// fromK6 reads the summary of the measured run. A counter that was never added
// to is absent from it.
export function fromK6(summary, rate, seconds) {
  const count = (name) => summary.metrics[name]?.values.count ?? 0;
  const started = count('started');
  const redirected = count('redirected');
  const notStarted = count('dropped_iterations');
  const errors = Object.fromEntries(failureKinds.map((kind) => [kind, count(`failed_${kind}`)]));
  // Started and never finished, which the timeout makes impossible.
  errors.interrupted = started - redirected - Object.values(errors).reduce((a, b) => a + b, 0);
  const failed = started - redirected;
  const latency = summary.metrics.latency?.values;
  if (started === 0 || !latency) throw new Error('k6 sent no request');
  return {
    scheduled: rate * seconds,
    started,
    notStarted,
    failed,
    errors,
    redirected,
    redirectsPerSecond: redirected / seconds,
    requestsPerSecond: started / seconds,
    failureRate: (failed + notStarted) / (started + notStarted),
    latencyMs: { p50: latency.med, p95: latency['p(95)'], p99: latency['p(99)'], max: latency.max },
    cacheHitRate: null,
    drops: null,
  };
}

// instance compares the scrapes of one instance. A scrape is the text of
// /metrics, or null when it could not be read.
export function instance(name, before, after, samples) {
  if (before === null || after === null) {
    return { name, problem: `${name}: /metrics could not be read ${before === null ? 'before' : 'after'} the window` };
  }
  const first = parse(before);
  const last = parse(after);
  if (restarted(first, last)) return { name, problem: `${name} restarted during the window` };
  const grown = delta(first, last);
  const pools = {};
  for (const { labels } of select(last, 'db_pool_max_connections')) {
    const pool = { pool: labels.pool };
    const counted = (metric) => sum(grown, metric, pool);
    const inUse = samples.map((text) => sum(parse(text), 'db_pool_in_use_connections', pool));
    pools[labels.pool] = {
      max: sum(last, 'db_pool_max_connections', pool),
      inUseMean: inUse.length ? inUse.reduce((a, b) => a + b, 0) / inUse.length : null,
      inUsePeak: inUse.length ? Math.max(...inUse) : null,
      samples: inUse.length,
      acquires: counted('db_pool_acquires_total'),
      waited: counted('db_pool_waited_acquires_total'),
      givenUp: counted('db_pool_canceled_acquires_total'),
      waitSeconds: counted('db_pool_acquire_wait_seconds_total'),
    };
  }
  const byCode = {};
  for (const { labels, value } of select(grown, 'http_requests_total', { route })) {
    if (value > 0) byCode[labels.code] = (byCode[labels.code] ?? 0) + value;
  }
  return {
    name,
    requests: sum(grown, 'http_requests_total', { route }),
    byCode,
    cache: cacheCounts(last, grown),
    protection: protectionCounts(last, grown),
    cpuSeconds: sum(grown, 'process_cpu_seconds_total'),
    pools,
    grown,
  };
}

// cacheCounts is what the link cache of one instance counted in the window, or
// null for a server without the metric, which is not the same as zero.
function cacheCounts(last, grown) {
  if (select(last, 'cache_lookups_total').length === 0) return null;
  const [hits, misses, errors] = ['hit', 'miss', 'error'].map((result) => sum(grown, 'cache_lookups_total', { result }));
  return { hits, misses, errors, writeFailures: sum(grown, 'cache_write_failures_total') };
}

// protectionCounts is how often the circuit breaker entered each state and how
// many reads the limit refused in the window, each null for a server without
// the metric.
function protectionCounts(last, grown) {
  const has = (metric) => select(last, metric).length > 0;
  const entered = (state) => sum(grown, 'cache_circuit_breaker_transitions_total', { state });
  return {
    breaker: has('cache_circuit_breaker_transitions_total')
      ? { open: entered('open'), halfOpen: entered('half_open'), closed: entered('closed') }
      : null,
    readsRefused: has('redirect_reads_refused_total') ? sum(grown, 'redirect_reads_refused_total') : null,
  };
}

// protectionTotals adds what every instance counted, each null when one of them
// has no number.
export function protectionTotals(instances) {
  const total = (read) => {
    const values = instances.map((i) => read(i.protection));
    return values.length === 0 || values.some((v) => v === null || v === undefined)
      ? null
      : values.reduce((a, b) => a + b, 0);
  };
  return {
    opened: total((p) => (p?.breaker ? p.breaker.open : null)),
    halfOpened: total((p) => (p?.breaker ? p.breaker.halfOpen : null)),
    closed: total((p) => (p?.breaker ? p.breaker.closed : null)),
    readsRefused: total((p) => p?.readsRefused),
  };
}

// The metrics AC-OPS-08 asks of each instance: latency, drops, cache hits,
// circuit breaker state and pending events.
export const requiredMetrics = [
  'http_request_duration_seconds_count',
  'events_dropped_total',
  'cache_lookups_total',
  'cache_circuit_breaker_state',
  'events_pending',
];

export function missingMetrics(text) {
  const samples = parse(text);
  return requiredMetrics.filter((name) => select(samples, name).length === 0);
}

// cacheTotals adds the counts of every instance over the same window. It is
// null when one of them has none: a part would pass for the whole.
export function cacheTotals(instances) {
  if (instances.length === 0 || instances.some((i) => !i.cache)) return null;
  const total = { hits: 0, misses: 0, errors: 0, writeFailures: 0 };
  for (const { cache } of instances) {
    for (const name of Object.keys(total)) total[name] += cache[name];
  }
  const lookups = total.hits + total.misses + total.errors;
  return { ...total, lookups };
}

// hitRate is the hits of all lookups, errors among them.
export function hitRate(totals) {
  return totals && totals.lookups > 0 ? totals.hits / totals.lookups : null;
}

// serverLatencyMs is what the instances measured, from the request reaching Go
// to the answer, over all of them.
export function serverLatencyMs(instances) {
  const all = new Map();
  for (const { grown } of instances) {
    for (const [sample, value] of grown ?? []) all.set(sample, (all.get(sample) ?? 0) + value);
  }
  const at = (q) => {
    const seconds = quantile(q, all, 'http_request_duration_seconds', { route });
    return seconds === null ? null : seconds * 1000;
  };
  return { p50: at(0.5), p99: at(0.99) };
}
