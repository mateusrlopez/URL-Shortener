import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import { checks, columns, scenarios, table } from './catalogue.js';
import { accounting, attempts, cacheWindow, duration, limitPerInstance, limitShared, lossBound, render, Results, settle, visitsLost } from './judge.js';

const architecture = readFileSync(new URL('../../../docs/architecture.md', import.meta.url), 'utf8');

test('the table is that of docs/architecture.md, "Failure behavior"', () => {
  const section = architecture.split('## Failure behavior')[1].split('\n## ')[0];
  const rows = section.split('\n').filter((line) => line.startsWith('| ') && !/^\| (Failure|---)/.test(line));
  const read = rows.map((line) => line.slice(2, -2).split(' | '));
  assert.deepEqual(Object.fromEntries(read.map(([failure, ...cells]) => [failure, cells])), table);
});

test('every cell and every criterion of the slice has a check', () => {
  const tags = new Set(checks.flatMap((c) => c.tags));
  for (const failure of Object.keys(table)) for (const column of columns) assert.ok(tags.has(`${failure} / ${column}`), `${failure} / ${column}`);
  for (let n = 1; n <= 6; n++) assert.ok(tags.has(`AC-OPS-0${n}`), `AC-OPS-0${n}`);
  assert.equal(new Set(checks.map((c) => c.id)).size, checks.length);
  for (const check of checks) assert.ok(scenarios.includes(check.scenario), check.id);
});

const two = [
  { scenario: 'a', id: 'one', tags: ['Mailpit / Redirect'], title: 'one' },
  { scenario: 'a', id: 'other', tags: ['Mailpit / Redirect'], title: 'other' },
];

test('a check that did not run fails its cell and the run', () => {
  const results = new Results(two);
  assert.equal(results.cell('Mailpit / Redirect'), 'not run');
  results.record('one', true);
  assert.equal(results.cell('Mailpit / Redirect'), 'FAILED');
  assert.equal(results.exitCode(), 1);
  assert.deepEqual(results.missing().map((c) => c.id), ['other']);
  results.record('other', true);
  assert.equal(results.cell('Mailpit / Redirect'), 'confirmed');
  assert.equal(results.exitCode(), 0);
  assert.match(render(results), /\| Mailpit \| confirmed: Normal \| not run: Normal \|/);
});

test('a failure stays, only true passes, and a broken run is not a failed one', () => {
  const results = new Results(two);
  results.record('one', false, 'first');
  results.record('one', true, 'second');
  results.record('other', 1);
  assert.equal(results.passed('one'), false);
  assert.equal(results.passed('other'), false);
  assert.equal(results.found.get('one').detail, 'first');
  results.broken = true;
  assert.equal(results.exitCode(), 2);
  assert.throws(() => results.record('none', true), /no check/);
});

const window = (samples) => cacheWindow({ filledSent: 0, filledAnswered: 10, downAt: 500, lifetimeMs: 5000, marginMs: 300, samples });
const at = (sentAt, status) => ({ sentAt, status });

test('AC-OPS-03: a cached link redirects before 5 s and gets 503 after', () => {
  assert.equal(window([at(1000, 302), at(4600, 302), at(5100, 503), at(6000, 503)]).passed, true);
  // Served too little, too long, never from the cache, never after, or with another status.
  assert.equal(window([at(1000, 302), at(4000, 503), at(6000, 503)]).passed, false);
  assert.equal(window([at(1000, 302), at(5500, 302), at(6000, 503)]).passed, false);
  assert.equal(window([at(400, 302), at(6000, 503)]).passed, false);
  assert.equal(window([at(1000, 302)]).passed, false);
  assert.equal(window([at(1000, 302), at(5000, 500), at(6000, 503)]).passed, false);
});

const counted = (...pairs) => pairs.map(([accepted, refused], i) => ({ instance: `app-${i + 1}`, accepted, refused }));

