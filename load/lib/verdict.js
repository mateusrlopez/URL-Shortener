// The target of the realistic scenario (AC-LOD-01 and AC-LOD-02).

export const target = { p99Ms: 20, failureRate: 0.001 };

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
