// Compares two runs by their JSON files, see load/README.md.
//
// Exit codes: 0; 1 when the runs cannot be compared, and the output says why;
// 2 when a file cannot be read.

import { readFileSync } from 'node:fs';

import { compare } from './lib/compare.js';

const paths = process.argv.slice(2);
if (paths.length !== 2) {
  console.error('usage: node load/compare.js <before.json> <after.json>');
  process.exit(2);
}
try {
  const [before, after] = paths.map((file) => JSON.parse(readFileSync(file, 'utf8')));
  const { comparable, markdown } = compare(before, after);
  process.stdout.write(markdown);
  process.exitCode = comparable ? 0 : 1;
} catch (error) {
  console.error(`compare: ${error.message}`);
  process.exitCode = 2;
}
