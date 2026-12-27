// The events that load/fill.js stores before a short run: what one full run
// leaves behind, in the order it leaves it. See load/README.md.

import { linkCount } from './links.js';

// stored is a full run of `make load`, three scenarios of 330 s at 5,000/s.
// backlog is the last part of it, stored after the table was vacuumed, so that
// an autovacuum becomes due while the run that follows is measured.
export const defaults = { rows: 4_950_000, backlog: 450_000 };

const chunkRows = 500_000;
// The time between two events at 5,000 a second.
const stepMicros = 200;
const prefix = 'https://example.com/seed/';

export function sizes(env) {
  const found = { ...defaults };
  for (const [variable, field] of [['ROWS', 'rows'], ['BACKLOG', 'backlog']]) {
    if (!env[variable]) continue;
    if (!/^[1-9][0-9]*$/.test(env[variable])) throw new Error(`${variable} must be a positive integer`);
    found[field] = Number(env[variable]);
  }
  if (found.backlog >= found.rows) throw new Error('BACKLOG must be below ROWS');
  return found;
}

// chunks splits the rows [from, to) into statements of a bounded size.
export function chunks(from, to, size = chunkRows) {
  const found = [];
  for (let start = from; start < to; start += size) found.push([start, Math.min(to, start + size)]);
  return found;
}

// timing places the events so that the last one is a second old, all of them in
// the UTC day of now: the partition that the load writes to.
export function timing(now, rows) {
  const midnight = Math.floor(now / 86_400_000) * 86_400_000;
  const end = now - 1000;
  if (end <= midnight) throw new Error('just after midnight UTC: there is no time of today to put the events in');
  const step = Math.min(stepMicros, Math.floor(((end - midnight) * 1000) / rows));
  if (step < 1) throw new Error('too close to midnight UTC for so many events');
  return { startMicros: end * 1000 - (rows - 1) * step, stepMicros: step };
}

// insertSql stores the events [from, to) of rows, and adds them to the totals in
// the same statement, as the server does. A full run asks for the Zipf draw of
// links, then for one link, then for each link in turn: a third of the rows
// each. link_id comes from the seeded links.
export function insertSql({ from, to, rows, startMicros, stepMicros: step }) {
  for (const n of [from, to, rows, startMicros, step]) {
    if (!Number.isSafeInteger(n)) throw new Error('not an integer');
  }
  const third = Math.floor(rows / 3);
  return `
WITH seed AS (
  SELECT substr(destination, ${prefix.length + 1})::int AS n, id FROM links WHERE destination LIKE '${prefix}%'
), drawn AS (
  SELECT g, CASE
      WHEN g < ${third} THEN (least(${linkCount}, floor(exp(random() * ln(${linkCount + 1}))))::bigint - 1) * 61803 % ${linkCount}
      WHEN g < ${2 * third} THEN 0
      ELSE (g - ${2 * third}) % ${linkCount}
    END AS n
  FROM generate_series(${from}::bigint, ${to - 1}::bigint) AS g
), inserted AS (
  INSERT INTO access_events (occurred_at, id, link_id, referrer, user_agent, ip)
  SELECT to_timestamp((${startMicros} + drawn.g * ${step}) / 1000000.0), gen_random_uuid(), seed.id,
    '', 'Grafana k6/2.4.0', '172.18.0.2'::inet
  FROM drawn JOIN seed USING (n)
  ORDER BY drawn.g
  RETURNING link_id, occurred_at
)
INSERT INTO link_totals AS t (link_id, total, last_visit_at)
SELECT link_id, count(*), max(occurred_at) FROM inserted GROUP BY link_id ORDER BY link_id
ON CONFLICT (link_id) DO UPDATE SET
  total = t.total + excluded.total,
  last_visit_at = greatest(t.last_visit_at, excluded.last_visit_at)`;
}

// today is the UTC day of a time, as the file of a saved state holds it.
export const today = (now) => new Date(now).toISOString().slice(0, 10);

const seedSql = `SELECT count(*) FROM links WHERE destination LIKE '${prefix}%'`;
const storedSql = `
SELECT format('%s: %s rows, %s, %s inserted since the last vacuum', relname, n_live_tup,
  pg_size_pretty(pg_total_relation_size(relid)), n_ins_since_vacuum)
FROM pg_stat_user_tables WHERE relname LIKE 'access_events_%' AND n_live_tup > 0`;

