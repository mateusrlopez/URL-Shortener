// Reading /metrics of the instances and taking the difference between two
// scrapes.

// parse returns the samples of the Prometheus text format, by name and labels.
export function parse(text) {
  const samples = new Map();
  for (const line of text.split('\n')) {
    const match = /^([a-zA-Z_:][a-zA-Z0-9_:]*(?:\{.*\})?) (\S+)/.exec(line);
    if (match) samples.set(match[1], Number(match[2]));
  }
  return samples;
}

function labels(sample) {
  const out = {};
  for (const [, name, value] of sample.matchAll(/([a-zA-Z_]+)="((?:[^"\\]|\\.)*)"/g)) {
    out[name] = value;
  }
  return out;
}

// select returns the samples of a metric that have every wanted label.
export function select(samples, name, wanted = {}) {
  const found = [];
  for (const [sample, value] of samples) {
    if (sample !== name && !sample.startsWith(`${name}{`)) continue;
    const has = labels(sample);
    if (Object.entries(wanted).every(([k, v]) => has[k] === v)) found.push({ labels: has, value });
  }
  return found;
}

export function sum(samples, name, wanted) {
  return select(samples, name, wanted).reduce((total, s) => total + s.value, 0);
}

const isCounter = (sample) => /^[a-zA-Z0-9_:]+_(total|count|sum|bucket)(\{|$)/.test(sample);

// restarted reports whether the instance is another process than at the first
// scrape: its start time changed, or a counter went backwards or disappeared.
export function restarted(before, after) {
  const start = 'process_start_time_seconds';
  if (before.get(start) !== after.get(start)) return true;
  for (const [sample, value] of before) {
    if (isCounter(sample) && !(after.get(sample) >= value)) return true;
  }
  return false;
}

// delta returns how much each counter grew. A sample that appeared in between
// started at zero.
export function delta(before, after) {
  const out = new Map();
  for (const [sample, value] of after) {
    if (isCounter(sample)) out.set(sample, value - (before.get(sample) ?? 0));
  }
  return out;
}

// quantile estimates, in seconds, a quantile of a histogram from the growth of
// its buckets, summed over everything that has the wanted labels. It assumes the
// observations are spread evenly inside a bucket, as Prometheus does.
export function quantile(q, samples, name, wanted) {
  const buckets = new Map();
  for (const { labels: has, value } of select(samples, `${name}_bucket`, wanted)) {
    const bound = has.le === '+Inf' ? Infinity : Number(has.le);
    buckets.set(bound, (buckets.get(bound) ?? 0) + value);
  }
  const sorted = [...buckets].sort((a, b) => a[0] - b[0]);
  const total = sorted.length ? sorted[sorted.length - 1][1] : 0;
  if (total <= 0) return null;
  const target = q * total;
  let lower = 0;
  let below = 0;
  for (const [bound, count] of sorted) {
    if (count >= target) {
      // Only a lower bound is known beyond the last finite bucket.
      if (bound === Infinity) return lower;
      return lower + ((bound - lower) * (target - below)) / (count - below);
    }
    lower = bound;
    below = count;
  }
  return lower;
}
