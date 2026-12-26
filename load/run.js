// `make load`: runs the k6 scenarios one after the other against the running
// environment, reads the instances before and after each measured window, and
// writes the report. See load/README.md.
//
// Exit codes: 0, or 1 when the realistic scenario misses the target; 2 when the
// run broke and there is no report; 3 when the report is marked invalid.

import { execFile, execFileSync } from 'node:child_process';
import { request } from 'node:http';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, statfsSync, writeFileSync } from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import { buffered, counterTotals, eventCounts, events, eventWindow, integer, peakPending } from './lib/events.js';
import { acquire, lockFile } from './lib/lock.js';
import { notBaseline, options } from './lib/options.js';
import { comparison, markdown, titles } from './lib/report.js';
import { dirty, exitCode, powerReasons, reportName, serviceProblems } from './lib/run-state.js';
import { cacheTotals, fromK6, hitRate, instance, missingMetrics, serverLatencyMs } from './lib/summary.js';
import { misses } from './lib/verdict.js';

const load = path.dirname(fileURLToPath(import.meta.url));
const root = path.dirname(load);
const deploy = ['compose', '-f', path.join(root, 'deploy', 'compose.yaml')];
const instances = ['app-1', 'app-2'];
const services = ['nginx', ...instances, 'postgres', 'redis-cache', 'redis-state', 'mailpit'];
// Without these nothing can be measured.
const required = ['nginx', 'postgres'];
const sampleSeconds = 5;
const pauseSeconds = 10;
// Per request in the Docker logs, rounded up, to check the free disk space.
const logBytesPerRequest = 1000;
// The stored event of one request, with its indexes, rounded up.
const eventBytesPerRequest = 500;

// A failure whose message is enough, without a stack.
class Broken extends Error {}

const exec = promisify(execFile);
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const say = (message) => console.log(`load: ${message}`);
let project;
// Named, so that an interrupted run can stop it, and so that two runs of a
// project cannot generate load at the same time.
const k6Container = () => `${project}-load-k6`;
let generating = false;

async function docker(args, extra = {}) {
  const { stdout } = await exec('docker', args, { maxBuffer: 64 * 1024 * 1024, ...extra });
  return stdout;
}

// inside runs a command in a container of the environment, or returns null.
async function inside(service, command, timeout = 20_000) {
  try {
    return await docker([...deploy, 'exec', '-T', service, ...command], { timeout });
  } catch {
    return null;
  }
}

const scrape = (name) => inside('nginx', ['wget', '-q', '-T', '5', '-O', '-', `http://${name}:9090/metrics`]);

const query = async (sql) =>
  integer(await inside('postgres', ['psql', '-U', 'shortener', '-d', 'shortener', '-X', '-A', '-t', '-c', sql], 120_000));

// pipeline reads what the events wait in: the stream, asked of redis-state
// itself, and the buffer of each instance.
async function pipeline() {
  const [stream, ...scrapes] = await Promise.all([
    inside('redis-state', ['redis-cli', 'XLEN', 'events'], 5000).then(integer),
    ...instances.map(scrape),
  ]);
  return { stream, buffered: scrapes.map(buffered) };
}

// notExposed checks that NGINX answers 404 to /metrics on both domains
// (AC-OPS-08).
async function notExposed(port) {
  for (const host of ['app.localhost', 's.localhost']) {
    const status = await new Promise((resolve) => {
      const sent = request({ host: '127.0.0.1', port, path: '/metrics', headers: { Host: host }, timeout: 5000 }, (response) => {
        response.resume();
        resolve(response.statusCode);
      });
      sent.on('timeout', () => sent.destroy());
      sent.on('error', () => resolve(null));
      sent.end();
    });
    if (status !== 404) return false;
  }
  return true;
}

// containers returns, by service, the state of every container of the project.
async function containers() {
  const ids = (await docker([...deploy, 'ps', '-a', '-q'])).split('\n').filter(Boolean);
  if (ids.length === 0) return {};
  const format = '{{index .Config.Labels "com.docker.compose.service"}} {{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}-{{end}} {{.State.StartedAt}}';
  const lines = (await docker(['inspect', '-f', format, ...ids])).split('\n').filter(Boolean);
  return Object.fromEntries(
    lines.map((line) => {
      const [service, status, health, startedAt] = line.split(' ');
      return [service, { status, health, startedAt }];
    }),
  );
}

