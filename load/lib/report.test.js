import assert from 'node:assert/strict';
import { test } from 'node:test';

import { defaults, notBaseline, options } from './options.js';
import { failureKind } from './outcome.js';
import { comparison, markdown } from './report.js';
import { cacheTotals, fromK6, hitRate, instance } from './summary.js';
import { judge } from './verdict.js';

const k6Summary = ({ started = 1000, redirected = 1000, dropped, p99 = 5, errors = {} } = {}) => ({
  metrics: {
    started: { values: { count: started } },
    redirected: { values: { count: redirected } },
    latency: { values: { med: 1, 'p(95)': 2, 'p(99)': p99, max: 30 } },
    ...(dropped ? { dropped_iterations: { values: { count: dropped } } } : {}),
    ...Object.fromEntries(Object.entries(errors).map(([kind, count]) => [`failed_${kind}`, { values: { count } }])),
  },
});

test('only a 302 to the expected destination is not a failure', () => {
  assert.equal(failureKind(302, 0, 'https://example.com/seed/1', 'https://example.com/seed/1'), '');
  assert.equal(failureKind(302, 0, 'https://example.com/seed/2', 'https://example.com/seed/1'), 'wrong_destination');
  assert.equal(failureKind(200, 0, undefined, 'x'), 'status_200');
  assert.equal(failureKind(503, 1503, undefined, 'x'), 'status_503');
  assert.equal(failureKind(418, 1418, undefined, 'x'), 'status_other');
  assert.equal(failureKind(0, 1050, undefined, 'x'), 'timeout');
  assert.equal(failureKind(0, 1212, undefined, 'x'), 'connection_refused');
  assert.equal(failureKind(0, 1000, undefined, 'x'), 'network_other');
});

// AC-LOD-05: not started, started and failed are told apart.
test('rates have their denominators, and not started counts as a failure', () => {
  const got = fromK6(k6Summary({ started: 900, redirected: 890, dropped: 100, errors: { status_503: 10 } }), 100, 10);
  assert.equal(got.scheduled, 1000);
  assert.equal(got.notStarted, 100);
  assert.equal(got.failed, 10);
  assert.equal(got.failureRate, 110 / 1000);
  assert.equal(got.redirectsPerSecond, 89);
  assert.equal(got.errors.status_503, 10);
  assert.equal(got.errors.interrupted, 0);
  assert.equal(got.cacheHitRate, null);
  assert.equal(got.drops, null);
  assert.throws(() => fromK6(k6Summary({ started: 0 }), 100, 10));
});

// AC-LOD-01, AC-LOD-02: what makes the realistic scenario miss.
test('the target has three parts', () => {
  const judged = (values) => judge(fromK6(k6Summary(values), 100, 10), 100);
  assert.deepEqual(judged({}), []);
  assert.match(judged({ p99: 20 })[0], /p99/);
  assert.equal(judged({ started: 999, redirected: 999, dropped: 1 }).length, 1);
  assert.equal(judged({ started: 900, redirected: 900 }).length, 1);
  assert.match(judged({ redirected: 990 }).join(), /failed.*redirects\/s/);
});

test('only a full run on a clean tree, plugged in, is a baseline', () => {
  const full = options({});
  const machine = { dirty: false, pluggedIn: true };
  assert.deepEqual(full.parameters, { ...defaults, links: 100000 });
  assert.deepEqual(notBaseline(full, machine), []);
  assert.equal(notBaseline(options({ DURATION: '10' }), machine).length, 1);
  assert.equal(notBaseline(options({ SCENARIOS: 'single' }), machine).length, 1);
  assert.equal(notBaseline(full, { dirty: true, pluggedIn: null }).length, 2);
  assert.deepEqual(options({ SCENARIOS: 'norepeat,realistic' }).scenarios, ['realistic', 'norepeat']);
  assert.throws(() => options({ RATE: '0' }));
  assert.throws(() => options({ SCENARIOS: 'all' }));
});

