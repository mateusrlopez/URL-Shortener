import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

import { destination, key, linkCount } from './links.js';

const seed = (file) => readFileSync(new URL(`../../server/cmd/seed/${file}`, import.meta.url), 'utf8');

// AC-LOD-04, AC-LOD-05: the scenarios ask for the links the seed created.
test('keys match the fixed values of the test of the seed', () => {
  const [, fixed] = /range map\[int\]string\{([^}]*)\}/.exec(seed('main_test.go'));
  const values = [...fixed.matchAll(/([0-9_]+): "(\w+)"/g)];
  assert.equal(values.length, 3);
  for (const [, i, want] of values) assert.equal(key(Number(i.replaceAll('_', ''))), want);
  assert.equal(destination(42), 'https://example.com/seed/42');
});

test('the constants are the ones of the seed', () => {
  const source = seed('main.go');
  assert.match(source, /linkCount = 100_000\n/);
  assert.match(source, /multiplier = 69_000_000_001\n/);
  assert.equal(linkCount, 100000);
  assert.equal(new Set(Array.from({ length: linkCount }, (_, i) => key(i))).size, linkCount);
});
