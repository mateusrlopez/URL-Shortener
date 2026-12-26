// The comparison of two runs, from the small files they left. It says when the
// runs cannot be compared, and why, before any number.

import { titles } from './report.js';
import { protectionTotals } from './summary.js';

const na = 'not available';

// The baseline of slice 11 was measured before latency stopped counting the
// time to connect twice.
const oldLatency = 'b9a940e';

// reasons why the numbers of after cannot be set against those of before.
export function incomparable(before, after) {
  const reasons = [];
  const differs = (what, a, b) => {
    if (a !== b) reasons.push(`${what} differs: ${a} before, ${b} after`);
  };
  differs('CPU', before.machine.cpu, after.machine.cpu);
  differs('number of cores', before.machine.cores, after.machine.cores);
  differs('number of threads', before.machine.threads, after.machine.threads);
  differs('memory in GiB', Math.round(before.machine.memoryGiB), Math.round(after.machine.memoryGiB));
  for (const name of ['rate', 'warmupSeconds', 'durationSeconds', 'virtualUsers', 'links', 'k6']) {
    differs(name, before.parameters[name], after.parameters[name]);
  }
  for (const [which, run] of [['before', before], ['after', after]]) {
    if (run.invalid.length) reasons.push(`the run ${which} is invalid: ${run.invalid.join('; ')}`);
    else if (!run.baseline) reasons.push(`the run ${which} is not a full run on a clean tree, plugged in: ${run.notBaseline.join('; ')}`);
  }
  return reasons;
}

// notes are differences that do not stop a comparison but belong next to it.
function notes(before, after) {
  const out = [];
  for (const name of ['kernel', 'governor', 'platformProfile']) {
    if (before.machine[name] !== after.machine[name]) {
      out.push(`${name} differs: ${before.machine[name]} before, ${after.machine[name]} after.`);
    }
  }
  if (before.commit.sha.startsWith(oldLatency)) {
    out.push(
      `The latency of the run before (${oldLatency}) comes from an older formula, which counted the time to connect twice for the requests that opened a connection, about 0.13% of them. Its high percentiles may be slightly higher than the current formula would give.`,
    );
  }
  return out;
}

// total adds a number of the redirect pool over both instances, or is null.
function pool(scenario, name) {
  const values = scenario.instances.map((i) => i.pools?.redirect?.[name]);
  return values.length && values.every((v) => v !== undefined) ? values.reduce((a, b) => a + b, 0) : null;
}

function cpu(scenario, services) {
  const values = services.map((name) => scenario.cpuSeconds[name]);
  return values.every((v) => v !== null && v !== undefined) ? values.reduce((a, b) => a + b, 0) : null;
}

const count = (n) => Math.round(n).toLocaleString('en-US');
const fixed = (digits) => (n) => n.toFixed(digits);

// Numbers of the events, which reports older than them do not have.
const drops = (location) => (s) => s.events?.counters.drops?.[location];
const protection = (name) => (s) => protectionTotals(s.instances)[name];

const metrics = [
  ['Redirects/s', (s) => s.redirectsPerSecond, fixed(1)],
  ['p50 ms', (s) => s.latencyMs.p50, fixed(2)],
  ['p95 ms', (s) => s.latencyMs.p95, fixed(2)],
  ['p99 ms', (s) => s.latencyMs.p99, fixed(2)],
  ['Failed', (s) => s.failed, count],
  ['Not started', (s) => s.notStarted, count],
  ['Redirect pool acquisitions, both instances', (s) => pool(s, 'acquires'), count],
  ['Redirect pool waits, both instances', (s) => pool(s, 'waited'), count],
  ['Redirect pool time waited s, both instances', (s) => pool(s, 'waitSeconds'), fixed(1)],
  ['CPU s of PostgreSQL', (s) => cpu(s, ['postgres']), fixed(1)],
  ['CPU s of redis-cache', (s) => cpu(s, ['redis-cache']), fixed(1)],
  ['CPU s of Go, both instances', (s) => cpu(s, ['app-1', 'app-2']), fixed(1)],
  ['Cache hit rate, hits of all lookups', (s) => s.cacheHitRate, (n) => `${(100 * n).toFixed(3)}%`],
  ['302 without a stored event', (s) => s.events?.share, (n) => `${(100 * n).toFixed(3)}%`],
  ['Drops in the buffer', drops('buffer'), count],
  ['Drops at the stream', drops('stream'), count],
  ['Drops by the consumer', drops('consumer'), count],
  ['Duplicate deliveries', (s) => s.events?.counters.duplicates, count],
  ['Most events pending', (s) => s.events?.peakPending, count],
  ['Drain s', (s) => s.events?.drain.seconds, fixed(1)],
  ['Circuit breaker openings', protection('opened'), count],
  ['Reads refused by the limit', protection('readsRefused'), count],
];

// relative is the change from x to y, which has no percentage from zero.
function relative(x, y) {
  if (x === y) return '+0.0%';
  return x === 0 ? na : `${y > x ? '+' : ''}${((100 * (y - x)) / x).toFixed(1)}%`;
}

export function compare(before, after) {
  const reasons = incomparable(before, after);
  const out = [
    `Comparison of \`${before.commit.sha.slice(0, 7)}\` (${before.date}, before) with \`${after.commit.sha.slice(0, 7)}\` (${after.date}, after).`,
    '',
  ];
  if (reasons.length) out.push(`**NOT COMPARABLE:** ${reasons.join('; ')}.`, '');
  for (const note of notes(before, after)) out.push(`Note: ${note}`, '');
  for (const name of Object.keys(titles)) {
    const [a, b] = [before.scenarios[name], after.scenarios[name]];
    if (!a && !b) continue;
    out.push(`### ${titles[name]}`, '');
    if (!a || !b) {
      out.push(`Only the run ${a ? 'before' : 'after'} has this scenario.`, '');
      continue;
    }
    out.push('| Measure | Before | After | Change |', '| --- | --- | --- | --- |');
    for (const [label, read, format] of metrics) {
      const [x, y] = [read(a), read(b)];
      const known = (v) => v !== null && v !== undefined;
      const change = known(x) && known(y) ? relative(x, y) : na;
      out.push(`| ${label} | ${known(x) ? format(x) : na} | ${known(y) ? format(y) : na} | ${change} |`);
    }
    out.push('');
  }
  return { comparable: reasons.length === 0, markdown: `${out.join('\n').trimEnd()}\n` };
}
