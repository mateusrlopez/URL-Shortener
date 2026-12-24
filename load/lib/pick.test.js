import assert from 'node:assert/strict';
import { test } from 'node:test';

import { linkCount } from './links.js';
import { linkOfRank, picker, uniform, zipf } from './pick.js';

const harmonic = new Float64Array(linkCount + 1);
for (let r = 1; r <= linkCount; r++) harmonic[r] = harmonic[r - 1] + 1 / r;
const total = harmonic[linkCount];

test('every boundary between two ranks is where Zipf 1.0 puts it', () => {
  const rank = zipf();
  // Beyond the ranks summed one by one, the approximation is this close.
  const margin = 1e-8;
  for (let r = 1; r <= linkCount; r++) {
    assert.equal(rank(harmonic[r - 1] / total + margin), r);
    assert.equal(rank(harmonic[r] / total - margin), r);
  }
  assert.equal(rank(0), 1);
  assert.equal(rank(1 - 1e-12), linkCount);
});

test('the requests of a run follow Zipf 1.0', () => {
  const rank = zipf();
  const draws = 1_500_000;
  const bounds = [1, 2, 3, 10, 100, 1000, 1001, 2000, 10000, 50000, linkCount];
  const counted = new Array(bounds.length).fill(0);
  for (let n = 0; n < draws; n++) {
    const r = rank(uniform(n));
    counted[bounds.findIndex((bound) => r <= bound)]++;
  }
  let low = 0;
  for (const [i, bound] of bounds.entries()) {
    const expected = (draws * (harmonic[bound] - harmonic[low])) / total;
    const deviation = Math.sqrt(expected);
    assert.ok(Math.abs(counted[i] - expected) < 4 * deviation, `ranks ${low + 1}..${bound}: ${counted[i]}, expected ${Math.round(expected)}`);
    low = bound;
  }
});

test('the choice depends only on the number of the request', () => {
  const first = picker('realistic');
  const second = picker('realistic');
  for (let n = 0; n < 1000; n++) assert.equal(first(n), second(n));
  assert.deepEqual([0, 1, 2].map(first), [0, 1, 2].map(second));
});

test('popular ranks are spread, and each link has one rank', () => {
  const links = new Set();
  for (let r = 1; r <= linkCount; r++) links.add(linkOfRank(r));
  assert.equal(links.size, linkCount);
  assert.ok(Math.abs(linkOfRank(2) - linkOfRank(1)) > 1000);
});

test('no repetition walks every link before any comes again', () => {
  const next = picker('norepeat');
  // A warm-up of 150,000 requests, and the measured run goes on from there.
  const last = new Map();
  for (let n = 0; n < 450_000; n++) {
    const link = next(n);
    if (last.has(link)) assert.equal(n - last.get(link), linkCount);
    last.set(link, n);
  }
  assert.equal(last.size, linkCount);
});

test('a single link is always the same', () => {
  const next = picker('single');
  assert.deepEqual([0, 7, 123456].map(next), [0, 0, 0]);
  assert.throws(() => picker('other'));
});
