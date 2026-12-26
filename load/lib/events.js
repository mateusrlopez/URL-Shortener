// What became of the events of the redirect (AC-LOD-03). What was stored is
// counted in PostgreSQL itself, because a crash loses the counters of the
// instances. The counters are a second reading, shown beside it.

import { delta, parse, restarted, select, sum } from './metrics.js';

export const locations = ['buffer', 'stream', 'consumer'];
export const drain = { limitSeconds: 120, pauseMs: 500 };

// buffered returns how many events an instance has accepted and not yet
// published or dropped: what waits in its buffer or in a call to redis-state.
// It is null when /metrics could not be read, and 'none' for a server without
// the counters, which has no buffer to wait for.
export function buffered(text) {
  if (text === null) return null;
  const samples = parse(text);
  if (select(samples, 'events_accepted_total').length === 0) return 'none';
  return (
    sum(samples, 'events_accepted_total') -
    sum(samples, 'events_published_total') -
    sum(samples, 'events_dropped_total', { location: 'stream' }) -
    sum(samples, 'events_dropped_total', { location: 'buffer', reason: 'shutdown' })
  );
}

// waitEmpty waits until the pipeline holds no event, or until the limit. read
// gives the length of the stream, asked of redis-state itself, and the buffered
// events of each instance, each null when it could not be read. An event moves
// from a buffer to the stream between two readings, so it takes two empty ones
// in a row. started is when the load ended.
export async function waitEmpty({ read, sleep, now, started = now(), limitSeconds = drain.limitSeconds, pauseMs = drain.pauseMs }) {
  let emptyInARow = 0;
  for (;;) {
    const found = await read();
    const empty = found.stream === 0 && found.buffered.every((n) => n === 0 || n === 'none');
    emptyInARow = empty ? emptyInARow + 1 : 0;
    const seconds = (now() - started) / 1000;
    if (emptyInARow === 2) return { empty: true, seconds, stream: 0, buffered: 0 };
    if (seconds >= limitSeconds) {
      const known = found.buffered.filter((n) => n !== 'none');
      return {
        empty: false,
        seconds,
        stream: found.stream,
        buffered: known.includes(null) ? null : known.reduce((a, b) => a + b, 0),
      };
    }
    await sleep(pauseMs);
  }
}

// eventWindow keeps the events of the warm-up out of the measured window: it
// lets them be stored, takes the time of the database, and after the measured
// load and its own drain counts only the events from that time on. query runs a
// statement that gives one number, or null, and the other functions are those of
// waitEmpty.
export async function eventWindow({ warmup, measured, query, read, sleep, now }) {
  const settle = (started) => waitEmpty({ read, sleep, now, started });
  const warmed = await warmup();
  const warmupDrain = await settle();
  const since = await query(markSql);
  const run = await measured(warmed);
  const drained = await settle(run.endedAt);
  const stored = since === null ? null : await query(countSql(since));
  return { warmupDrain, run, drain: drained, stored };
}

// The clock of the database, in microseconds since 1970.
export const markSql = 'SELECT (extract(epoch FROM clock_timestamp()) * 1000000)::bigint';

// countSql counts the events from a mark on. The time leads the primary key, so
// it reads only the window, and only the partitions of its days: midnight needs
// nothing special.
export function countSql(since) {
  if (!Number.isSafeInteger(since)) throw new Error('not a time of the database');
  return `SELECT count(*) FROM access_events WHERE occurred_at >= to_timestamp(${since} / 1000000.0)`;
}

// integer reads the one number a command wrote, or null.
export function integer(output) {
  return output !== null && /^\d+\s*$/.test(output) ? Number(output) : null;
}

// eventCounts is what the counters of one instance grew between two scrapes.
// Each is null for a server without the metric, which is not the same as zero.
export function eventCounts(name, before, after) {
  if (before === null || after === null) return { name, problem: `${name}: /metrics could not be read for its events` };
  const first = parse(before);
  const last = parse(after);
  if (restarted(first, last)) return { name, problem: `${name} restarted before its events were counted` };
  const grown = delta(first, last);
  const counted = (metric) => (select(last, metric).length === 0 ? null : sum(grown, metric));
  const drops =
    select(last, 'events_dropped_total').length === 0
      ? null
      : Object.fromEntries(
          select(last, 'events_dropped_total').map(({ labels }) => [
            `${labels.location}/${labels.reason}`,
            sum(grown, 'events_dropped_total', labels),
          ]),
        );
  return { name, stored: counted('events_stored_total'), duplicates: counted('events_duplicate_total'), drops };
}

// The sum over the instances, or null when one of them has no number: a part
// would pass for the whole.
function total(counts, read) {
  const values = counts.map((c) => (c.problem ? null : read(c)));
  return values.length === 0 || values.includes(null) ? null : values.reduce((a, b) => a + b, 0);
}

export function counterTotals(counts) {
  const complete = counts.length > 0 && counts.every((c) => !c.problem && c.drops);
  let reasons = null;
  let byLocation = null;
  if (complete) {
    reasons = {};
    for (const { drops } of counts) {
      for (const [where, n] of Object.entries(drops)) reasons[where] = (reasons[where] ?? 0) + n;
    }
    byLocation = Object.fromEntries(
      locations.map((location) => [
        location,
        Object.entries(reasons)
          .filter(([where]) => where.startsWith(`${location}/`))
          .reduce((a, [, n]) => a + n, 0),
      ]),
    );
  }
  return {
    stored: total(counts, (c) => c.stored),
    duplicates: total(counts, (c) => c.duplicates),
    drops: byLocation,
    reasons,
  };
}

// peakPending is the most pending events seen in any scrape. All instances show
// the same stream, so their values are never added.
export function peakPending(scrapes) {
  const values = scrapes
    .filter((text) => text !== null)
    .flatMap((text) => select(parse(text), 'events_pending').map((s) => s.value));
  return values.length ? Math.max(...values) : null;
}

// events is what the report says about the events of one window. What is still
// pending at the limit of the drain is not in stored, so it counts as not
// stored.
export function events({ received, stored, counters, peak, drain: drained, warmupDrain }) {
  const difference = stored === null ? null : received - stored;
  return {
    received,
    stored,
    difference,
    share: difference === null || received === 0 ? null : difference / received,
    counters,
    peakPending: peak,
    drain: drained,
    warmupDrain,
  };
}
