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
