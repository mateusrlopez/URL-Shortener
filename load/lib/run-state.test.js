import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import { defaults } from './options.js';
import { dirty, exitCode, powerReasons, reportName, serviceProblems } from './run-state.js';

test('only the reports of a run leave the tree clean', () => {
  assert.equal(dirty(''), false);
  assert.equal(dirty('?? load/results/2026-12-24-b9a940e.md\n?? load/results/2026-12-25T101112Z-0123abc.json\n'), false);
  for (const line of [
    ' M load/run.js',
    ' M load/results/2026-12-24-b9a940e.md',
    ' D load/results/2026-12-24-b9a940e.json',
    '?? load/results/notes.md',
    '?? server/new.go',
  ]) {
    assert.equal(dirty(`?? load/results/2026-12-24-b9a940e.md\n${line}\n`), true, line);
  }
});

test('two runs of a day write different reports, which leave the tree clean', () => {
  const first = reportName('2026-12-24T00:38:59Z', 'b9a940eb672532e9');
  assert.equal(first, '2026-12-24T003859Z-b9a940e');
  assert.notEqual(reportName('2026-12-24T01:00:00Z', 'b9a940eb672532e9'), first);
  assert.equal(dirty(`?? load/results/${first}.md\n`), false);
});

test('a service that stopped or restarted is a problem', () => {
  const up = { status: 'running', startedAt: 'a' };
  const problems = serviceProblems(
    ['nginx', 'postgres', 'redis-cache', 'app-1'],
    { nginx: up, postgres: up, 'redis-cache': up, 'app-1': up },
    { nginx: up, postgres: { status: 'running', startedAt: 'b' }, 'redis-cache': { status: 'exited', startedAt: 'a' } },
  );
  assert.deepEqual(problems, [
    'postgres restarted during the window',
    'redis-cache was not running after the window',
    'app-1 was not running after the window',
  ]);
});

test('power lost, or not known, after a window is reported', () => {
  assert.deepEqual(powerReasons({ one: true, two: true }), []);
  const reasons = powerReasons({ one: true, two: false, three: null });
  assert.equal(reasons.length, 2);
  assert.match(reasons[0], /plugged in after the window of two/);
});

test('the exit code says invalid before missed', () => {
  const missed = { realistic: { misses: ['p99'] } };
  assert.equal(exitCode({ invalid: [], scenarios: { realistic: { misses: [] } } }), 0);
  assert.equal(exitCode({ invalid: [], scenarios: { single: {} } }), 0);
  assert.equal(exitCode({ invalid: [], scenarios: missed }), 1);
  assert.equal(exitCode({ invalid: ['stopped'], scenarios: missed }), 3);
});

// AC-LOD-01: a baseline runs with the numbers of the requirements.
test('the defaults are the load of the requirements', () => {
  const text = readFileSync(new URL('../../docs/requirements.md', import.meta.url), 'utf8');
  const [, warmup, minutes] = /(\d+) s of warm-up and (\d+) min of measurement/.exec(text);
  const [, rate] = /sustains ([\d,]+) redirects\/s/.exec(text);
  assert.equal(defaults.warmupSeconds, Number(warmup));
  assert.equal(defaults.durationSeconds, 60 * Number(minutes));
  assert.equal(defaults.rate, Number(rate.replace(',', '')));
});
