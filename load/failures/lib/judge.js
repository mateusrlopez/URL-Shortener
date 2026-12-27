// The pure logic of the failure checks: it reads nothing and waits for nothing.

import { checks, columns, table } from './catalogue.js';

// Unmet is an answer of the system that a scenario cannot go on without: its
// checks that did not run fail, and the script did not break.
export class Unmet extends Error {}

// Results records what the run found. A check may be reported more than once,
// and one failure is enough to fail it.
export class Results {
  constructor(declared = checks) {
    this.declared = declared;
    this.found = new Map();
    this.broken = false;
  }

  record(id, passed, detail = '') {
    const check = this.declared.find((c) => c.id === id);
    if (!check) throw new Error(`no check is declared as ${id}`);
    const before = this.found.get(id);
    this.found.set(id, { passed: passed === true && before?.passed !== false, detail: before && !before.passed ? before.detail : detail });
    return check;
  }

  has(id) {
    return this.found.has(id);
  }

  passed(id) {
    return this.found.get(id)?.passed === true;
  }

  // missing are the declared checks that were never reported.
  missing() {
    return this.declared.filter((c) => !this.found.has(c.id));
  }

  // cell says what the checks of one cell of the table add up to.
  cell(name) {
    const own = this.declared.filter((c) => c.tags.includes(name));
    if (own.length === 0 || own.every((c) => !this.found.has(c.id))) return 'not run';
    return own.every((c) => this.passed(c.id)) ? 'confirmed' : 'FAILED';
  }

  exitCode() {
    if (this.broken) return 2;
    return this.declared.every((c) => this.passed(c.id)) ? 0 : 1;
  }
}

export function line(check, passed, detail) {
  return `${passed ? 'ok  ' : 'FAIL'}  [${check.tags.join(', ')}] ${check.title}${detail ? `: ${detail}` : ''}`;
}

// render writes the table of the document, with what was found in each cell.
export function render(results) {
  const rows = [['Failure', ...columns]];
  for (const [failure, texts] of Object.entries(table)) {
    rows.push([failure, ...texts.map((text, i) => `${results.cell(`${failure} / ${columns[i]}`)}: ${text}`)]);
  }
  return [rows[0], rows[0].map(() => '---'), ...rows.slice(1)].map((row) => `| ${row.join(' | ')} |`).join('\n');
}

// cacheWindow judges the requests for a cached link around a database that went
// down (AC-OPS-03). The read that filled the cache started between filledSent
// and filledAnswered. A request sent before filledSent + lifetime - margin must
// redirect, and one sent after filledAnswered + lifetime + margin must get 503.
// At least one must redirect after the database was down, and one must get 503.
export function cacheWindow({ filledSent, filledAnswered, downAt, lifetimeMs, marginMs, samples }) {
  const early = samples.filter((s) => s.sentAt < filledSent + lifetimeMs - marginMs);
  const late = samples.filter((s) => s.sentAt > filledAnswered + lifetimeMs + marginMs);
  const wrongEarly = early.filter((s) => s.status !== 302).length;
  const wrongLate = late.filter((s) => s.status !== 503).length;
  const servedDown = early.filter((s) => s.status === 302 && s.sentAt > downAt).length;
  const between = samples.filter((s) => s.status !== 302 && s.status !== 503).length;
  const last = Math.max(0, ...samples.filter((s) => s.status === 302).map((s) => s.sentAt - filledSent));
  const problems = [];
  if (servedDown === 0) problems.push('nothing was served from the cache with the database down');
  if (late.length === 0) problems.push('no request after the lifetime');
  if (wrongEarly) problems.push(`${wrongEarly} of ${early.length} before 5 s did not redirect`);
  if (wrongLate) problems.push(`${wrongLate} of ${late.length} after 5 s did not get 503`);
  if (between) problems.push(`${between} got neither 302 nor 503`);
  return {
    passed: problems.length === 0,
    detail: problems.join('; ') || `${servedDown} served from the cache with the database down, the last one ${(last / 1000).toFixed(2)} s after the read, then 503`,
  };
}

