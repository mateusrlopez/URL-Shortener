// What the variables of `make load` ask for, and why a run with them is not a
// baseline.

import { linkCount } from './links.js';
import { scenarios } from './pick.js';

export const defaults = { rate: 5000, warmupSeconds: 30, durationSeconds: 300, virtualUsers: 500 };

const variables = { RATE: 'rate', WARMUP: 'warmupSeconds', DURATION: 'durationSeconds', VUS: 'virtualUsers' };

export function options(env) {
  const parameters = { ...defaults };
  for (const [variable, field] of Object.entries(variables)) {
    if (!env[variable]) continue;
    if (!/^[1-9][0-9]*$/.test(env[variable])) throw new Error(`${variable} must be a positive integer`);
    parameters[field] = Number(env[variable]);
  }
  const chosen = env.SCENARIOS ? env.SCENARIOS.split(',') : scenarios;
  for (const name of chosen) {
    if (!scenarios.includes(name)) throw new Error(`SCENARIOS takes ${scenarios.join(', ')}, separated by commas`);
  }
  // Always in the same order, and each one once.
  const selected = scenarios.filter((name) => chosen.includes(name));
  return { parameters: { ...parameters, links: linkCount }, scenarios: selected };
}

export function notBaseline({ parameters, scenarios: selected }, { dirty, pluggedIn }) {
  const reasons = [];
  if (selected.length !== scenarios.length) reasons.push('not every scenario ran');
  for (const [variable, field] of Object.entries(variables)) {
    if (parameters[field] !== defaults[field]) reasons.push(`${variable}=${parameters[field]} instead of ${defaults[field]}`);
  }
  if (dirty) reasons.push('the tree had uncommitted changes');
  if (pluggedIn !== true) reasons.push('the machine was not known to be plugged in');
  return reasons;
}
