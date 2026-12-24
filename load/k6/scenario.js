// One k6 run of one scenario: either its warm-up or its measured window, so
// that every number of the measured run covers exactly that window. load/run.js
// sets the variables and reads summary.json.

import http from 'k6/http';
import exec from 'k6/execution';
import { Counter, Trend } from 'k6/metrics';

import { destination, key } from '../lib/links.js';
import { failureKind, failureKinds } from '../lib/outcome.js';
import { picker } from '../lib/pick.js';

const rate = Number(__ENV.RATE);
const vus = Number(__ENV.VUS);
// Requests of the warm-up, so that the measured run continues its sequence.
const offset = Number(__ENV.OFFSET);
const link = picker(__ENV.SCENARIO);

const started = new Counter('started');
const redirected = new Counter('redirected');
const failures = Object.fromEntries(failureKinds.map((kind) => [kind, new Counter(`failed_${kind}`)]));
const latency = new Trend('latency', true);

export const options = {
  scenarios: {
    load: {
      executor: 'constant-arrival-rate',
      rate,
      timeUnit: '1s',
      duration: `${__ENV.DURATION}s`,
      // All created before the start: none is created during the run.
      preAllocatedVUs: vus,
      maxVUs: vus,
      // Longer than the timeout, so that every started request is counted.
      gracefulStop: '10s',
    },
  },
  discardResponseBodies: true,
  // Without url and name: one series for each link would exhaust the memory.
  systemTags: ['scenario'],
  summaryTrendStats: ['med', 'p(95)', 'p(99)', 'max', 'count'],
};

const params = { headers: { Host: 's.localhost' }, redirects: 0, timeout: '5s' };

export default function () {
  const i = link(offset + exec.scenario.iterationInTest);
  started.add(1);
  const before = Date.now();
  const response = http.get(`http://nginx/${key(i)}`, params);
  const kind = failureKind(response.status, response.error_code, response.headers.Location, destination(i));
  if (kind === '') redirected.add(1);
  else failures[kind].add(1);
  // The timings are empty after a network error, so the clock stands in.
  const t = response.timings;
  // blocked already holds the time to connect.
  latency.add(response.status === 0 ? Date.now() - before : t.blocked + t.duration);
}

export function handleSummary(data) {
  return { '/out/summary.json': JSON.stringify(data) };
}
