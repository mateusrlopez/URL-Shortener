// Asks for links spread over the whole seed, to tell a running and seeded
// environment from one that is not, before anything is measured.

import http from 'k6/http';

import { destination, key, linkCount } from '../lib/links.js';
import { failureKind } from '../lib/outcome.js';

export const options = { vus: 1, iterations: 1 };

export default function () {}

export function setup() {
  const found = {};
  const step = 997;
  const sample = [linkCount - 1];
  for (let i = 0; i < linkCount; i += step) sample.push(i);
  for (const i of sample) {
    const response = http.get(`http://nginx/${key(i)}`, {
      headers: { Host: 's.localhost' },
      redirects: 0,
      timeout: '5s',
    });
    const kind = failureKind(response.status, response.error_code, response.headers.Location, destination(i)) || 'ok';
    found[kind] = (found[kind] || 0) + 1;
  }
  return found;
}

export function handleSummary(data) {
  return { '/out/summary.json': JSON.stringify(data.setup_data) };
}
