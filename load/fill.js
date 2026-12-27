// The state a short run starts from, see load/README.md:
//
//   node load/fill.js           stores the events in a seeded environment
//   node load/fill.js save      stops the environment and copies the database
//   node load/fill.js restore   stops the environment and puts the copy back
//
// ROWS and BACKLOG change how much is stored.

import { execFileSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

import { fill, restore, save, sizes } from './lib/fill.js';
import { acquire, lockFile } from './lib/lock.js';

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const deploy = ['compose', '-f', path.join(root, 'deploy', 'compose.yaml')];

const say = (message) => console.log(`fill: ${message}`);
const docker = (args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] });
const query = (sql) =>
  docker([...deploy, 'exec', '-T', 'postgres', 'psql', '-U', 'shortener', '-d', 'shortener', '-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', sql]).trim();

const config = JSON.parse(docker([...deploy, 'config', '--format', 'json']));
const image = config.services.postgres.image;
const data = `${config.name}_postgres-data`;
// Not a volume of the Compose file: `down --volumes` leaves it.
const saved = `${config.name}_postgres-saved`;

const io = {
  volume: data,
  query,
  say,
  // The labels of the data volume, or null when there is none.
  labels: () =>
    docker(['volume', 'ls', '--quiet', '--filter', `name=^${data}$`]).trim()
      ? (JSON.parse(docker(['volume', 'inspect', '--format', '{{json .Labels}}', data])) ?? {})
      : null,
  down: () => docker([...deploy, 'down']),
  createSaved: () => docker(['volume', 'create', saved]),
  // A shell command in a container that sees both volumes.
  run: (script) =>
    docker(['run', '--rm', '--network', 'none', '-v', `${data}:/data`, '-v', `${saved}:/saved`, image, 'sh', '-c', script]),
};

const actions = {
  fill: () => fill(io, sizes(process.env), Date.now()),
  save: () => {
    save(io);
    say(`saved in the volume ${saved}`);
  },
  restore: () => {
    restore(io, Date.now());
    say('restored, start it with `make up`');
  },
};
const action = actions[process.argv[2] ?? 'fill'];
if (!action) {
  console.error('fill: the arguments are none, save or restore');
  process.exit(2);
}
// The lock of `make load`: the database must not change under a run.
try {
  process.on('exit', acquire(lockFile(config.name)));
  action();
} catch (error) {
  console.error(`fill: ${error.message}`);
  process.exitCode = 2;
}
