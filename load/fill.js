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

import { chunks, insertSql, sizes, timing, today } from './lib/fill.js';
import { acquire, lockFile } from './lib/lock.js';

const root = path.dirname(path.dirname(fileURLToPath(import.meta.url)));
const deploy = ['compose', '-f', path.join(root, 'deploy', 'compose.yaml')];
// The file of the saved state that says on which day it was filled.
const dayFile = 'fill-day';

const say = (message) => console.log(`fill: ${message}`);
const docker = (args) => execFileSync('docker', args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] });
const psql = (sql) =>
  docker([...deploy, 'exec', '-T', 'postgres', 'psql', '-U', 'shortener', '-d', 'shortener', '-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', sql]).trim();

const config = JSON.parse(docker([...deploy, 'config', '--format', 'json']));
const image = config.services.postgres.image;
const data = `${config.name}_postgres-data`;
// Not a volume of the Compose file: `down --volumes` leaves it.
const saved = `${config.name}_postgres-saved`;

// inVolumes runs a shell command in a container that sees both volumes.
const inVolumes = (command) =>
  docker(['run', '--rm', '--network', 'none', '-v', `${data}:/data`, '-v', `${saved}:/saved`, image, 'sh', '-c', command]);

function fill() {
  const { rows, backlog } = sizes(process.env);
  if (psql(`SELECT count(*) FROM links WHERE destination LIKE 'https://example.com/seed/%'`) !== '100000') {
    throw new Error('the environment is not seeded: run `make up` and `make seed` first');
  }
  if (psql('SELECT EXISTS (SELECT FROM access_events)') !== 'f') {
    throw new Error('access_events is not empty: start from new volumes');
  }
  const at = timing(Date.now(), rows);
  const store = (from, to) => {
    for (const [first, next] of chunks(from, to)) {
      psql(insertSql({ from: first, to: next, rows, ...at }));
      say(`${next} of ${rows} events stored`);
    }
  };
  store(0, rows - backlog);
  psql('VACUUM (ANALYZE) access_events');
  say('vacuumed');
  store(rows - backlog, rows);
  // As autovacuum would have by then, and nothing else: the backlog stays.
  psql('ANALYZE access_events');
  psql('VACUUM (ANALYZE) link_totals');
  // Else the autovacuum of the seeded links would come in the run.
  psql('VACUUM (ANALYZE) links');
  psql('CHECKPOINT');
  const counted = psql('SELECT count(*) FROM access_events');
  const totals = psql('SELECT sum(total) FROM link_totals');
  if (counted !== String(rows) || totals !== String(rows)) {
    throw new Error(`${counted} events and ${totals} in the totals, not ${rows}`);
  }
  say(psql(`
    SELECT format('%s: %s rows, %s, %s inserted since the last vacuum', relname, n_live_tup,
      pg_size_pretty(pg_total_relation_size(relid)), n_ins_since_vacuum)
    FROM pg_stat_user_tables WHERE relname LIKE 'access_events_%' AND n_live_tup > 0`));
}

function save() {
  // A clean stop writes everything out, and keeps the statistics that autovacuum
  // decides with.
  docker([...deploy, 'down']);
  docker(['volume', 'create', saved]);
  inVolumes(`find /saved -mindepth 1 -delete && cp -a /data/. /saved/ && echo ${today(Date.now())} > /saved/${dayFile} && sync`);
  say(`saved in the volume ${saved}`);
}

function restore() {
  docker([...deploy, 'down']);
  const day = inVolumes(`cat /saved/${dayFile}`).trim();
  if (day !== today(Date.now())) {
    throw new Error(`the saved events are of ${day}, and the load writes to today: fill again`);
  }
  inVolumes(`find /data -mindepth 1 -delete && cp -a /saved/. /data/ && rm /data/${dayFile} && sync`);
  say('restored, start it with `make up`');
}

const actions = { fill, save, restore };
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
