import assert from 'node:assert/strict';
import { test } from 'node:test';

import { delta, parse, quantile, restarted, sum } from './metrics.js';
import { instance, serverLatencyMs } from './summary.js';

const scrape = ({ start = 100, requests = 10, pool = 3, fast = 5, slow = 10, cpu = 1.5 } = {}) => `
# HELP http_requests_total Requests handled by the public server.
# TYPE http_requests_total counter
http_requests_total{code="302",method="GET",route="/{key}"} ${requests}
http_requests_total{code="200",method="GET",route="/healthz"} 7
http_request_duration_seconds_bucket{method="GET",route="/{key}",le="0.001"} ${fast}
http_request_duration_seconds_bucket{method="GET",route="/{key}",le="0.01"} ${slow}
http_request_duration_seconds_bucket{method="GET",route="/{key}",le="+Inf"} ${slow}
process_cpu_seconds_total ${cpu}
process_start_time_seconds ${start}
db_pool_max_connections{pool="redirect"} 10
db_pool_in_use_connections{pool="redirect"} ${pool}
db_pool_acquires_total{pool="redirect"} ${requests}
db_pool_waited_acquires_total{pool="redirect"} 2
db_pool_canceled_acquires_total{pool="redirect"} 0
db_pool_acquire_wait_seconds_total{pool="redirect"} 0.5
`;

test('a sample is found by its name and labels', () => {
  const samples = parse(scrape());
  assert.equal(sum(samples, 'http_requests_total'), 17);
  assert.equal(sum(samples, 'http_requests_total', { route: '/{key}' }), 10);
  assert.equal(sum(samples, 'http_requests'), 0);
});

test('a difference covers only what grew, and only counters', () => {
  const grown = delta(parse(scrape()), parse(scrape({ requests: 25, cpu: 4 })));
  assert.equal(sum(grown, 'http_requests_total', { route: '/{key}' }), 15);
  assert.equal(sum(grown, 'process_cpu_seconds_total'), 2.5);
  assert.equal(grown.has('process_start_time_seconds'), false);
  assert.equal(grown.has('db_pool_in_use_connections{pool="redirect"}'), false);
});

test('a restart is detected by the start time or a counter going backwards', () => {
  const first = parse(scrape());
  assert.equal(restarted(first, parse(scrape({ requests: 11 }))), false);
  // A new process that already served more than the old one.
  assert.equal(restarted(first, parse(scrape({ start: 200, requests: 999 }))), true);
  assert.equal(restarted(first, parse(scrape({ requests: 9 }))), true);
  assert.equal(restarted(first, parse('process_start_time_seconds 100')), true);
});

test('an instance that restarted or cannot be read is reported, not summed', () => {
  assert.match(instance('app-1', scrape(), scrape({ start: 200 }), []).problem, /app-1 restarted/);
  assert.match(instance('app-1', scrape(), null, []).problem, /could not be read after/);
  assert.match(instance('app-2', null, scrape(), []).problem, /could not be read before/);
});

test('the numbers of an instance are differences, with the pool usage sampled', () => {
  const got = instance('app-1', scrape(), scrape({ requests: 110, cpu: 11.5, fast: 55, slow: 110 }), [scrape({ pool: 4 }), scrape({ pool: 10 })]);
  assert.equal(got.requests, 100);
  assert.deepEqual(got.byCode, { 302: 100 });
  assert.equal(got.cpuSeconds, 10);
  assert.deepEqual(got.pools.redirect, { max: 10, inUseMean: 7, inUsePeak: 10, samples: 2, acquires: 100, waited: 0, givenUp: 0, waitSeconds: 0 });
  // 50 of the 100 new observations are below 1 ms, the rest between 1 and 10.
  const latency = serverLatencyMs([got]);
  assert.equal(latency.p50, 1);
  assert.ok(Math.abs(latency.p99 - 9.82) < 1e-9);
});

test('a quantile of an empty histogram is not available', () => {
  assert.equal(quantile(0.5, new Map(), 'http_request_duration_seconds'), null);
});