// cpuSeconds reads the CPU each container has used since it started.
async function cpuSeconds() {
  const read = async (service) => {
    const stat = await inside(service, ['cat', '/sys/fs/cgroup/cpu.stat']);
    const usage = /usage_usec (\d+)/.exec(stat ?? '');
    return [service, usage ? Number(usage[1]) / 1e6 : null];
  };
  return Object.fromEntries(await Promise.all(services.map(read)));
}

// machineCpuSeconds is what every process of the machine has used, in units of
// 1/100 s: everything in /proc/stat but idle and iowait.
function machineCpuSeconds() {
  const [user, nice, system, , , irq, softirq, steal] = readFileSync('/proc/stat', 'utf8')
    .split('\n')[0].trim().split(/\s+/).slice(1).map(Number);
  return (user + nice + system + irq + softirq + steal) / 100;
}

// dockerCpuSeconds is what the Docker daemon, containerd and its shims have
// used: they carry the logs of the containers to disk. Null when unreadable.
function dockerCpuSeconds() {
  let ticks = null;
  for (const pid of readdirSync('/proc').filter((name) => /^[0-9]+$/.test(name))) {
    const stat = readOptional(`/proc/${pid}/stat`);
    // "pid (name) state ...": utime and stime are the 14th and 15th fields.
    const match = /\((dockerd|containerd[^)]*)\) (.*)$/.exec(stat ?? '');
    if (!match) continue;
    const fields = match[2].split(' ');
    ticks = (ticks ?? 0) + Number(fields[11]) + Number(fields[12]);
  }
  return ticks === null ? null : ticks / 100;
}

const readOptional = (file) => {
  try {
    return readFileSync(file, 'utf8').trim();
  } catch {
    return null;
  }
};

// pluggedIn is null when the machine shows no mains supply.
function pluggedIn() {
  const supplies = '/sys/class/power_supply';
  let mains = null;
  for (const name of existsSync(supplies) ? readdirSync(supplies) : []) {
    if (readOptional(`${supplies}/${name}/type`) !== 'Mains') continue;
    mains = mains === true || readOptional(`${supplies}/${name}/online`) === '1';
  }
  return mains;
}

function machine() {
  const cpus = readFileSync('/proc/cpuinfo', 'utf8').split('\n\n').filter((block) => block.includes('model name'));
  const field = (block, name) => new RegExp(`^${name}\\s*: (.*)$`, 'm').exec(block)?.[1];
  const cores = new Set(cpus.map((block) => `${field(block, 'physical id')}/${field(block, 'core id')}`));
  return {
    cpu: field(cpus[0], 'model name'),
    cores: cores.size,
    threads: cpus.length,
    memoryGiB: os.totalmem() / 2 ** 30,
    kernel: os.release(),
    pluggedIn: pluggedIn(),
    governor: readOptional('/sys/devices/system/cpu/cpu0/cpufreq/scaling_governor'),
    platformProfile: readOptional('/sys/firmware/acpi/platform_profile'),
    loadAverage: os.loadavg()[0],
  };
}

async function commit() {
  const git = async (...args) => (await exec('git', ['-C', root, ...args])).stdout.trim();
  // Not trimmed: the first column of a status line may be a space.
  const { stdout } = await exec('git', ['-C', root, 'status', '--porcelain', '--untracked-files=all']);
  return { sha: await git('rev-parse', 'HEAD'), dirty: dirty(stdout) };
}

