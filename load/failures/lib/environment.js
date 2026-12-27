// The environment of `make up`: its containers, what can be read inside them,
// and every change the run makes to them, which restore undoes.

import { execFile, execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';

import { parse, select, sum } from '../../lib/metrics.js';
import { duration } from './judge.js';

const exec = promisify(execFile);
export const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
export const instances = ['app-1', 'app-2'];
export const services = ['nginx', ...instances, 'postgres', 'redis-cache', 'redis-state', 'mailpit'];
const lockName = 'failures-lock';

export class Interrupted extends Error {}

export class Environment {
  interrupted = false;
  // While restoring, a signal does not cut anything short.
  restoring = false;
  ids = {};
  standIns = [];

  // docker runs a command of the Docker CLI. It runs apart from the terminal,
  // so that Ctrl-C does not kill it half way: the run ends it and then restores.
  async docker(args, timeout = 90_000) {
    const { stdout } = await exec('docker', args, { maxBuffer: 64 * 1024 * 1024, timeout, detached: true });
    return stdout;
  }

  check() {
    if (this.interrupted && !this.restoring) throw new Interrupted('interrupted');
  }

  async sleep(ms) {
    this.check();
    await new Promise((resolve) => setTimeout(resolve, ms));
    this.check();
  }

  // waitFor asks condition until it gives something true, for at most limitMs.
  // It returns null at the limit.
  async waitFor(condition, limitMs, pauseMs = 200) {
    for (const started = performance.now(); ; ) {
      this.check();
      const found = await condition();
      if (found) return { value: found, ms: performance.now() - started };
      if (performance.now() - started >= limitMs) return null;
      await this.sleep(pauseMs);
    }
  }

  // load reads the configuration, without changing anything.
  async load() {
    const compose = ['compose', '-f', path.join(root, 'deploy', 'compose.yaml')];
    const config = JSON.parse(await this.docker([...compose, 'config', '--format', 'json']));
    this.project = config.name;
    this.network = `${this.project}_default`;
    this.port = Number(config.services.nginx.ports[0].published);
    this.mailpitPort = Number(config.services.mailpit.ports[0].published);
    for (const service of services) {
      this.ids[service] = (await this.docker([...compose, 'ps', '-a', '-q', service])).trim().split('\n')[0];
    }
  }

  async state(service) {
    if (!this.ids[service]) return { status: 'missing', health: '-' };
    const format = '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}-{{end}} {{.State.StartedAt}}';
    const [status, health, startedAt] = (await this.docker(['inspect', '-f', format, this.ids[service]])).trim().split(' ');
    return { status, health, startedAt };
  }

  async unhealthy() {
    const found = [];
    for (const service of services) {
      const { status, health } = await this.state(service);
      if (status !== 'running' || health !== 'healthy') found.push(`${service} is ${status === 'running' ? health : status}`);
      else if (!(await this.onNetwork(service))) found.push(`${service} is off the network`);
    }
    return found;
  }

  // settings reads the values in force from an instance. Only the ones asked for
  // leave this function: its environment holds secrets.
  async settings() {
    const env = JSON.parse(await this.docker(['inspect', '-f', '{{json .Config.Env}}', this.ids['app-1']]));
    const value = (name) => {
      const found = env.find((e) => e.startsWith(`${name}=`));
      if (!found) throw new Error(`the instances have no ${name}`);
      return found.slice(name.length + 1);
    };
    return {
      authLimit: Number(value('RATE_LIMIT_AUTH_REQUESTS')),
      linkLimit: Number(value('RATE_LIMIT_LINK_REQUESTS')),
      readLimit: Number(value('REDIRECT_READ_LIMIT')),
      breakerFailures: Number(value('REDIS_CACHE_BREAKER_FAILURES')),
      breakerPauseMs: duration(value('REDIS_CACHE_BREAKER_PAUSE')),
      claimAfterMs: duration(value('EVENT_CONSUMER_CLAIM_AFTER')),
      publishTimeoutMs: duration(value('REDIS_STATE_TIMEOUT')),
      consumerBatchWaitMs: duration(value('EVENT_CONSUMER_BATCH_WAIT')),
      batchWaitMs: duration(value('EVENT_BATCH_WAIT')),
    };
  }

  async stop(service) {
    await this.docker(['stop', this.ids[service]]);
  }

  async kill(service) {
    await this.docker(['kill', this.ids[service]]);
  }

  async pause(service) {
    await this.docker(['pause', this.ids[service]]);
  }

  async unpause(service) {
    await this.docker(['unpause', this.ids[service]]);
  }

  async disconnect(service) {
    await this.docker(['network', 'disconnect', this.network, this.ids[service]]);
  }

  async onNetwork(service) {
    const networks = JSON.parse(await this.docker(['inspect', '-f', '{{json .NetworkSettings.Networks}}', this.ids[service]]));
    return Boolean(networks[this.network]);
  }

  // reconnect does nothing for a container that is on the network.
  async reconnect(service) {
    if (!(await this.onNetwork(service))) await this.docker(['network', 'connect', '--alias', service, this.network, this.ids[service]]);
  }

  async start(service, limitMs = 90_000) {
    await this.docker(['start', this.ids[service]]);
    return this.healthy(service, limitMs);
  }

  async healthy(service, limitMs = 90_000) {
    const found = await this.waitFor(async () => (await this.state(service)).health === 'healthy', limitMs, 300);
    return found !== null;
  }

  async inside(service, command, timeout = 20_000) {
    return this.docker(['exec', this.ids[service], ...command], timeout);
  }

  async sql(statement) {
    return (await this.inside('postgres', ['psql', '-U', 'shortener', '-d', 'shortener', '-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', statement])).trim();
  }

  async redisState(...command) {
    return (await this.inside('redis-state', ['redis-cli', ...command])).trim();
  }

  // forgetLimits removes the counters of the rate limits from redis-state. The
  // keys hold addresses, so they are never read out.
  async forgetLimits() {
    await this.redisState('eval', "for _, key in ipairs(redis.call('KEYS', 'ratelimit:v1:*')) do redis.call('DEL', key) end return 0", '0');
  }

  // scrape returns the samples of /metrics of one instance, or null.
  async scrape(instance) {
    try {
      return parse(await this.inside('nginx', ['wget', '-q', '-T', '3', '-O', '-', `http://${instance}:9090/metrics`], 8000));
    } catch {
      return null;
    }
  }

  async scrapes() {
    return Promise.all(instances.map((name) => this.scrape(name)));
  }

  // counted reads how much a metric grew on each instance since before. An
  // instance that cannot be read, now or then, is an error: it would count as 0.
  async counted(before, name, labels) {
    const after = await this.scrapes();
    return instances.map((instance, i) => {
      if (!before[i] || !after[i]) throw new Error(`/metrics of ${instance} cannot be read`);
      if (select(after[i], name).length === 0 && name !== 'http_requests_total') throw new Error(`${instance} has no metric ${name}`);
      return sum(after[i], name, labels) - sum(before[i], name, labels);
    });
  }

  // lockTable holds a lock on a table in a transaction of its own, which ends by
  // itself after seconds at the latest, whatever becomes of this process.
  async lockTable(table, mode, seconds) {
    const done = this.sql(`SET application_name = '${lockName}'; BEGIN; LOCK TABLE ${table} IN ${mode} MODE; SELECT pg_sleep(${seconds}); ROLLBACK;`).catch(() => {});
    const release = async () => {
      await this.sql(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = '${lockName}'`);
      await done;
    };
    const granted = await this.waitFor(
      async () =>
        (await this.sql(`SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a USING (pid) WHERE a.application_name = '${lockName}' AND l.granted AND l.relation = '${table}'::regclass`)) !== '0',
      10_000,
      100,
    ).catch(async (error) => {
      await release();
      throw error;
    });
    if (!granted) {
      await release();
      throw new Error(`no lock on ${table} within 10 s`);
    }
    return release;
  }

  // standIn runs, under the name of a stopped instance, a server that echoes
  // the request and can hang or drop it, see deploy/smoke/echo.sh.
  async standIn(instance) {
    const name = `${this.project}-failures-standin-${instance}`;
    const image = (await this.docker(['inspect', '-f', '{{.Config.Image}}', this.ids[instance]])).trim();
    this.standIns.push(name);
    await this.docker(['run', '-d', '--name', name, '--network', this.network, '--network-alias', instance,
      '-v', `${path.join(root, 'deploy', 'smoke', 'echo.sh')}:/echo.sh:ro`, '--entrypoint', 'nc', image, '-lk', '-p', '8080', '-e', '/bin/sh', '/echo.sh']);
    return name;
  }

  async removeStandIns() {
    for (const name of this.standIns.splice(0)) await this.docker(['rm', '--force', name]).catch(() => {});
  }

  async logs(service, since) {
    return this.docker(['logs', '--since', since, this.ids[service]]);
  }

  // restore leaves every component running and on the network, and no lock or
  // stand-in behind, whatever the run was doing. It returns what it could not
  // put back.
  async restore() {
    this.restoring = true;
    try {
      return await this.putBack();
    } finally {
      this.restoring = false;
    }
  }

  async putBack() {
    const problems = [];
    const attempt = async (what, action) => {
      try {
        await action();
      } catch {
        problems.push(what);
      }
    };
    await attempt('remove the stand-ins', () => this.removeStandIns());
    // PostgreSQL and the Redis first: the instances wait for nothing, but their
    // checks are quicker with them there.
    for (const service of ['postgres', 'redis-state', 'redis-cache', 'mailpit', ...instances, 'nginx']) {
      await attempt(`start ${service}`, async () => {
        const { status } = await this.state(service);
        if (status === 'paused') await this.unpause(service);
        else if (status !== 'running') await this.docker(['start', this.ids[service]]);
      });
    }
    for (const service of instances) await attempt(`put ${service} back on the network`, () => this.reconnect(service));
    await attempt('release the lock in the database', async () => {
      await this.healthy('postgres', 60_000);
      await this.sql(`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE application_name = '${lockName}'`);
    });
    for (const service of services) {
      if (!(await this.healthy(service).catch(() => false))) problems.push(`${service} is not healthy`);
    }
    // The health check of an instance asks itself, so it says nothing about the
    // network.
    for (const service of services) {
      if (!(await this.onNetwork(service).catch(() => false))) problems.push(`${service} is off the network`);
    }
    return problems;
  }

  // restoreNow is the last resort, for a process that ends without restore.
  restoreNow() {
    for (const name of this.standIns) {
      try {
        execFileSync('docker', ['rm', '--force', name], { stdio: 'ignore' });
      } catch {
        // Nothing more can be done here.
      }
    }
    for (const service of instances) {
      try {
        execFileSync('docker', ['network', 'connect', '--alias', service, this.network, this.ids[service]], { stdio: 'ignore' });
      } catch {
        // Already on the network.
      }
    }
    for (const id of Object.values(this.ids)) {
      for (const verb of ['unpause', 'start']) {
        try {
          execFileSync('docker', [verb, id], { stdio: 'ignore' });
        } catch {
          // Not paused, or already running.
        }
      }
    }
  }
}
