# Load test

`make load` brings the environment up to date (`make up`), so that the images match the tree, runs three k6 scenarios, one after the other, through NGINX, and writes a report. It needs a seeded environment (`make seed`), Docker and Node. A full run takes about 19 minutes, more when a drain waits (see [Events](#events)). Run it on the reference machine, plugged in and otherwise idle, never in CI ([ADR 0011](../docs/adr/0011-testing-load-observability.md)).

`node load/run.js` measures whatever is already running, without `make up`: use it only when you know that the images match the tree.

The checks of the script's own logic are part of `make check`.

## Baseline procedure

### Compression of the logs and the volumes

These are two settings of the reference machine. On a btrfs disk mounted with compression (`findmnt -no OPTIONS -T /var/lib/docker`), turn it off for the logs of the containers and for the volumes, once:

```sh
sudo btrfs property set /var/lib/docker/containers compression none
sudo btrfs property set /var/lib/docker/volumes compression none
```

To undo them:

```sh
sudo btrfs property set /var/lib/docker/containers compression ""
sudo btrfs property set /var/lib/docker/volumes compression ""
```

They need `sudo`. They affect only files created from then on, so they apply to containers and volumes created afterwards, as those of the procedure below are. They cover the logs of **every container** and the data of **every volume of the machine**, not only those of this project, which then take more space.

#### The logs

**Why.** On the reference machine (`compress=zstd:3`), short stalls came about every 31 s, the pace at which the kernel writes dirty data. They opened the circuit breaker, the limit of concurrent reads then refused some requests, and k6 could not start others. Realistic scenario, with the logs on:

| | With compression | Without |
|---|---|---|
| Runs | two of 5 min (controls) | three of 5 min |
| Failed (`503`) | 238 and 0 | 0, 0 and 0 |
| Not started | 301 and 363 | 0, 0 and 0 |
| p99 ms | 12.4 and 12.5 | 9.2 to 10.2 |
| Written to disk in the window | 1.6 GB | 2.2 to 2.6 GB |

A full run with compression also missed the target, with 0.113% of requests failed. **The mechanism is not proven:** that the kernel compressing the logs in one burst causes the stall is an inference from this one setting. Samples of CPU pressure once a second showed no difference, and the runs without compression were not interleaved with runs with it.

**It does not make a run pass.** With the setting, two full runs of `877d06a` had no 31 s rhythm, but the second one missed the target, with 0.118% of requests failed: all its refused reads came in one stall of about 3 s, of unknown cause.

#### The volumes

With the logs uncompressed, longer stalls still came at the same point of the sequence in every attempt. In a diagnosis run, each of the three expensive autovacuums of `access_events` (3.5 to 4.7 s each, once the table is much larger than `shared_buffers`) was followed 9 to 22 s later by one of the three large bursts of `503`, 686 of the 779 of the run. The eight cheap ones had none. At those flushes, the compression workers of btrfs were busy, CPU pressure went to 52 to 79%, calls to `redis-cache` timed out, the breaker opened and the limit of concurrent reads refused requests.

**Not proven:** that the compression of the volumes is what takes the CPU. Most flushes had no `503`, and 93 of the `503` fall at no large flush.

**The report records neither setting.** Runs with and without them are not comparable, even when `compare.js` does not say so. The reports of `7dffd35` were made with both compressed, and those of `877d06a` with the volumes compressed.

### The run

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
| `realistic` | A link drawn by Zipf with exponent 1.0 | Yes: p99 < 20 ms, failures < 0.1%, the rate sustained, at most 1% of the events not stored |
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

## Events

AC-LOD-03 compares the `302` responses that k6 received with the events stored, counted in PostgreSQL itself: a crash loses the counters of the instances, which the report shows beside it as a second reading.

After the warm-up and after the window, the run waits until the pipeline is empty: the length of the stream, asked of `redis-state`, is 0 and no instance has an event accepted and not yet published or dropped, twice in a row. The count then takes only the events from the time the database had after the first drain, so the warm-up is in no number. The limit of a drain is 120 s. What is pending then counts as not stored, and the report says so.

The report also gives, over the window, the drops by location and reason, duplicate deliveries, the most events pending, how long the drain took, the changes of state of the circuit breaker and the reads refused by the limit. A server without a metric gives "not available". The header of the report says whether each instance has the metrics of AC-OPS-08 and NGINX hides `/metrics`.

Each stored event takes about 220 bytes with its indexes. A full run stores about 5 million, about 1.1 GB, in the volume of PostgreSQL, where they stay until `down --volumes`.

## Cache

The report gives the cache hit rate of each scenario from the counters of both instances over the same window: hits of all lookups, which are hits, misses and lookup errors. Lookup errors and failed writes are also given by themselves. A server without the counters gives "not available".

## Comparing two runs

```sh
node load/compare.js load/results/<before>.json load/results/<after>.json
```

It prints, for each scenario, throughput, latency, the use of the redirect pool, the CPU of PostgreSQL, redis-cache and Go, and the cache hit rate. Runs on another machine, at another rate or for another duration, and runs that are not full and valid, are marked **NOT COMPARABLE** and the command exits with 1. The baseline of commit `b9a940e`, without a cache, measured latency with an older formula, and the output says so.

## Reports

A full run writes `results/<date and time>-<commit>.md`, for people, and `.json`, to compare with a later run. Commit both as they came out.

| Exit code of `load/run.js` | Meaning |
|---|---|
| 0 | Done |
| 1 | The realistic scenario missed the target. The report was written |
| 2 | The run broke (environment down, not seeded, k6 failed). No report |
| 3 | An instance or service stopped or restarted. The report is marked invalid |

`make` itself exits with 2 for any of the failures.
