// What a run concludes from what it saw around the measured windows.

// The reports a run writes. Untracked ones are the output of earlier runs and
// change nothing that is measured.
const ownReport = /^\?\? load\/results\/\d{4}-\d{2}-\d{2}(T\d{6}Z)?-[0-9a-f]{7}\.(md|json)$/;

// dirty takes the output of git status --porcelain --untracked-files=all.
export function dirty(porcelain) {
  return porcelain.split('\n').some((line) => line !== '' && !ownReport.test(line));
}

// reportName is unique, so that a run never meets the report of another.
export function reportName(date, sha) {
  return `${date.replaceAll(':', '')}-${sha.slice(0, 7)}`;
}

// serviceProblems compares the containers before and after a window: each
// service is as docker inspect saw it, or missing.
export function serviceProblems(services, before, after) {
  const problems = [];
  for (const service of services) {
    const first = before[service];
    const last = after[service];
    if (last?.status !== 'running') problems.push(`${service} was not running after the window`);
    else if (first?.startedAt !== last.startedAt) problems.push(`${service} restarted during the window`);
  }
  return problems;
}

// powerReasons says why a run that started plugged in is no longer a baseline.
// pluggedAfter holds, by scenario title, the reading after its window.
export function powerReasons(pluggedAfter) {
  return Object.entries(pluggedAfter)
    .filter(([, plugged]) => plugged !== true)
    .map(([title]) => `the machine was not known to be plugged in after the window of ${title}`);
}

// exitCode of a run that wrote its report.
export function exitCode({ invalid, scenarios }) {
  if (invalid.length) return 3;
  return scenarios.realistic?.misses?.length ? 1 : 0;
}