test('AC-OPS-05, AC-LIM-01, AC-LIM-02: each instance accepts the limit, not less and not more', () => {
  assert.equal(limitPerInstance(5, counted([5, 3], [5, 3])).passed, true);
  // Absent, shared, or one instance that never refused.
  assert.equal(limitPerInstance(5, counted([8, 0], [8, 0])).passed, false);
  assert.equal(limitPerInstance(5, counted([3, 5], [2, 6])).passed, false);
  assert.equal(limitPerInstance(5, counted([5, 3], [5, 0])).passed, false);
  // What an instance had accepted before counts.
  assert.equal(limitPerInstance(20, counted([20, 3], [18, 5]), [0, 2]).passed, true);
  assert.equal(limitPerInstance(20, counted([20, 3], [20, 3]), [0, 2]).passed, false);
});

test('AC-LIM-04: instances that share the counter accept the limit between them', () => {
  assert.equal(limitShared(5, counted([3, 5], [2, 6])).passed, true);
  assert.equal(limitShared(5, counted([5, 3], [5, 3])).passed, false);
  assert.equal(limitShared(5, counted([5, 3], [0, 0])).passed, false);
});

test('AC-OPS-06: what the NGINX log says about the attempts of a request', () => {
  assert.deepEqual(attempts('0.000'), { sent: 1, secondPass: false });
  assert.deepEqual(attempts('-, 0.001'), { sent: 1, secondPass: false });
  assert.deepEqual(attempts('0.000, 0.000 : 0.001'), { sent: 3, secondPass: true });
  assert.deepEqual(attempts('- : 0.000'), { sent: 1, secondPass: true });
});

test('AC-EVT-06: every redirect is stored or counted as dropped', () => {
  assert.equal(accounting({ sent: 200, stored: 0, dropped: 200 }).passed, true);
  assert.equal(accounting({ sent: 200, stored: 0, dropped: 199 }).passed, false);
  assert.equal(accounting({ sent: 200, stored: 1, dropped: 200 }).passed, false);
});

test('AC-OPS-06: what a killed instance may have held', () => {
  assert.equal(lossBound(100, 2, 100, 300), 20);
});

test('durations are read as the settings write them', () => {
  assert.equal(duration('100ms'), 100);
  assert.equal(duration('30s'), 30_000);
  assert.equal(duration('1h30m'), 5_400_000);
  assert.throws(() => duration('30'), /not a duration/);
});

// A clock that only sleeping moves, and a count that changes with it.
function timed(counts) {
  let t = 0;
  return {
    now: () => t,
    sleep: (ms) => ((t += ms), Promise.resolve()),
    read: () => Promise.resolve(counts(t)),
    stableMs: 1000,
    limitMs: 10_000,
  };
}

test('AC-EVT-06: an event that arrives late is waited for', async () => {
  const found = await settle({ ...timed((t) => ({ count: t < 600 ? 8 : 10, waiting: 0 })), done: (f) => f.count === 10 });
  assert.equal(found.count, 10);
});

test('AC-EVT-06: a real loss is taken once the count stays the same', async () => {
  const clock = timed((t) => ({ count: t < 600 ? 7 : 8, waiting: 0 }));
  const found = await settle({ ...clock, done: (f) => f.count === 10 });
  assert.deepEqual([found.count, found.settled], [8, true]);
  assert.ok(clock.now() >= 1600);
  // Not while something is on the way, and never past the limit.
  const stuck = await settle({ ...timed(() => ({ count: 8, waiting: 2 })), done: () => false });
  assert.equal(stuck.settled, false);
});

test('AC-OPS-06: a visit sent again is one visit, and hides no loss', () => {
  const rows = [{ mark: 'a', events: 1 }, { mark: 'b', events: 2 }];
  assert.deepEqual(visitsLost(['a', 'b'], rows), { lost: 0, extra: 1 });
  // As many events as visits, and one visit with none.
  assert.deepEqual(visitsLost(['a', 'b', 'c'], [...rows]), { lost: 1, extra: 1 });
});