// AC-LOD-01: sustained is at least 4,995 correct redirects per second.
test('sustained at 5,000/s means 4,995 correct redirects per second', () => {
  // Over 300 s, with no failure and no latency to miss by.
  const judged = (redirects) => judge(fromK6(k6Summary({ started: redirects, redirected: redirects }), 5000, 300), 5000);
  assert.deepEqual(judged(4995 * 300), []);
  const below = judged(4995 * 300 - 1);
  assert.equal(below.length, 1);
  assert.match(below[0], /redirects\/s, below 4995/);
});

// AC-LOD-05: what does not exist yet is not available, never zero.
test('the report says whether it is a baseline', () => {
  const scenario = {
    load: fromK6(k6Summary(), 100, 10),
    instances: [{ name: 'app-1', problem: 'app-1 restarted during the window' }],
    serverLatencyMs: { p50: null, p99: null },
    cpuSeconds: { postgres: null },
    machineCpuSeconds: 3,
    intervalSeconds: 12,
    logBytes: null,
    problems: [],
    misses: [],
  };
  const report = {
    date: '2026-01-01T00:00:00Z',
    commit: { sha: 'abc', dirty: false },
    machine: { cpu: 'cpu', cores: 4, threads: 8, memoryGiB: 15, kernel: '6', pluggedIn: true, loadAverage: 0 },
    parameters: { ...options({}).parameters, sampleSeconds: 5, k6: '2' },
    invalid: [],
    notBaseline: [],
    scenarios: { realistic: scenario },
  };
  assert.match(markdown(report), /\*\*BASELINE:\*\*/);
  assert.match(markdown(report), /\| Cache hit rate, hits of all lookups \| not available \|/);
  assert.match(markdown(report), /\| Drops by location \| not available \|/);
  assert.equal(JSON.parse(comparison(report)).baseline, true);
  assert.match(markdown({ ...report, notBaseline: ['DURATION=10 instead of 300'] }), /\*\*NOT A BASELINE:\*\*/);
  const invalid = { ...report, invalid: ['app-1 restarted'] };
  assert.match(markdown(invalid), /\*\*INVALID/);
  assert.equal(JSON.parse(comparison(invalid)).baseline, false);
});

const scrape = (samples) => ['process_start_time_seconds 1', ...samples].join('\n');
const cacheSamples = (hits, misses, errors, writes) => [
  `cache_lookups_total{result="hit"} ${hits}`,
  `cache_lookups_total{result="miss"} ${misses}`,
  `cache_lookups_total{result="error"} ${errors}`,
  `cache_write_failures_total ${writes}`,
];

// AC-LOD-05: the hit rate is of both instances over the window, with its
// denominator, and a server without the metric has none, not zero.
test('the cache hit rate covers both instances or is not available', () => {
  const first = instance('app-1', scrape(cacheSamples(10, 5, 0, 0)), scrape(cacheSamples(100, 15, 0, 0)), []);
  const second = instance('app-2', scrape(cacheSamples(0, 0, 0, 0)), scrape(cacheSamples(0, 0, 100, 7)), []);
  assert.deepEqual(first.cache, { hits: 90, misses: 10, errors: 0, writeFailures: 0 });
  const totals = cacheTotals([first, second]);
  assert.deepEqual(totals, { hits: 90, misses: 10, errors: 100, writeFailures: 7, lookups: 200 });
  assert.equal(hitRate(totals), 0.45);

  const without = instance('app-2', scrape([]), scrape([]), []);
  assert.equal(without.cache, null);
  assert.equal(cacheTotals([first, without]), null);
  assert.equal(cacheTotals([first, { name: 'app-2', problem: 'restarted' }]), null);
  assert.equal(hitRate(null), null);
  // No lookup is not a rate of zero.
  assert.equal(hitRate(cacheTotals([instance('app-1', scrape(cacheSamples(0, 0, 0, 0)), scrape(cacheSamples(0, 0, 0, 0)), [])])), null);
});