// fill stores the events in a seeded environment. query runs one statement and
// gives its output.
export function fill({ query, say }, { rows, backlog }, now) {
  if (query(seedSql) !== String(linkCount)) {
    throw new Error('the environment is not seeded: run `make up` and `make seed` first');
  }
  if (query('SELECT EXISTS (SELECT FROM access_events)') !== 'f') {
    throw new Error('access_events is not empty: start from new volumes');
  }
  const at = timing(now, rows);
  const store = (from, to) => {
    for (const [first, next] of chunks(from, to)) {
      query(insertSql({ from: first, to: next, rows, ...at }));
      say(`${next} of ${rows} events stored`);
    }
  };
  store(0, rows - backlog);
  query('VACUUM (ANALYZE) access_events');
  say('vacuumed');
  store(rows - backlog, rows);
  // As autovacuum would have by then, and nothing else: the backlog stays.
  query('ANALYZE access_events');
  query('VACUUM (ANALYZE) link_totals');
  // Else the autovacuum of the seeded links would come in the run.
  query('VACUUM (ANALYZE) links');
  query('CHECKPOINT');
  const counted = query('SELECT count(*) FROM access_events');
  const totals = query('SELECT sum(total) FROM link_totals');
  if (counted !== String(rows) || totals !== String(rows)) {
    throw new Error(`${counted} events and ${totals} in the totals, not ${rows}`);
  }
  say(query(storedSql));
}

// The file of a saved copy that says which day its events are of. It is there
// only when the copy is whole.
export const dayFile = 'fill-day';

const daysSql = `
SELECT (min(occurred_at) AT TIME ZONE 'UTC')::date, (max(occurred_at) AT TIME ZONE 'UTC')::date
FROM access_events`;

// eventsDay takes the output of daysSql.
export function eventsDay(output) {
  const [first, last] = output.split('|');
  if (!first) throw new Error('there are no events to save: fill first');
  if (first !== last) throw new Error(`the events are of ${first} to ${last}, not of one day: fill again`);
  return first;
}

// requireDataVolume stops unless the volume of the database is one that Compose
// made. `docker run` makes a missing volume without the labels of Compose, and
// `down --volumes` then leaves it, with its data. labels is null when there is
// no volume.
export function requireDataVolume(name, labels) {
  if (labels === null) {
    throw new Error(`there is no volume ${name}: run \`make up\` first`);
  }
  if (!labels['com.docker.compose.project']) {
    throw new Error(
      `the volume ${name} was not made by Compose, so \`down --volumes\` leaves it: stop the environment with ` +
        `\`docker compose -f deploy/compose.yaml down\`, delete it and its data with \`docker volume rm ${name}\`, then \`make up\``,
    );
  }
}

// saveScript copies the database. Nothing is changed unless there is one to
// copy, and the day is written only after all of it.
export const saveScript = (day, data = '/data', saved = '/saved') =>
  `if [ -z "$(find ${data} -maxdepth 3 -name PG_VERSION)" ]; then ` +
  `echo 'fill: no database to copy, the earlier copy is kept' >&2; exit 1; fi && ` +
  `rm -f ${saved}/${dayFile} ${data}/${dayFile} && find ${saved} -mindepth 1 -delete && ` +
  `cp -a ${data}/. ${saved}/ && sync && echo ${day} > ${saved}/${dayFile} && sync`;

export const dayScript = (saved = '/saved') => `cat ${saved}/${dayFile} 2>/dev/null || true`;

export const restoreScript = (data = '/data', saved = '/saved') =>
  `find ${data} -mindepth 1 -delete && cp -a ${saved}/. ${data}/ && rm ${data}/${dayFile} && sync`;

// save copies the database of a filled environment. io runs what needs Docker.
export function save(io) {
  requireDataVolume(io.volume, io.labels());
  const day = eventsDay(io.query(daysSql));
  // A clean stop writes everything out, and keeps the statistics that
  // autovacuum decides with.
  io.down();
  io.createSaved();
  io.run(saveScript(day));
}

// restore puts the copy back over the database.
export function restore(io, now) {
  // First, so that nothing makes the volume when there is none.
  requireDataVolume(io.volume, io.labels());
  io.down();
  const day = io.run(dayScript()).trim();
  if (!day) throw new Error('there is no whole copy to restore: fill and save again');
  if (day !== today(now)) {
    throw new Error(`the saved events are of ${day}, and the load writes to today: fill again`);
  }
  io.run(restoreScript());
}
