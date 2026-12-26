import assert from 'node:assert/strict';
import { test } from 'node:test';

import { chunks, defaults, insertSql, sizes, timing, today } from './fill.js';

// The short procedure of AC-LOD-01 and AC-LOD-02.

test('AC-LOD-01: the defaults are the events of a full run, and can be replaced', () => {
  assert.deepEqual(sizes({}), defaults);
  assert.equal(defaults.rows, 3 * 330 * 5000);
  assert.deepEqual(sizes({ ROWS: '1000', BACKLOG: '100' }), { rows: 1000, backlog: 100 });
  assert.throws(() => sizes({ ROWS: '0' }), /positive integer/);
  assert.throws(() => sizes({ ROWS: '100', BACKLOG: '100' }), /below ROWS/);
});

test('the chunks cover the rows once', () => {
  assert.deepEqual(chunks(0, 5, 2), [[0, 2], [2, 4], [4, 5]]);
  assert.deepEqual(chunks(4, 5, 2), [[4, 5]]);
});

test('AC-LOD-02: every event is of today and in the past', () => {
  const noon = Date.parse('2026-12-26T12:00:00Z');
  const full = timing(noon, 4_950_000);
  assert.equal(full.stepMicros, 200);
  assert.equal(full.startMicros + (4_950_000 - 1) * full.stepMicros, (noon - 1000) * 1000);
  // Just after midnight the events are closer together.
  const early = Date.parse('2026-12-26T00:01:01Z');
  const packed = timing(early, 4_950_000);
  assert.ok(packed.stepMicros < 200);
  assert.ok(packed.startMicros >= Date.parse('2026-12-26T00:00:00Z') * 1000);
  assert.throws(() => timing(Date.parse('2026-12-26T00:00:00Z'), 10), /midnight/);
  assert.throws(() => timing(Date.parse('2026-12-26T00:00:02Z'), 4_950_000), /midnight/);
});

test('the insert adds to the totals what it stores', () => {
  const sql = insertSql({ from: 0, to: 10, rows: 30, startMicros: 1_798_000_000_000_000, stepMicros: 200 });
  assert.match(sql, /RETURNING link_id, occurred_at\n\)\nINSERT INTO link_totals/);
  assert.match(sql, /generate_series\(0::bigint, 9::bigint\)/);
  assert.match(sql, /WHEN g < 20 THEN 0/);
  assert.match(sql, /substr\(destination, 26\)/);
  assert.throws(() => insertSql({ from: '0', to: 10, rows: 30, startMicros: 0, stepMicros: 1 }), /not an integer/);
});

test('the day of a saved state is that of UTC', () => {
  assert.equal(today(Date.parse('2026-12-26T23:59:59Z')), '2026-12-26');
});