// k6 runs a script in a container and returns what it wrote.
async function k6(script, out, env) {
  rmSync(out, { recursive: true, force: true });
  mkdirSync(out, { recursive: true });
  const variables = Object.entries(env).flatMap(([name, value]) => ['-e', `${name}=${value}`]);
  const args = [
    'compose', '-f', path.join(load, 'compose.yaml'), '-p', `${project}-load`,
    'run', '--rm', '--no-TTY', '--quiet-pull', '--name', k6Container(), ...variables, 'k6',
    'run', '--quiet', '--no-usage-report', '--log-output=file=/out/k6.log,level=error', `/load/k6/${script}`,
  ];
  let failure = null;
  generating = true;
  try {
    await docker(args, {
      env: { ...process.env, LOAD_OUT: out, LOAD_USER: `${process.getuid()}:${process.getgid()}`, LOAD_NETWORK: `${project}_default` },
    });
  } catch (error) {
    failure = error;
  }
  generating = false;
  const errors = readOptional(path.join(out, 'k6.log'));
  const summary = readOptional(path.join(out, 'summary.json'));
  // A script that throws still leaves k6 with status 0.
  if (failure || errors || !summary) {
    // What Compose says about the container is not the reason.
    const said = (errors || failure?.stderr || '').split('\n').filter((line) => line.trim() && !/^\s*Container /.test(line));
    const ended = failure ? `it ended with status ${failure.code ?? failure.signal}` : summary ? 'it logged an error' : 'it wrote no summary';
    throw new Broken(`k6 failed running ${script}: ${[ended, ...said.slice(-5)].join('\n')}`);
  }
  const usage = /usage_usec (\d+)/.exec(readOptional(path.join(out, 'cpu.stat')) ?? '');
  return { summary: JSON.parse(summary), cpuSeconds: usage ? Number(usage[1]) / 1e6 : null };
}

async function preflight(tmp) {
  const help = 'run `make up` and `make seed` first';
  const state = await containers();
  for (const service of [...required, ...instances]) {
    if (state[service]?.status !== 'running' || state[service]?.health !== 'healthy') {
      throw new Broken(`the environment of ${project} is not up: ${service} is not healthy, ${help}`);
    }
  }
  const { summary } = await k6('preflight.js', path.join(tmp, 'preflight'), {});
  if (Object.keys(summary).join() !== 'ok') {
    const found = Object.entries(summary).map(([kind, n]) => `${kind}: ${n}`).join(', ');
    const why = summary.status_404 ? 'is not seeded' : 'does not redirect the seeded links';
    throw new Broken(`the environment of ${project} ${why} (${found}), ${help}`);
  }
  const missing = {};
  for (const name of instances) {
    const text = await scrape(name);
    if (text === null) throw new Broken(`/metrics of ${name} cannot be read, ${help}`);
    missing[name] = missingMetrics(text);
  }
  return missing;
}

// logBytes estimates what Docker wrote for the requests of a window,
// from the last lines of an instance and of NGINX.
async function logBytes(requests) {
  let total = 0;
  for (const service of ['app-1', 'nginx']) {
    const lines = (await docker([...deploy, 'logs', '--no-log-prefix', '--tail', '500', service]))
      .split('\n').filter((line) => line.startsWith('{'));
    if (lines.length === 0) return null;
    // As the json-file driver stores a line: escaped, with stream and time.
    total += lines.reduce((sum, line) => sum + Buffer.byteLength(JSON.stringify(line)) + 70, 0) / lines.length;
  }
  return total * requests;
}

