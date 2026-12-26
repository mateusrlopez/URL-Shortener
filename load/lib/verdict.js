// The target of the realistic scenario (AC-LOD-01, AC-LOD-02 and AC-LOD-03).

export const target = { p99Ms: 20, failureRate: 0.001, droppedShare: 0.01 };

// judge returns why a result misses the target, at the given rate. Requests the
// generator could not start count as failures. The rate is sustained when the
// correct redirects per second reach it, less the failures the target allows.
export function judge(result, rate) {
  const misses = [];
  if (!(result.latencyMs.p99 < target.p99Ms)) {
    misses.push(`p99 ${result.latencyMs.p99.toFixed(2)} ms is not below ${target.p99Ms} ms`);
  }
  if (!(result.failureRate < target.failureRate)) {
    misses.push(`${(100 * result.failureRate).toFixed(3)}% of requests failed, not below ${100 * target.failureRate}%`);
  }
  const sustained = rate * (1 - target.failureRate);
  if (!(result.redirectsPerSecond >= sustained)) {
    misses.push(`${result.redirectsPerSecond.toFixed(1)} redirects/s, below ${sustained.toFixed(1)}`);
  }
  return misses;
}

// judgeEvents returns why the events miss the target (AC-LOD-03): more than the
// share allowed of the 302 received is not stored, or nobody knows.
export function judgeEvents(events) {
  if (events.share === null) return ['the events stored could not be counted'];
  if (events.share <= target.droppedShare) return [];
  const pending = events.drain.empty ? '' : ', with the pipeline not empty at the limit of the drain';
  return [`${(100 * events.share).toFixed(3)}% of the events are not stored, more than ${100 * target.droppedShare}%${pending}`];
}

// misses of a scenario, or null for one that cannot fail the run (AC-LOD-04).
export function misses(scenario, result, rate, events) {
  return scenario === 'realistic' ? [...judge(result, rate), ...judgeEvents(events)] : null;
}
