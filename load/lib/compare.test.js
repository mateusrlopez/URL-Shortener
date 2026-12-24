import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';

import { compare, incomparable } from './compare.js';

const results = new URL('../results/', import.meta.url);
const name = readdirSync(results).find((file) => file.endsWith('b9a940e.json'));
const baseline = JSON.parse(readFileSync(new URL(name, results), 'utf8'));
const copy = () => structuredClone(baseline);

// AC-LOD-05: the committed baseline, which has no cache, can be compared with.
test('the committed baseline is compared with a later run', () => {
  const later = copy();
  later.commit.sha = 'abcdef0123';
  for (const s of Object.values(later.scenarios)) {
    s.cacheHitRate = 0.75;
    for (const i of s.instances) i.pools.redirect.acquires = 100;
  }
  const { comparable, markdown } = compare(baseline, later);
  assert.equal(comparable, true);
  assert.match(markdown, /older formula/);
  assert.match(markdown, /\| Cache hit rate, hits of all lookups \| not available \| 75\.000% \| not available \|/);
  assert.match(markdown, /\| Redirect pool acquisitions, both instances \| 1,499,798 \| 200 \| -100\.0% \|/);
  assert.match(markdown, /\| p99 ms \| 4\.91 \| 4\.91 \| \+0\.0% \|/);
  assert.match(markdown, /\| CPU s of Go, both instances \| 185\.9 \|/);
});

test('runs that cannot be compared are marked', () => {
  assert.deepEqual(incomparable(baseline, copy()), []);
  const changes = {
    CPU: (run) => (run.machine.cpu = 'another'),
    rate: (run) => (run.parameters.rate = 1000),
    durationSeconds: (run) => (run.parameters.durationSeconds = 20),
    invalid: (run) => run.invalid.push('app-1 restarted'),
    'not a full run': (run) => {
      run.baseline = false;
      run.notBaseline = ['the tree had uncommitted changes'];
    },
  };
  for (const [what, change] of Object.entries(changes)) {
    const later = copy();
    change(later);
    const { comparable, markdown } = compare(baseline, later);
    assert.equal(comparable, false, what);
    assert.match(markdown, new RegExp(`NOT COMPARABLE.*${what}`), what);
  }
});

test('an instance without a pool or a missing CPU reading is not zero', () => {
  const later = copy();
  later.scenarios.realistic.instances[1] = { name: 'app-2', problem: 'restarted' };
  later.scenarios.realistic.cpuSeconds.postgres = null;
  const { markdown } = compare(baseline, later);
  assert.match(markdown, /\| Redirect pool waits, both instances \| 7,463 \| not available \|/);
  assert.match(markdown, /\| CPU s of PostgreSQL \| 89\.8 \| not available \|/);
});
