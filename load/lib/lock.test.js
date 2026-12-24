import assert from 'node:assert/strict';
import { existsSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';

import { acquire, lockFile } from './lock.js';

test('one run holds a project until it releases it', (t) => {
  const folder = mkdtempSync(path.join(os.tmpdir(), 'load-lock-'));
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  const file = lockFile('project', folder);
  const release = acquire(file);
  assert.throws(() => acquire(file), new RegExp(`process ${process.pid} is running.*rm ${file}`));
  // Another project is not held.
  acquire(lockFile('other', folder))();
  release();
  assert.equal(existsSync(file), false);
  acquire(file)();
});

test('a lock left by a killed run says how to remove it', (t) => {
  const folder = mkdtempSync(path.join(os.tmpdir(), 'load-lock-'));
  t.after(() => rmSync(folder, { recursive: true, force: true }));
  const file = lockFile('project', folder);
  // Above the largest process ID of Linux.
  writeFileSync(file, '5000000\n');
  assert.throws(() => acquire(file), /its process is gone.*rm /);
  assert.equal(existsSync(file), true);
});
