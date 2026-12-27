# ADR 0012: Agent workflow and integration

**Status:** accepted on 2026-12-23 · **Decided by:** Mateus

## Context

Practicing agent orchestration is one of the project's goals. Only Mateus decides requirements and architecture.

## Decision

- Each slice of the [plan](../plan.md) has one implementing agent, in its own worktree, and a different reviewer.
- At most three worktrees at a time.
- A slice enters `master` with a PR, passing CI, the reviewer's report and **Mateus's approval**.
- The OpenAPI contract only changes in its own slice.
- The old code gets the `v1-legacy` tag and is removed in the first slice.

## Alternatives

- **One agent at a time:** no conflicts, but little orchestration practice.
- **Parallel without a reviewer:** cheaper, with all verification left to Mateus.
- **Human approval only for sensitive slices:** would ease the bottleneck, but code would enter unread.
- **Keeping the old code in `legacy/`:** agents could find it and repeat its mistakes.

## Consequences

- **Mateus's review is the expected bottleneck.** Opening more worktrees does not speed up delivery, it only lengthens the queue.
- The foundation must be ready before work goes parallel.
- The reviewer evaluates the acceptance criterion, not just whether tests pass.
- When the documents have a gap or conflict, the agent stops and asks.

## When to revisit

At the end of each phase, looking at the review queue, merge conflicts and problems the reviewer missed.

## Measured

Looked at once, at the end of the project on 2026-12-27, not at the end of each phase. From the pull requests merged before [PR 78](https://github.com/mateusrlopez/URL-Shortener/pull/78), the last one:

- Review queue: 71 merged. Half were open for up to about 31 minutes, checks, review and correction included, and the longest for almost 9 hours ([PR 73](https://github.com/mateusrlopez/URL-Shortener/pull/73)).
- Merge conflicts: they came from parallel slices that changed the same files, such as `app.go`, and were resolved by bringing `master` into the branch ([PR 23](https://github.com/mateusrlopez/URL-Shortener/pull/23), [PR 33](https://github.com/mateusrlopez/URL-Shortener/pull/33), [PR 35](https://github.com/mateusrlopez/URL-Shortener/pull/35), [PR 56](https://github.com/mateusrlopez/URL-Shortener/pull/56)).
- Problems the reviewers missed: unstable tests reached `master` and took three pull requests to fix ([PR 38](https://github.com/mateusrlopez/URL-Shortener/pull/38), [PR 71](https://github.com/mateusrlopez/URL-Shortener/pull/71), [PR 75](https://github.com/mateusrlopez/URL-Shortener/pull/75)).

**When to revisit:** looked at, as above. Mateus kept the decision.