async function measure(scenario, parameters, tmp) {
  const env = { SCENARIO: scenario, RATE: parameters.rate, VUS: parameters.virtualUsers };
  const warmup = async () => {
    say(`${titles[scenario]}: ${parameters.warmupSeconds} s of warm-up`);
    const warmed = await k6('scenario.js', path.join(tmp, scenario, 'warmup'), { ...env, DURATION: parameters.warmupSeconds, OFFSET: 0 });
    return warmed.summary.metrics.started?.values.count ?? 0;
  };

  const read = async () => ({
    state: await containers(),
    scrapes: await Promise.all(instances.map(scrape)),
    cpu: await cpuSeconds(),
    machine: machineCpuSeconds(),
    docker: dockerCpuSeconds(),
    at: performance.now(),
  });
  const window = async (offset) => {
    const before = await read();
    say(`${titles[scenario]}: ${parameters.durationSeconds} s measured`);
    const samples = instances.map(() => []);
    let running = true;
    // Stopped before the last scrape, so that nothing samples an idle instance.
    const sampling = (async () => {
      // k6 takes a moment to start.
      for (let next = performance.now() + sampleSeconds * 1000; running; ) {
        await sleep(200);
        if (!running || performance.now() < next) continue;
        next += sampleSeconds * 1000;
        const texts = await Promise.all(instances.map(scrape));
        if (running) texts.forEach((text, i) => text !== null && samples[i].push(text));
      }
    })();
    let measured;
    try {
      measured = await k6('scenario.js', path.join(tmp, scenario, 'measured'), { ...env, DURATION: parameters.durationSeconds, OFFSET: offset });
    } finally {
      running = false;
      await sampling;
    }
    const endedAt = performance.now();
    const after = await read();
    return { before, after, samples, measured, endedAt, plugged: pluggedIn() };
  };

  const result = await eventWindow({ warmup, measured: window, query, read: pipeline, sleep, now: () => performance.now() });
  const { before, after, samples, measured, plugged } = result.run;
  // Read again, once the events of the window have been stored.
  const drained = await Promise.all(instances.map(scrape));

  if (after.scrapes.every((text) => text === null)) {
    throw new Broken(`neither instance could be read after ${titles[scenario]}: the environment is down`);
  }
  let summary;
  try {
    summary = fromK6(measured.summary, parameters.rate, parameters.durationSeconds);
  } catch (error) {
    throw new Broken(`${titles[scenario]}: ${error.message}`);
  }
  const compared = instances.map((name, i) => instance(name, before.scrapes[i], after.scrapes[i], samples[i]));
  summary.cacheHitRate = hitRate(cacheTotals(compared));
  const counts = instances.map((name, i) => eventCounts(name, before.scrapes[i], drained[i]));
  const stored = events({
    received: summary.redirected,
    stored: result.stored,
    counters: counterTotals(counts),
    peak: peakPending([...before.scrapes, ...samples.flat(), ...after.scrapes]),
    drain: result.drain,
    warmupDrain: result.warmupDrain,
  });
  summary.drops = stored.counters.drops;

  const problems = [
    ...compared.flatMap((i) => (i.problem ? [i.problem] : [])),
    ...counts.flatMap((c, i) => (c.problem && !compared[i].problem ? [c.problem] : [])),
    ...serviceProblems(services, before.state, after.state),
  ];

  const cpu = Object.fromEntries(
    services.map((service) => {
      const [first, last] = [before.cpu[service], after.cpu[service]];
      return [service, first === null || last === null || last < first ? null : last - first];
    }),
  );
  cpu.k6 = measured.cpuSeconds;
  const daemons = before.docker === null || after.docker === null ? null : after.docker - before.docker;
  cpu['Docker daemon and shims'] = daemons;
  return {
    pluggedAfter: plugged,
    load: summary,
    instances: compared,
    serverLatencyMs: serverLatencyMs(compared),
    cpuSeconds: cpu,
    machineCpuSeconds: after.machine - before.machine,
    intervalSeconds: (after.at - before.at) / 1000,
    logBytes: await logBytes(summary.started),
    // An instance that restarted is seen both ways.
    problems: [...new Set(problems)],
    events: stored,
    ...(scenario === 'realistic' ? { misses: misses(scenario, summary, parameters.rate, stored) } : {}),
  };
}

// lock holds the project until the process ends, however it ends short of a
// kill, and refuses to start over a k6 container that a killed run left.
async function lock() {
  try {
    process.on('exit', acquire(lockFile(project)));
  } catch (error) {
    throw new Broken(error.message);
  }
  const left = await docker(['ps', '--all', '--quiet', '--filter', `name=^/${k6Container()}$`]);
  if (left.trim()) {
    throw new Broken(`a k6 container of an earlier run is left, remove it with: docker rm --force ${k6Container()}`);
  }
}

