// The report for people and the small file slice 12 compares with. Neither has
// a host name, a user name, a path or an address.

import { failureKinds } from './outcome.js';
import { cacheTotals, hitRate } from './summary.js';
import { target } from './verdict.js';

export const titles = { realistic: 'Realistic (Zipf 1.0)', single: 'Single link', norepeat: 'No repetition' };

const na = 'not available';
const int = (n) => (n === null || n === undefined ? na : Math.round(n).toLocaleString('en-US'));
const num = (n, digits = 2) => (n === null || n === undefined ? na : n.toFixed(digits));
const percent = (part, whole) => (whole > 0 ? `${((100 * part) / whole).toFixed(3)}%` : na);
const table = (head, rows) =>
  [head, head.map(() => '---'), ...rows].map((row) => `| ${row.join(' | ')} |`).join('\n');

// standing says whether the report can be compared with.
export function standing(report) {
  if (report.invalid.length) return `**INVALID, do not compare with it:** ${report.invalid.join('; ')}.`;
  if (report.notBaseline.length) return `**NOT A BASELINE:** ${report.notBaseline.join('; ')}.`;
  return '**BASELINE:** a full run on a clean tree, plugged in.';
}

const share = (rate) => (rate === null ? na : `${(100 * rate).toFixed(3)}%`);

function cacheSection(instances) {
  const out = ['### Cache', ''];
  const totals = cacheTotals(instances);
  if (totals === null) {
    out.push('Not available: not every instance gave the cache counters over the window.', '');
    return out;
  }
  const row = (name, c) => [name, int(c.hits), int(c.misses), int(c.errors), int(c.lookups), share(hitRate(c)), int(c.writeFailures)];
  out.push(
    table(
      ['Instance', 'Hits', 'Misses', 'Lookup errors', 'Lookups', 'Hit rate', 'Failed writes'],
      [...instances.map((i) => row(i.name, cacheTotals([i]))), row('Both', totals)],
    ),
    '',
    'Hit rate is the hits of all lookups: hits + misses + lookup errors. A request for an address that cannot exist makes no lookup. Misses that wait for the same read cause one read of the database, which the pools below count.',
    '',
  );
  return out;
}

function scenarioSection(name, s, report) {
  const window = report.parameters.durationSeconds;
  const k = s.load;
  const out = [`## ${titles[name]}`, ''];
  if (s.problems.length) out.push(`**Problems:** ${s.problems.join('; ')}.`, '');

  out.push(
    table(
      ['Requests', 'Count', 'Share'],
      [
        ['Scheduled (rate × duration)', int(k.scheduled), ''],
        ['Started', int(k.started), `${percent(k.started, k.started + k.notStarted)} of started + not started`],
        ['Not started (k6 dropped iterations)', int(k.notStarted), `${percent(k.notStarted, k.started + k.notStarted)} of started + not started`],
        ['Failed, among those started', int(k.failed), `${percent(k.failed, k.started)} of started`],
        ['302 with the expected destination', int(k.redirected), `${percent(k.redirected, k.started)} of started`],
      ],
    ),
    '',
  );

  const errors = [...failureKinds, 'interrupted'].filter((kind) => k.errors[kind] > 0);
  out.push(
    errors.length
      ? table(['Error', 'Count', 'Share of started'], errors.map((kind) => [kind, int(k.errors[kind]), percent(k.errors[kind], k.started)]))
      : 'No errors among the started requests.',
    '',
  );

  const served = s.instances.filter((i) => !i.problem);
  const requests = served.reduce((total, i) => total + i.requests, 0);
  out.push(
    '### Instances',
    '',
    table(
      ['Instance', 'Requests', 'Share', 'Status codes', 'CPU s', 'Average cores'],
      s.instances.map((i) =>
        i.problem
          ? [i.name, na, na, na, na, na]
          : [
              i.name,
              int(i.requests),
              percent(i.requests, requests),
              Object.entries(i.byCode).map(([code, n]) => `${code}: ${int(n)}`).join(', '),
              num(i.cpuSeconds, 1),
              num(i.cpuSeconds / s.intervalSeconds),
            ],
      ),
    ),
    '',
  );
  if (served.length === s.instances.length) {
    out.push(
      `The instances counted ${int(requests)} redirect requests and k6 started ${int(k.started)}: a difference of ${int(requests - k.started)}.` +
        (requests === k.started
          ? ''
          : ' Fewer: requests that never reached an instance (no connection, or NGINX answering by itself). More: requests NGINX sent to the second instance after the first one failed.'),
      '',
    );
  }
  out.push(`Time inside Go, both instances (estimated from histogram buckets): p50 ${num(s.serverLatencyMs.p50)} ms, p99 ${num(s.serverLatencyMs.p99)} ms.`, '');

  out.push(...cacheSection(s.instances));

  out.push(
    '### PostgreSQL pools',
    '',
    table(
      ['Instance', 'Pool', 'Max', 'In use (mean / peak)', 'Acquires', 'Waited', 'Given up', 'Mean wait ms'],
      served.flatMap((i) =>
        Object.entries(i.pools).map(([pool, p]) => [
          i.name,
          pool,
          int(p.max),
          `${num(p.inUseMean, 1)} / ${int(p.inUsePeak)}`,
          int(p.acquires),
          p.acquires > 0 ? `${int(p.waited)} (${percent(p.waited, p.acquires)})` : int(p.waited),
          int(p.givenUp),
          p.waited > 0 ? num((1000 * p.waitSeconds) / p.waited) : num(0),
        ]),
      ),
    ),
    '',
    `In use is the mean and the peak of the scrapes taken every ${report.parameters.sampleSeconds} s during the window, ${int(served[0]?.pools.redirect?.samples ?? 0)} of them: shorter peaks are not seen. The other columns cover the whole window.`,
    '',
    '### CPU',
    '',
    table(
      ['What', 'CPU s', 'Average cores'],
      [
        ...Object.entries(s.cpuSeconds).map(([what, seconds]) => [what, num(seconds, 1), num(seconds === null ? null : seconds / s.intervalSeconds)]),
        ['Whole machine', num(s.machineCpuSeconds, 1), num(s.machineCpuSeconds / s.intervalSeconds)],
      ],
    ),
    '',
    `Averages over the ${num(s.intervalSeconds, 0)} s between the two readings, which hold the ${window} s window and the start and end of k6. The CPU of k6 includes creating its virtual users. The Docker daemon and shims carry the request logs to disk, and also serve the readings of this script. What the machine used and no row accounts for went to the kernel and other processes.`,
    '',
    `Request logs, estimated from a sample of lines of the instances and NGINX: ${num(s.logBytes === null ? null : s.logBytes / 2 ** 30)} GiB written by Docker in the window.`,
    '',
  );
  return out;
}

