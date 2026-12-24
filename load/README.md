# Load test

`make load` brings the environment up to date (`make up`), so that the images match the tree, runs three k6 scenarios, one after the other, through NGINX, and writes a report. It needs a seeded environment (`make seed`), Docker and Node. A full run takes about 18 minutes. Run it on the reference machine, plugged in and otherwise idle, never in CI ([ADR 0011](../docs/adr/0011-testing-load-observability.md)).

`node load/run.js` measures whatever is already running, without `make up`: use it only when you know that the images match the tree.

The checks of the script's own logic are part of `make check`.

## Baseline procedure

On a committed tree, with the mains connected and nothing else running:

```sh
docker compose -f deploy/compose.yaml down --volumes   # deletes the data of this project
make up
make seed
# Wait for the machine to settle: a low 1-minute load average, see /proc/loadavg.
make load
```

| Scenario | Each request asks for | Can fail the run |
|---|---|---|
| `realistic` | A link drawn by Zipf with exponent 1.0 | Yes: p99 < 20 ms, failures < 0.1%, the rate sustained |
| `single` | The same link | No |
| `norepeat` | The next of the 100,000 links, in sequence | No |

The choice depends only on the number of the request, so every run asks for the same links in the same order. Popular ranks are spread over the table by a fixed permutation. There is no random seed.

## Shorter runs

```sh
make load SCENARIOS=realistic,single RATE=1000 WARMUP=5 DURATION=20 VUS=100
```

A report of such a run says it is not a baseline and goes to `results/dev/`, which Git ignores. So does a run on a dirty tree, on battery at the start or after any window, or with a problem. Untracked reports of earlier runs in `results/` do not make the tree dirty.

## One run at a time

A run holds `/tmp/load-<project>.lock` from start to end. A run that was killed leaves it, and may leave its k6 container generating load. The next run then stops and says which command removes each.

The lock is taken after `make up`, so do not start `make load` while another run is in progress: a changed image would restart the instances under it, and that run would be marked invalid.

## Reports

A full run writes `results/<date and time>-<commit>.md`, for people, and `.json`, to compare with a later run. Commit both as they came out.

| Exit code of `load/run.js` | Meaning |
|---|---|
| 0 | Done |
| 1 | The realistic scenario missed the target. The report was written |
| 2 | The run broke (environment down, not seeded, k6 failed). No report |
| 3 | An instance or service stopped or restarted. The report is marked invalid |

`make` itself exits with 2 for any of the failures.
