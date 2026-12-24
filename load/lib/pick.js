// Which link each request asks for. Every choice depends only on the number of
// the request, so every run asks for the same links in the same order. It runs
// in k6 and in Node.

import { linkCount } from './links.js';

const gamma = 0.5772156649015329;
// Ranks whose cumulative weight is summed one by one. Beyond them the harmonic
// number is ln(r + 1/2) + gamma, off by less than 1/(24 r^2).
const exactRanks = 1000;
// Spreads the popular ranks over the table: links are stored in the order of
// their numbers, and ranks 1, 2, 3 on one page would flatter the database. It
// shares no factor with the number of links, so it is a permutation.
const spread = 61803;

// zipf returns a sampler of ranks 1 to n with weight 1/rank: it takes u in
// [0, 1) and returns a rank.
export function zipf(n = linkCount) {
  const head = Math.min(exactRanks, n);
  const cumulative = new Float64Array(head);
  let sum = 0;
  for (let r = 1; r <= head; r++) {
    sum += 1 / r;
    cumulative[r - 1] = sum;
  }
  const total = n > head ? Math.log(n + 0.5) + gamma : sum;

  return (u) => {
    const target = u * total;
    if (target < cumulative[head - 1] || n === head) {
      // The first rank whose cumulative weight exceeds target.
      let low = 0;
      let high = head - 1;
      while (low < high) {
        const middle = (low + high) >> 1;
        if (cumulative[middle] > target) high = middle;
        else low = middle + 1;
      }
      return low + 1;
    }
    const rank = Math.ceil(Math.exp(target - gamma) - 0.5);
    return Math.min(n, Math.max(head + 1, rank));
  };
}

// uniform turns the number of a request into a number in [0, 1) that looks
// random: the finalizer of MurmurHash3. It is the same on every run.
export function uniform(request) {
  let h = (request + 0x9e3779b9) | 0;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b);
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35);
  h ^= h >>> 16;
  return (h >>> 0) / 4294967296;
}

export function linkOfRank(rank) {
  return ((rank - 1) * spread) % linkCount;
}

export const scenarios = ['realistic', 'single', 'norepeat'];

// picker returns, for a scenario, the link of request number n, counted from
// the first request of the warm-up.
export function picker(scenario) {
  switch (scenario) {
    case 'realistic': {
      const rank = zipf();
      return (n) => linkOfRank(rank(uniform(n)));
    }
    case 'single':
      return () => 0;
    case 'norepeat':
      return (n) => n % linkCount;
    default:
      throw new Error(`unknown scenario ${scenario}`);
  }
}
