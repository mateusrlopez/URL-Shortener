// One run of a project at a time: two would share the k6 container and measure
// each other.

import { readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';

export const lockFile = (project, folder = '/tmp') => path.join(folder, `load-${project}.lock`);

function alive(pid) {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return error.code === 'EPERM';
  }
}

// acquire creates the lock and returns the function that releases it. It never
// takes over a lock: the message says how to remove one that was left behind.
export function acquire(file) {
  try {
    writeFileSync(file, `${process.pid}\n`, { flag: 'wx' });
  } catch (error) {
    if (error.code !== 'EEXIST') throw error;
    const pid = Number(readFileSync(file, 'utf8'));
    const state = pid > 0 && alive(pid) ? `process ${pid} is running` : 'its process is gone';
    throw new Error(`another run holds the lock and ${state}. If no run is in progress, remove it with: rm ${file}`);
  }
  return () => rmSync(file, { force: true });
}
