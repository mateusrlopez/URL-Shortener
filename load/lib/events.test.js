import assert from 'node:assert/strict';
import { test } from 'node:test';

import { compare } from './compare.js';
import {
  buffered,
  countSql,
  counterTotals,
  eventCounts,
  events,
  eventWindow,
  integer,
  markSql,
  peakPending,
  waitEmpty,
} from './events.js';
import { options } from './options.js';
import { comparison, markdown } from './report.js';
import { exitCode } from './run-state.js';
import { fromK6, instance, missingMetrics, protectionTotals } from './summary.js';
import { judgeEvents, misses } from './verdict.js';

const scrape = ({ accepted = 0, published = 0, stored = 0, duplicates = 0, full = 0, stream = 0, shutdown = 0, consumer = 0, pending = 0, opened = 0, refused = 0 } = {}) =>
  `process_start_time_seconds 1
events_accepted_total ${accepted}
events_published_total ${published}
events_stored_total ${stored}
events_duplicate_total ${duplicates}
events_dropped_total{location="buffer",reason="full"} ${full}
events_dropped_total{location="buffer",reason="shutdown"} ${shutdown}
events_dropped_total{location="stream",reason="failed"} ${stream}
events_dropped_total{location="consumer",reason="failed"} ${consumer}
events_pending ${pending}
cache_circuit_breaker_transitions_total{state="open"} ${opened}
cache_circuit_breaker_transitions_total{state="half_open"} 0
cache_circuit_breaker_transitions_total{state="closed"} ${opened}
redirect_reads_refused_total ${refused}
`;

// A clock that only moves when the drain sleeps.
function clock() {
  let at = 0;
  return { now: () => at, sleep: async (ms) => (at += ms) };
}
const reader = (readings) => {
  let n = 0;
  return async () => readings[Math.min(n++, readings.length - 1)];
};

// AC-LOD-03: what waits in a buffer is what was accepted and not yet published
// or dropped. A full buffer never accepted its event.
test('the buffer of an instance comes from its counters', () => {
  assert.equal(buffered(scrape({ accepted: 100, published: 60, stream: 10, shutdown: 5, full: 7 })), 25);
  assert.equal(buffered(scrape({ accepted: 100, published: 100 })), 0);
  assert.equal(buffered(null), null);
  assert.equal(buffered('process_start_time_seconds 1'), 'none');
});

test('the pipeline is empty after two empty readings, and not before', async () => {
  const empty = { stream: 0, buffered: [0, 0] };
  const got = await waitEmpty({
    read: reader([{ stream: 5, buffered: [0, 0] }, empty, { stream: 0, buffered: [0, 3] }, empty, empty]),
    ...clock(),
  });
  assert.deepEqual(got, { empty: true, seconds: 2, stream: 0, buffered: 0 });
});

// AC-LOD-03: neither an unknown stream nor an unknown buffer is an empty one.
test('at the limit of the drain what is pending is reported', async () => {
  const limited = (reading) => waitEmpty({ read: reader([reading]), ...clock(), limitSeconds: 2 });
  assert.deepEqual(await limited({ stream: 4, buffered: [1, 2] }), { empty: false, seconds: 2, stream: 4, buffered: 3 });
  assert.equal((await limited({ stream: null, buffered: [0, 0] })).empty, false);
  assert.deepEqual(await limited({ stream: 0, buffered: [0, null] }), { empty: false, seconds: 2, stream: 0, buffered: null });
});

