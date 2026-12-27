// `node load/failures/run.js [scenario...]`: stops each component of the running
// environment in turn and checks the failure table of docs/architecture.md. See
// load/failures/README.md.
//
// Exit codes: 0 every check confirmed, 1 a check failed or did not run, 2 the
// script broke or could not start.

import { acquire, lockFile } from '../lib/lock.js';
import { checks, scenarios } from './lib/catalogue.js';
import { Client } from './lib/client.js';
import { Environment, Interrupted } from './lib/environment.js';
import { line, render, Results, Unmet } from './lib/judge.js';
import baseline from './scenarios/baseline.js';
import { prepare } from './scenarios/common.js';
import instance from './scenarios/instance.js';
import mailpit from './scenarios/mailpit.js';
import postgres from './scenarios/postgres.js';
import redisCache from './scenarios/redis-cache.js';
import redisState from './scenarios/redis-state.js';

const run = { baseline, 'redis-cache': redisCache, 'redis-state': redisState, postgres, mailpit, instance };
const say = (message) => console.log(`failures: ${message}`);
const began = performance.now();

async function main() {
  const asked = process.argv.slice(2);
  const unknown = asked.filter((name) => !scenarios.includes(name));
  if (unknown.length) {
    console.error(`failures: no scenario ${unknown.join(', ')}. There are ${scenarios.join(', ')}.`);
    return 2;
  }
  const environment = new Environment();
  await environment.load();
  // The lock of the load test: neither may run beside the other.
  process.on('exit', acquire(lockFile(environment.project)));
  const unhealthy = await environment.unhealthy();
  if (unhealthy.length) {
    console.error(`failures: the environment of ${environment.project} is not healthy: ${unhealthy.join(', ')}. Nothing was changed. Run \`make up\` first.`);
    return 2;
  }
  const settings = await environment.settings();
  say(`project ${environment.project}, port ${environment.port}`);

  for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
    process.on(signal, () => {
      if (!environment.interrupted) console.error('failures: interrupted, restoring the environment');
      environment.interrupted = true;
    });
  }
  for (const event of ['uncaughtException', 'unhandledRejection']) {
    process.on(event, () => {
      console.error('failures: the script broke, restoring the environment');
      environment.restoreNow();
      process.exit(2);
    });
  }

  const results = new Results();
  const context = {
    environment,
    settings,
    client: new Client(environment),
    report(id, passed, detail) {
      const check = results.record(id, passed, detail);
      console.log(line(check, passed === true, detail));
    },
  };

  const chosen = asked.length ? scenarios.filter((name) => asked.includes(name)) : scenarios;
  try {
    await prepare(context);
    for (const name of chosen) {
      environment.check();
      say(`${name}, after ${((performance.now() - began) / 1000).toFixed(0)} s`);
      try {
        await run[name](context);
      } catch (error) {
        if (error instanceof Interrupted) throw error;
        if (error instanceof Unmet) {
          console.error(`failures: ${name} stopped: ${error.message}`);
        } else {
          results.broken = true;
          console.error(`failures: ${name} broke: ${describe(error)}`);
        }
      }
      const problems = await environment.restore();
      if (problems.length) throw new Error(`the environment was not restored: ${problems.join(', ')}`);
    }
  } catch (error) {
    results.broken = true;
    if (!(error instanceof Interrupted)) console.error(`failures: ${describe(error)}`);
  } finally {
    const problems = await environment.restore();
    if (problems.length) {
      results.broken = true;
      console.error(`failures: NOT RESTORED: ${problems.join(', ')}. Run \`make up\`.`);
    } else {
      say('every component is running and healthy');
    }
    await environment.forgetLimits().catch(() => {});
  }

  for (const check of results.missing()) console.log(line(check, false, 'did not run'));
  console.log(`\n${render(results)}\n`);
  const passed = checks.filter((c) => results.passed(c.id)).length;
  say(`${passed} of ${checks.length} checks passed in ${((performance.now() - began) / 1000).toFixed(0)} s`);
  return results.exitCode();
}

// describe leaves out what a failed command was given, which may hold what must
// not be printed.
function describe(error) {
  if (typeof error.cmd === 'string') return `a docker command failed: docker ${error.cmd.split(' ')[1]}${error.stderr ? `: ${error.stderr.trim().split('\n').at(-1)}` : ''}`;
  return error.message;
}

try {
  process.exitCode = await main();
} catch (error) {
  console.error(`failures: ${describe(error)}`);
  process.exitCode = 2;
}
