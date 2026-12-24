# Load test

`make load` runs three k6 scenarios, one after the other, through NGINX, against the running environment, and writes a report. It needs `make up` and `make seed`, Docker and Node. A full run takes about 18 minutes. Run it on the reference machine, plugged in and otherwise idle, never in CI ([ADR 0011](../docs/adr/0011-testing-load-observability.md)). The images measured are the ones running, so run `make up` after a change.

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

A report of such a run says it is not a baseline and goes to `results/dev/`, which Git ignores. So does a run on a dirty tree, on battery, or with a problem.

## Reports

A full run writes `results/<date>-<commit>.md`, for people, and `.json`, to compare with a later run. Commit both as they came out.

| Exit code of `load/run.js` | Meaning |
|---|---|
| 0 | Done |
| 1 | The realistic scenario missed the target. The report was written |
| 2 | The run broke (environment down, not seeded, k6 failed). No report |
| 3 | An instance or service stopped or restarted. The report is marked invalid |

`make` itself exits with 2 for any of the failures.