export function markdown(report) {
  const { machine, parameters, commit } = report;
  const names = Object.keys(report.scenarios);
  const row = (label, value) => [label, ...names.map((name) => value(report.scenarios[name]))];
  const cache = (value) => (s) => {
    const totals = cacheTotals(s.instances);
    return totals === null ? na : value(totals);
  };
  const cached = Object.values(report.scenarios).some((s) => cacheTotals(s.instances) !== null);
  const out = [
    '# Load test report',
    '',
    standing(report),
    '',
    `- **Date:** ${report.date}`,
    `- **Commit:** \`${commit.sha}\`${commit.dirty ? ' with uncommitted changes' : ', clean tree'}. The images are the ones that were running.`,
    `- **Machine:** ${machine.cpu}, ${machine.cores} cores, ${machine.threads} threads, ${num(machine.memoryGiB, 1)} GiB of memory`,
    `- **Kernel:** ${machine.kernel}`,
    `- **Power:** ${machine.pluggedIn === null ? na : machine.pluggedIn ? 'plugged in' : 'on battery'}, CPU governor ${machine.governor ?? na}, platform profile ${machine.platformProfile ?? na}`,
    `- **Load average before the run (1 min):** ${num(machine.loadAverage)}`,
    `- **Load:** ${int(parameters.rate)} requests/s, ${parameters.warmupSeconds} s of warm-up and ${parameters.durationSeconds} s measured, ${int(parameters.links)} links, k6 ${parameters.k6} with ${parameters.virtualUsers} virtual users, timeout 5 s, redirects not followed`,
    '',
    '## Summary',
    '',
    table(
      ['', ...names.map((name) => titles[name])],
      [
        row('Redirects/s', (s) => num(s.load.redirectsPerSecond, 1)),
        row('p50 ms', (s) => num(s.load.latencyMs.p50)),
        row('p95 ms', (s) => num(s.load.latencyMs.p95)),
        row('p99 ms', (s) => num(s.load.latencyMs.p99)),
        row('Max ms', (s) => num(s.load.latencyMs.max)),
        row('Started', (s) => int(s.load.started)),
        row('Not started', (s) => int(s.load.notStarted)),
        row('Failed', (s) => int(s.load.failed)),
        row('Failures, of started + not started', (s) => percent(s.load.failed + s.load.notStarted, s.load.started + s.load.notStarted)),
        row('Cache hit rate, hits of all lookups', cache((c) => share(hitRate(c)))),
        row('Cache lookups', cache((c) => int(c.lookups))),
        row('Cache lookup errors', cache((c) => int(c.errors))),
        row('Failed cache writes', cache((c) => int(c.writeFailures))),
        row('Drops by location', () => na),
      ],
    ),
    '',
    `Latency is measured at k6, over every started request, failed ones included. ${cached ? '' : 'The instances gave no cache counters. '}There is no event yet.`,
    '',
    'The warm-up is a k6 run of its own, so it is in no number. The measured run starts a few seconds after it, with new connections and, for no repetition, where the warm-up stopped in the sequence. Differences between readings of the instances cover its requests and nothing else.',
    '',
  ];
  if (report.scenarios.realistic) {
    const misses = report.scenarios.realistic.misses;
    out.push(
      `**Target of the realistic scenario** (p99 < ${target.p99Ms} ms, failures < ${100 * target.failureRate}%, ${int(parameters.rate)} redirects/s less that share): ${misses.length ? `**missed**: ${misses.join('; ')}` : '**met**'}. The other scenarios cannot fail the run.`,
      '',
    );
  }
  for (const name of names) out.push(...scenarioSection(name, report.scenarios[name], report));
  return `${out.join('\n').trimEnd()}\n`;
}

// comparison is the small file: what a later run is compared with.
export function comparison(report) {
  const scenarios = Object.fromEntries(
    Object.entries(report.scenarios).map(([name, s]) => {
      const { errors, ...load } = s.load;
      return [
        name,
        {
          ...load,
          errors: Object.fromEntries(Object.entries(errors).filter(([, n]) => n > 0)),
          serverLatencyMs: s.serverLatencyMs,
          cpuSeconds: s.cpuSeconds,
          machineCpuSeconds: s.machineCpuSeconds,
          intervalSeconds: s.intervalSeconds,
          instances: s.instances.map(({ grown, byCode, ...rest }) => rest),
          ...(s.misses ? { targetMisses: s.misses } : {}),
          problems: s.problems,
        },
      ];
    }),
  );
  const { date, commit, machine, parameters, invalid, notBaseline } = report;
  const baseline = invalid.length === 0 && notBaseline.length === 0;
  return `${JSON.stringify({ baseline, invalid, notBaseline, date, commit, machine, parameters, scenarios }, null, 2)}\n`;
}
