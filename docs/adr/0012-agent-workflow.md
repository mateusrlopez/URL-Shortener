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

Nothing was measured: the review queue, merge conflicts and problems the reviewers missed are not recorded in the repository.

**When to revisit:** open, for Mateus to judge: the ADR asks for a look at the end of each phase, and the repository holds no record of it.
