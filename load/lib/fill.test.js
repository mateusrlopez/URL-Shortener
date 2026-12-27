import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { chmodSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

import {
  chunks, dayScript, defaults, eventsDay, fill, insertSql, requireDataVolume, restore, restoreScript, save, saveScript,
  sizes, timing, today,
} from './fill.js';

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

test('the insert draws the links of a full run, in the order of time', () => {
  const sql = insertSql({ from: 0, to: 30, rows: 30, startMicros: 1_798_000_000_000_000, stepMicros: 200 });
  assert.ok(sql.includes('WHEN g < 10 THEN (least(100000, floor(exp(random() * ln(100001))))::bigint - 1) * 61803 % 100000'));
  assert.ok(sql.includes('ELSE (g - 20) % 100000'));
  assert.ok(sql.includes('ORDER BY drawn.g\n  RETURNING'));
  assert.ok(sql.includes("'', 'Grafana k6/2.4.0', "));
  assert.ok(sql.includes('total = t.total + excluded.total,'));
  assert.ok(sql.includes('last_visit_at = greatest(t.last_visit_at, excluded.last_visit_at)'));
});

test('AC-LOD-01: the last rows are stored after the vacuum, and are not vacuumed again', () => {
  assert.equal(defaults.backlog, 450_000);
  const done = [];
  const query = (sql) => {
    const insert = /generate_series\((\d+)::bigint, (\d+)::bigint\)/.exec(sql);
    done.push(insert ? `insert ${insert[1]}-${insert[2]}` : sql);
    if (sql.startsWith('SELECT count(*) FROM links')) return '100000';
    if (sql.startsWith('SELECT EXISTS')) return 'f';
    return '30';
  };
  fill({ query, say: () => {} }, { rows: 30, backlog: 10 }, Date.parse('2026-12-26T12:00:00Z'));
  const from = done.indexOf('insert 0-19');
  assert.deepEqual(done.slice(from, from + 4), ['insert 0-19', 'VACUUM (ANALYZE) access_events', 'insert 20-29', 'ANALYZE access_events']);
  assert.ok(!done.slice(from + 2).includes('VACUUM (ANALYZE) access_events'));
});

test('a volume that down --volumes would leave is not touched', () => {
  const labelled = { 'com.docker.compose.project': 'p' };
  assert.doesNotThrow(() => requireDataVolume('p_postgres-data', labelled));
  assert.throws(() => requireDataVolume('p_postgres-data', null), /make up/);
  assert.throws(() => requireDataVolume('p_postgres-data', {}), /docker volume rm p_postgres-data/);
  for (const labels of [null, {}]) {
    const done = [];
    const io = { volume: 'v', labels: () => labels, down: () => done.push('down'), run: () => done.push('run'),
      createSaved: () => done.push('create'), query: () => done.push('query') };
    assert.throws(() => save(io));
    assert.throws(() => restore(io, 0));
    assert.deepEqual(done, []);
  }
});

test('the day of a copy is that of its events, and they are of one day', () => {
  assert.equal(eventsDay('2026-12-26|2026-12-26'), '2026-12-26');
  assert.throws(() => eventsDay('|'), /no events/);
  assert.throws(() => eventsDay('2026-12-26|2026-12-27'), /not of one day/);
});

test('a copy of another day, or none, is not restored', () => {
  const restored = (day) => {
    const done = [];
    const io = { volume: 'v', labels: () => ({ 'com.docker.compose.project': 'p' }), down: () => {},
      run: (script) => (script === dayScript() ? day : done.push(script)) };
    restore(io, Date.parse('2026-12-26T12:00:00Z'));
    return done;
  };
  assert.deepEqual(restored('2026-12-26\n'), [restoreScript()]);
  assert.throws(() => restored('2026-12-25\n'), /fill again/);
  assert.throws(() => restored(''), /no whole copy/);
});

// The scripts run as in the container, on folders in place of the volumes.
function volumes(t) {
  const root = mkdtempSync(path.join(os.tmpdir(), 'fill-'));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const data = path.join(root, 'data');
  const saved = path.join(root, 'saved');
  mkdirSync(path.join(data, '18', 'docker'), { recursive: true });
  mkdirSync(saved);
  const sh = (script) => execFileSync('sh', ['-c', script], { encoding: 'utf8', stdio: 'pipe' });
  return { data, saved, sh, day: path.join(saved, 'fill-day'), version: path.join(data, '18', 'docker', 'PG_VERSION') };
}

test('with no database, the earlier copy is kept', (t) => {
  const { data, saved, sh, day } = volumes(t);
  writeFileSync(day, '2026-12-25\n');
  writeFileSync(path.join(saved, 'earlier'), 'x');
  assert.throws(() => sh(saveScript('2026-12-26', data, saved)), /no database/);
  assert.equal(readFileSync(day, 'utf8'), '2026-12-25\n');
  assert.ok(existsSync(path.join(saved, 'earlier')));
});

test('a saved database comes back, without the day file', (t) => {
  const { data, saved, sh, day, version } = volumes(t);
  writeFileSync(version, '18\n');
  sh(saveScript('2026-12-26', data, saved));
  assert.equal(sh(dayScript(saved)), '2026-12-26\n');
  writeFileSync(version, 'changed\n');
  sh(restoreScript(data, saved));
  assert.equal(readFileSync(version, 'utf8'), '18\n');
  assert.ok(!existsSync(path.join(data, 'fill-day')));
  assert.ok(existsSync(day));
});

test('a copy that fails halfway has no day', { skip: process.getuid() === 0 && 'root reads everything' }, (t) => {
  const { data, saved, sh, day, version } = volumes(t);
  writeFileSync(version, '18\n');
  writeFileSync(day, '2026-12-25\n');
  const unreadable = path.join(data, 'unreadable');
  writeFileSync(unreadable, 'x');
  chmodSync(unreadable, 0);
  assert.throws(() => sh(saveScript('2026-12-26', data, saved)));
  assert.ok(!existsSync(day));
  assert.equal(sh(dayScript(saved)), '');
});