// AC-LOD-03: the events of the warm-up are stored before the mark, and only
// those from the mark on are counted.
test('the warm-up is not counted in the window', async () => {
  // Events wait in the stream until a reading of the pipeline, which stores
  // them at the time of the database.
  const stored = [];
  let pending = 0;
  let time = 0;
  const statements = [];
  const got = await eventWindow({
    warmup: async () => ((pending += 30), 30),
    measured: async (offset) => ((pending += 100), { offset, endedAt: 0 }),
    read: async () => {
      const found = { stream: pending, buffered: [0, 0] };
      for (; pending > 0; pending--) stored.push(++time);
      return found;
    },
    query: async (sql) => {
      statements.push(sql);
      if (sql === markSql) return ++time;
      const since = Number(/to_timestamp\((\d+) /.exec(sql)?.[1] ?? 0);
      return stored.filter((at) => at >= since).length;
    },
    ...clock(),
  });
  assert.equal(got.stored, 100);
  assert.equal(got.run.offset, 30);
  assert.equal(got.warmupDrain.empty, true);
  assert.equal(got.drain.empty, true);
  assert.equal(statements.length, 2);

  assert.match(countSql(1234), /FROM access_events WHERE occurred_at >= to_timestamp\(1234 \/ 1000000\.0\)$/);
  assert.throws(() => countSql(null));
  assert.equal(integer('1500000\n'), 1500000);
  assert.equal(integer('(error) LOADING\n'), null);
  assert.equal(integer(''), null);
  assert.equal(integer(null), null);
});

// AC-LOD-03: without a mark there is no window, and the whole table is never
// counted in its place.
test('a failed mark leaves the events uncounted', async () => {
  const got = await eventWindow({
    warmup: async () => 0,
    measured: async () => ({ endedAt: 0 }),
    read: async () => ({ stream: 0, buffered: [0, 0] }),
    query: async (sql) => (sql === markSql ? null : 5000),
    ...clock(),
  });
  assert.equal(got.stored, null);
});

// AC-LOD-03: the drain after the window starts when the load ended, so what
// runs between the two is in its time.
test('the drain is timed from the end of the load', async () => {
  const time = clock();
  const got = await eventWindow({
    warmup: async () => 0,
    measured: async () => {
      const endedAt = time.now();
      await time.sleep(5000);
      return { endedAt };
    },
    read: async () => ({ stream: 0, buffered: [0, 0] }),
    query: async () => 1,
    ...time,
  });
  assert.equal(got.drain.seconds - got.warmupDrain.seconds, 5);
});

// AC-LOD-03, AC-LOD-05: every instance shows the one stream.
test('pending events are never added over the instances', () => {
  assert.equal(peakPending([scrape({ pending: 700 }), scrape({ pending: 700 }), scrape({ pending: 100 }), null]), 700);
  assert.equal(peakPending([null]), null);
  assert.equal(peakPending(['process_start_time_seconds 1']), null);
});

// AC-LOD-05: drops by location, over both instances, and a server without the
// metrics has none rather than zero.
test('the counters cover both instances or are not available', () => {
  const first = eventCounts('app-1', scrape({ stored: 10, full: 1 }), scrape({ stored: 110, full: 4, stream: 2, duplicates: 1 }));
  const second = eventCounts('app-2', scrape(), scrape({ stored: 50, consumer: 5 }));
  const totals = counterTotals([first, second]);
  assert.equal(totals.stored, 150);
  assert.equal(totals.duplicates, 1);
  assert.deepEqual(totals.drops, { buffer: 3, stream: 2, consumer: 5 });
  assert.equal(totals.reasons['buffer/full'], 3);

  const bare = 'process_start_time_seconds 1';
  const without = eventCounts('app-2', bare, bare);
  assert.deepEqual([without.stored, without.duplicates, without.drops], [null, null, null]);
  assert.deepEqual(counterTotals([first, without]), { stored: null, duplicates: null, drops: null, reasons: null });
  assert.match(eventCounts('app-2', scrape(), null).problem, /could not be read/);
  assert.match(eventCounts('app-2', scrape({ stored: 9 }), scrape({ stored: 1 })).problem, /restarted/);
});

test('breaker changes and refused reads cover both instances or are not available', () => {
  const one = instance('app-1', scrape(), scrape({ opened: 2, refused: 3 }), []);
  const two = instance('app-2', scrape(), scrape({ opened: 1 }), []);
  assert.deepEqual(protectionTotals([one, two]), { opened: 3, halfOpened: 0, closed: 3, readsRefused: 3 });
  const without = instance('app-2', 'process_start_time_seconds 1', 'process_start_time_seconds 1', []);
  assert.deepEqual(protectionTotals([one, without]), { opened: null, halfOpened: null, closed: null, readsRefused: null });
});

const counters = (drops = { buffer: 0, stream: 0, consumer: 0 }, stored = 1000) => ({
  stored,
  duplicates: 0,
  drops,
  reasons: drops && Object.fromEntries(Object.entries(drops).map(([l, n]) => [`${l}/failed`, n])),
});
const emptied = { empty: true, seconds: 1.2, stream: 0, buffered: 0 };
const eventsOf = (stored, more = {}) =>
  events({ received: 1000, stored, counters: counters(), peak: 10, drain: emptied, warmupDrain: emptied, ...more });

// AC-LOD-03: at most 1% of the 302 received are without a stored event.
test('more than 1% not stored misses the target', () => {
  assert.deepEqual(judgeEvents(eventsOf(1000)), []);
  assert.deepEqual(judgeEvents(eventsOf(990)), []);
  assert.match(judgeEvents(eventsOf(989))[0], /1\.100% .* not stored/);
  assert.match(judgeEvents(eventsOf(null))[0], /could not be counted/);
  const stuck = { empty: false, seconds: 120, stream: 100, buffered: 0 };
  assert.match(judgeEvents(eventsOf(900, { drain: stuck }))[0], /not empty at the limit/);
});

const k6Summary = {
  metrics: {
    started: { values: { count: 1000 } },
    redirected: { values: { count: 1000 } },
    latency: { values: { med: 1, 'p(95)': 2, 'p(99)': 5, max: 30 } },
  },
};

// AC-LOD-03: more events than 302 is a difference below zero, shown as it is.
test('a difference below zero is not clamped', () => {
  const more = eventsOf(1010);
  assert.equal(more.difference, -10);
  assert.equal(more.share, -0.01);
  assert.match(markdown(reportOf(more)), /\| Difference: 302 without a stored event \| -10 \| -1\.000% \|/);
});

// AC-LOD-04: the other scenarios report the same numbers and never fail.
test('only the realistic scenario can fail the run', () => {
  const result = fromK6(k6Summary, 100, 10);
  const lost = eventsOf(500);
  assert.equal(misses('single', result, 100, lost), null);
  assert.equal(misses('norepeat', result, 100, lost), null);
  assert.equal(misses('realistic', result, 100, lost).length, 1);
  assert.equal(exitCode({ invalid: [], scenarios: { single: { misses: null }, realistic: { misses: [] } } }), 0);
});

// AC-OPS-08: what each instance has to expose.
test('a missing metric of an instance is named', () => {
  const complete = `${scrape()}http_request_duration_seconds_count 0
cache_lookups_total{result="hit"} 0
cache_circuit_breaker_state 0
`;
  assert.deepEqual(missingMetrics(complete), []);
  assert.deepEqual(missingMetrics(complete.replace('events_pending 0\n', '')), ['events_pending']);
  assert.deepEqual(missingMetrics(scrape()), ['http_request_duration_seconds_count', 'cache_lookups_total', 'cache_circuit_breaker_state']);
});

const scenario = (eventsSection) => ({
  load: fromK6(k6Summary, 100, 10),
  instances: [instance('app-1', scrape(), scrape({ opened: 4, refused: 7 }), [])],
  events: eventsSection,
  serverLatencyMs: { p50: null, p99: null },
  cpuSeconds: {},
  machineCpuSeconds: 3,
  intervalSeconds: 12,
  logBytes: null,
  problems: [],
  misses: [],
});
const reportOf = (eventsSection) => ({
  date: '2026-01-01T00:00:00Z',
  commit: { sha: 'abc', dirty: false },
  machine: { cpu: 'cpu', cores: 4, threads: 8, memoryGiB: 15, kernel: '6', pluggedIn: true, loadAverage: 0 },
  parameters: { ...options({}).parameters, sampleSeconds: 5, k6: '2' },
  invalid: [],
  notBaseline: [],
  metrics: { missing: { 'app-1': [] }, hiddenByNginx: true },
  scenarios: { realistic: scenario(eventsSection) },
});

// AC-LOD-05, AC-LOD-03: the report has the numbers of the events.
test('the report shows the events, and a disagreement between the two readings', () => {
  const text = markdown(
    reportOf(eventsOf(950, { counters: counters({ buffer: 30, stream: 15, consumer: 0 }, 940), drain: { empty: false, seconds: 120, stream: 5, buffered: 0 } })),
  );
  assert.match(text, /\| 302 received by k6 \| 1,000 \|/);
  assert.match(text, /\| Events stored, counted in PostgreSQL \| 950 \| 95\.000% \|/);
  assert.match(text, /\| Difference: 302 without a stored event \| 50 \| 5\.000% \|/);
  assert.match(text, /two readings disagree.* 940 .* 950/);
  assert.match(text, /\| Drops by location \| buffer 30, stream 15, consumer 0 \|/);
  assert.match(text, /Difference not explained by them: 5\./);
  assert.match(text, /\| Most pending seen \(events_pending, the one stream\) \| 10 \|/);
  assert.match(text, /not empty 120 s after the window.*5 in the stream/);
  assert.match(text, /\| Reads refused by the limit \| 7 \|/);
  assert.match(text, /\| Circuit breaker openings \| 4 \|/);
  assert.match(text, /NGINX answers 404/);

  const without = markdown(reportOf(eventsOf(1000, { counters: counters(null, null), peak: null })));
  assert.match(without, /\| Drops by location \| not available \|/);
  assert.match(without, /Drops by location: not available\./);
  assert.match(without, /\| Events stored, by the counters of the instances \| not available \|/);
});

// AC-OPS-08: the report says when NGINX does not hide /metrics.
test('the report says whether NGINX hides /metrics', () => {
  const exposed = reportOf(eventsOf(1000));
  exposed.metrics.hiddenByNginx = false;
  const text = markdown(exposed);
  assert.match(text, /NGINX \*\*does not answer 404 to it\*\*/);
  assert.doesNotMatch(text, /NGINX answers 404/);
});

// AC-LOD-05: each location is compared with its own drops.
test('the drops of each location are compared', () => {
  const read = (drops) => JSON.parse(comparison(reportOf(eventsOf(990, { counters: counters(drops) }))));
  const { markdown: text } = compare(read({ buffer: 1, stream: 2, consumer: 3 }), read({ buffer: 4, stream: 8, consumer: 15 }));
  assert.match(text, /\| Drops in the buffer \| 1 \| 4 \|/);
  assert.match(text, /\| Drops at the stream \| 2 \| 8 \|/);
  assert.match(text, /\| Drops by the consumer \| 3 \| 15 \|/);
});

// AC-LOD-05: the new numbers are compared when both reports have them.
test('the events are compared between runs that have them', () => {
  const read = (drops) => JSON.parse(comparison(reportOf(eventsOf(990, { counters: counters(drops) }))));
  const after = read({ buffer: 20, stream: 0, consumer: 0 });
  assert.match(compare(read({ buffer: 10, stream: 0, consumer: 0 }), after).markdown, /\| Drops in the buffer \| 10 \| 20 \| \+100\.0% \|/);
  const old = read({ buffer: 10, stream: 0, consumer: 0 });
  delete old.scenarios.realistic.events;
  assert.match(compare(old, after).markdown, /\| Drops in the buffer \| not available \| 20 \| not available \|/);
});