// limitPerInstance judges requests of one subject shared between instances that
// each count in their own memory: each one accepts exactly the limit and
// refuses the rest. counted has, by instance, how many it accepted and refused,
// and used how many it had already accepted before.
export function limitPerInstance(limit, counted, used = []) {
  const passed = counted.length > 1 && counted.every((c, i) => c.accepted === limit - (used[i] ?? 0) && c.refused > 0);
  const of = (c, i) => `${c.instance} accepted ${c.accepted}${used[i] ? ` (${used[i]} before)` : ''} and refused ${c.refused}`;
  return { passed, detail: counted.map(of).join(', ') };
}

// limitShared judges the same requests when the instances share the counter:
// they accept the limit between them, and both refuse.
export function limitShared(limit, counted) {
  const accepted = counted.reduce((total, c) => total + c.accepted, 0);
  const passed = accepted === limit && counted.length > 1 && counted.every((c) => c.refused > 0);
  return { passed, detail: `${accepted} accepted between the instances, limit ${limit}, refused by ${counted.filter((c) => c.refused > 0).length}` };
}

// attempts reads the upstream_connect_time of a line of the NGINX log: how many
// times the request reached an instance, and whether it took the second pass.
// An attempt whose connect time is "-" never connected, so nothing was sent.
export function attempts(connectTime) {
  const times = String(connectTime).split(/, | : /);
  return { sent: times.filter((t) => t !== '-' && t !== '').length, secondPass: String(connectTime).includes(' : ') };
}

// accounting compares the redirects of a phase with what became of their events
// (AC-EVT-06): each one is stored or counted as dropped.
export function accounting({ sent, stored, dropped }) {
  const passed = stored + dropped === sent;
  return { passed, detail: `${sent} redirects, ${stored} events stored, ${dropped} dropped and counted` };
}

// settle reads a count until nothing more can arrive: until done says that all
// that was expected is there, or else until the count stayed the same, with
// nothing waiting, for stableMs, which must be longer than anything takes to
// arrive. It gives up at limitMs. read gives { count, waiting }, and waiting is
// what is known to be on the way.
export async function settle({ read, done, now, sleep, stableMs, limitMs, pauseMs = 200 }) {
  const started = now();
  let last;
  let since;
  for (;;) {
    const found = await read();
    if (done(found)) return { ...found, settled: true };
    if (found.waiting > 0 || found.count !== last) since = now();
    last = found.count;
    if (found.waiting === 0 && now() - since >= stableMs) return { ...found, settled: true };
    if (now() - started >= limitMs) return { ...found, settled: false };
    await sleep(pauseMs);
  }
}

// visitsLost compares the visits that were answered with 302 with the events
// stored, each visit under a mark of its own. A visit is lost if it has no
// event. A GET that NGINX sent again may have been recorded by both instances:
// it is still one visit, and its other event is extra, which neither counts as
// a loss nor hides one. rows are { mark, events }.
export function visitsLost(answered, rows) {
  const stored = new Map(rows.map((row) => [row.mark, row.events]));
  const lost = answered.filter((mark) => !stored.has(mark)).length;
  const extra = rows.reduce((total, row) => total + row.events - 1, 0);
  return { lost, extra };
}

// lossBound is the most events a killed instance may have held: what it
// accepts while a batch gathers, plus the time of the call that publishes it.
export function lossBound(redirectsPerSecond, instances, batchWaitMs, marginMs) {
  return Math.ceil((redirectsPerSecond / instances) * ((batchWaitMs + marginMs) / 1000));
}

// duration reads a duration as the server writes its settings, in milliseconds.
export function duration(text) {
  const units = { ms: 1, s: 1000, m: 60_000, h: 3_600_000 };
  const parts = [...String(text).matchAll(/(\d+(?:\.\d+)?)(ms|s|m|h)/g)];
  if (parts.length === 0 || parts.map((p) => p[0]).join('') !== String(text)) throw new Error(`not a duration: ${text}`);
  return parts.reduce((total, [, number, unit]) => total + Number(number) * units[unit], 0);
}