async function run(tmp) {
  let chosen;
  try {
    chosen = options(process.env);
  } catch (error) {
    throw new Broken(error.message);
  }
  const { parameters, scenarios } = chosen;
  const config = JSON.parse(await docker([...deploy, 'config', '--format', 'json']));
  project = config.name;
  await lock();
  const started = new Date();
  const report = {
    date: started.toISOString().slice(0, 19) + 'Z',
    commit: await commit(),
    machine: machine(),
    parameters: { ...parameters, sampleSeconds, k6: /image: grafana\/k6:(\S+)/.exec(readFileSync(path.join(load, 'compose.yaml'), 'utf8'))[1] },
    invalid: [],
    scenarios: {},
  };
  report.notBaseline = notBaseline(chosen, { dirty: report.commit.dirty, pluggedIn: report.machine.pluggedIn });

  const requests = scenarios.length * parameters.rate * (parameters.warmupSeconds + parameters.durationSeconds);
  const needed = requests * (logBytesPerRequest + eventBytesPerRequest);
  const { bavail, bsize } = statfsSync(existsSync('/var/lib/docker') ? '/var/lib/docker' : root);
  const gib = (bytes) => (bytes / 2 ** 30).toFixed(1);
  if (bavail * bsize < needed) {
    throw new Broken(`the request logs and events may take ${gib(needed)} GiB and only ${gib(bavail * bsize)} GiB are free`);
  }
  say(`project ${project}, logs and events may take up to ${gib(needed)} GiB of ${gib(bavail * bsize)} GiB free`);
  for (const reason of report.notBaseline) say(`not a baseline: ${reason}`);

  const pluggedAfter = {};
  const missing = await preflight(tmp);
  report.metrics = { missing, hiddenByNginx: await notExposed(Number(config.services.nginx.ports[0].published)) };
  for (const [n, scenario] of scenarios.entries()) {
    if (n > 0) await sleep(pauseSeconds * 1000);
    const { pluggedAfter: plugged, ...result } = await measure(scenario, parameters, tmp);
    pluggedAfter[titles[scenario]] = plugged;
    report.scenarios[scenario] = result;
    report.invalid.push(...result.problems.map((problem) => `${titles[scenario]}: ${problem}`));
    const { received, stored, drain: drained } = result.events;
    say(`${titles[scenario]}: ${stored ?? 'unknown'} events stored of ${received} 302, drain ${drained.seconds.toFixed(1)} s${drained.empty ? '' : ', NOT EMPTY'}`);
    say(`${titles[scenario]}: ${result.load.redirectsPerSecond.toFixed(1)} redirects/s, p99 ${result.load.latencyMs.p99.toFixed(2)} ms, ${result.load.failed} failed, ${result.load.notStarted} not started`);
  }

  // A run that started unplugged already says so.
  if (report.machine.pluggedIn === true) report.notBaseline.push(...powerReasons(pluggedAfter));

  // Only a full, valid run lands where it can be committed.
  const keep = report.invalid.length === 0 && report.notBaseline.length === 0;
  const results = path.join(load, 'results', keep ? '' : 'dev');
  mkdirSync(results, { recursive: true });
  const base = path.join(results, reportName(report.date, report.commit.sha));
  for (const [extension, text] of [['md', markdown(report)], ['json', comparison(report)]]) {
    if (existsSync(`${base}.${extension}`)) throw new Broken(`${path.relative(root, base)}.${extension} already exists: move it first`);
    writeFileSync(`${base}.${extension}.tmp`, text);
  }
  for (const extension of ['md', 'json']) renameSync(`${base}.${extension}.tmp`, `${base}.${extension}`);
  say(`report: ${path.relative(root, base)}.md and .json`);

  const code = exitCode(report);
  if (code === 3) console.error(`load: the run is INVALID: ${report.invalid.join('; ')}`);
  if (code === 1) console.error(`load: the realistic scenario missed the target: ${report.scenarios.realistic.misses.join('; ')}`);
  return code;
}

// Under load/results/dev, which Git ignores, and removed at the end.
mkdirSync(path.join(load, 'results', 'dev'), { recursive: true });
const tmp = mkdtempSync(path.join(load, 'results', 'dev', '.run-'));
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  process.on(signal, () => {
    // Killing the client of Compose would leave k6 running.
    if (generating) {
      try {
        execFileSync('docker', ['rm', '--force', k6Container()], { stdio: 'ignore' });
      } catch {
        console.error(`load: could not remove the container ${k6Container()}`);
      }
    }
    rmSync(tmp, { recursive: true, force: true });
    console.error('load: interrupted, no report');
    process.exit(2);
  });
}
try {
  process.exitCode = await run(tmp);
} catch (error) {
  console.error(`load: no report: ${error instanceof Broken ? error.message : error.stack}`);
  process.exitCode = 2;
} finally {
  rmSync(tmp, { recursive: true, force: true });
}
