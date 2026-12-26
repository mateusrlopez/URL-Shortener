# Load test

`make load` brings the environment up to date (`make up`), so that the images match the tree, runs three k6 scenarios, one after the other, through NGINX, and writes a report. It needs a seeded environment (`make seed`), Docker and Node. A full run takes about 19 minutes, more when a drain waits (see [Events](#events)). Run it on the reference machine, plugged in and otherwise idle, never in CI ([ADR 0011](../docs/adr/0011-testing-load-observability.md)).

`node load/run.js` measures whatever is already running, without `make up`: use it only when you know that the images match the tree.

The checks of the script's own logic are part of `make check`.

## Baseline procedure

### Compression of the container logs

This is a setting of the reference machine. On a btrfs disk mounted with compression (`findmnt -no OPTIONS -T /var/lib/docker`), turn it off for the logs of the containers, once:

```sh
sudo btrfs property set /var/lib/docker/containers compression none
```

To undo it:

```sh
sudo btrfs property set /var/lib/docker/containers compression ""
```

It needs `sudo`. It affects only files created from then on, so it applies to containers created afterwards, as those of the procedure below are. It covers the logs of **every container** of the machine, not only those of this project, which then take more space.

**Why.** On the reference machine (`compress=zstd:3`), short stalls came about every 31 s, the pace at which the kernel writes dirty data. They opened the circuit breaker, the limit of concurrent reads then refused some requests, and k6 could not start others. Realistic scenario, with the logs on:

| | With compression | Without |
|---|---|---|
| Runs | two of 5 min (controls) | three of 5 min |
| Failed (`503`) | 238 and 0 | 0, 0 and 0 |
| Not started | 301 and 363 | 0, 0 and 0 |
| p99 ms | 12.4 and 12.5 | 9.2 to 10.2 |
| Written to disk in the window | 1.6 GB | 2.2 to 2.6 GB |

A full run with compression also missed the target, with 0.113% of requests failed. **The mechanism is not proven:** that the kernel compressing the logs in one burst causes the stall is an inference from this one setting. Samples of CPU pressure once a second showed no difference, and the runs without compression were not interleaved with runs with it.

**It does not make a run pass.** With the setting, full runs still missed the target: see [Known limit](#known-limit).

**The report does not record this setting.** Runs with and without it are not comparable, even when `compare.js` does not say so. The reports of `7dffd35` were made with the logs compressed, and those of `877d06a` and `4d05976` without.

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

## Short run with events already stored

The long stall of the [known limit](#known-limit) comes with millions of events stored. This procedure starts from them, so that one run takes about 9 minutes and every run starts from the same state. It was made to compare settings of PostgreSQL, and it is not the acceptance test.

```sh
docker compose -f deploy/compose.yaml down --volumes   # deletes the data of this project
make up
make seed
node load/fill.js            # stores the events
node load/fill.js save       # stops the environment and copies the database

# For each run:
node load/fill.js restore    # stops the environment and puts the copy back
make up
# Wait for the machine to settle.
SCENARIOS=realistic node load/run.js
```

The report goes to `results/dev/`, as that of any [shorter run](#shorter-runs).

| What `fill.js` leaves | Why |
|---|---|
| 4,950,000 events of the seeded links, in the partition of today | What one full run stores |
| The links of a third by the Zipf draw, a third to one link, a third in turn, in this order | As the three scenarios store them |
| The last 450,000 stored after the vacuum of the table | An autovacuum of the events becomes due during the measured window, as in the second run of a sequence |
| `link_totals` added in the statement that stores the events | It agrees with them, as the server keeps it |
| A checkpoint, then a clean stop | No run starts with dirty pages or with a checkpoint under way. The statistics that autovacuum decides with are kept |

`ROWS` and `BACKLOG` change the two numbers. The events carry dates of today in UTC, so a state saved on another day cannot be restored: fill again. The copy is in the volume `<project>_postgres-saved`, which `down --volumes` does not remove: `docker volume rm` does.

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

It prints, for each scenario, throughput, latency, failed and not started requests, the use of the redirect pool, the CPU of PostgreSQL, redis-cache and Go, the cache hit rate, the share of `302` without a stored event, the drops by location, duplicate deliveries, the most events pending, the drain time, the openings of the circuit breaker and the reads refused by the limit. Runs on another machine, at another rate or for another duration, and runs that are not full and valid, are marked **NOT COMPARABLE** and the command exits with 1. The baseline of commit `b9a940e`, without a cache, measured latency with an older formula, and the output says so.

## Reports

A full run writes `results/<date and time>-<commit>.md`, for people, and `.json`, to compare with a later run. Commit both as they came out.

| Exit code of `load/run.js` | Meaning |
|---|---|
| 0 | Done |
| 1 | The realistic scenario missed the target. The report was written |
| 2 | The run broke (environment down, not seeded, k6 failed). No report |
| 3 | An instance or service stopped or restarted. The report is marked invalid |

`make` itself exits with 2 for any of the failures.

## Known limit

**The target of AC-LOD-01 and AC-LOD-02 is not met in three consecutive runs** on the reference machine. In [the plan](../docs/plan.md), slice 25 takes over the stall, and slice 72 the three runs.

### What fails

Three attempts, each with full runs on one commit and one set of volumes, seeded once. The first run of each passed. The second missed the limit of failures in the realistic scenario, and the third was not run. All reports are in `results/`.

| Commit of the second run | `503` | Not started | Failures, limit 0.1% | Redirects/s, at least 4,995 | p99 ms |
|---|---|---|---|---|---|
| `7dffd35` | 150 | 1,549 | 0.113% | 4,994.3 | 16.97 |
| `877d06a` | 189 | 1,582 | 0.118% | 4,994.1 | 12.39 |
| `4d05976` | 183 | 1,396 | 0.105% | 4,994.7 | 13.96 |

p99 of the realistic scenario stayed below 20 ms in every run, and every `302` was stored. No repetition, which cannot fail the run, had 0.153% to 0.285% of failures in every run of the three attempts.

### Where the long stalls come

They come back at about the same second of the sequence, counted from the date of the report:

| Scenario and run | Second |
|---|---|
| No repetition, run 1 | 936 to 939 |
| Realistic, run 2 (the one that fails) | 129, 128 and 134 in the attempts, 158 in the diagnosis run |
| No repetition, run 2 | about 793 (all three attempts) |

So they seem to follow the volume stored, or the time since the start.

### From the stall to the failures

Calls to `redis-cache` time out (50 ms), 10 failures in a row open the circuit breaker, every lookup then goes to PostgreSQL through 10 connections, and the limit of 100 concurrent reads answers the excess with `503`. Meanwhile the 500 virtual users of k6 stay busy, so requests are not started. Both kinds count as failures.

### What the data shows around them

**Diagnosis run** (`f050e87`, its reports not committed, PostgreSQL logging autovacuum, checkpoints and lock waits, samples once a second). Run 1 passed, and the realistic scenario of run 2 had 0.121% of failures.

- Each of the three expensive autovacuums of `access_events` (3.5 to 4.7 s, 7,000 to 14,000 pages read, 56 to 86 MB of WAL) was followed 9 to 22 s later by a burst of `503`: 74, 329 and 283, which is 686 of the 779 of the run. The eight cheap ones (under 0.5 s) had none. The expensive ones come once the table is much larger than `shared_buffers` (128 MB), triggered by the rows inserted.
- At the bursts the compression workers of btrfs were busy, CPU pressure went to 52 to 79%. `redis-state` logged `Slow command off-CPU (starvation)` at the three bursts, but also many times away from them. `redis-cache`, whose timeouts start the chain, logged it three times in the run: 11 s before the second burst, at the third, and once with no burst. The machine was already at about 4.5 cores and 98 to 100 °C.
- Not the cause by themselves: a checkpoint (9 started, most without a burst), the rewrite of the append-only file of `redis-state`, lock waits, pauses of the Go garbage collector, and the container logs, which were not compressed.

**Last run** (`4d05976`, the burst at second 134). Dirty memory reached 230 MB, was flushed at 114 MB/s and CPU pressure went from about 20% to 67%. A time checkpoint (`checkpoint_timeout` 300 s, `max_wal_size` 1 GB) started 0.1 s before. Autovacuum was not logged in this run.

### Tried

| Change | Result |
|---|---|
| Non-blocking container logs (`mode: non-blocking`, 16 MB), one run | Stalled every 31 s as before (149 `503`, 168 not started). No log line lost. Not adopted |
| Compression off for the logs | The 31 s rhythm went away. Adopted, see [above](#compression-of-the-container-logs). Longer stalls remain |
| Compression off for the volumes (`btrfs property set /var/lib/docker/volumes compression none`), in the runs of `4d05976` | No sign of effect: run 1 wrote 8.40 GB against 8.32 GB in run 1 of the diagnosis run, and run 2 still failed. Either it did not reach the files of the volumes or it changes little of what is written. Not part of the procedure, but [maybe still set](#the-setting-of-the-volumes) |
| Breaker failures 1000, two runs of 5 min | No `503` and no opening, 0.039% and 0.026% of failures, all not started |
| Read limit 1000, two runs of 5 min | No `503`, 0.015% and 0.018% of failures. The breaker still opened |
| Breaker pause 100 ms, two runs of 5 min | 0.003% and 0.079% of failures: no clear gain |

The three values of the breaker and of the read limit were measured at `7dffd35`, with the logs compressed, where the present values gave 0.024% to 0.058%. None was tried on a full sequence of two runs, so their effect on the long stalls is unknown. All three stay as they were.

#### The setting of the volumes

It is not part of the procedure, but it **may still be on** in the reference machine. Check it before measuring. To read it:

```sh
sudo btrfs property get /var/lib/docker/volumes compression
```

To undo it:

```sh
sudo btrfs property set /var/lib/docker/volumes compression ""
```

Undoing it affects only files created from then on, so create the volumes again, as the baseline procedure does.

### Not proven

- The mechanism of either stall, and that compression is what takes the CPU: 43 of 46 large flushes of the diagnosis run had no `503`.
- That autovacuum causes the long stalls. Three of three is a strong match in one run, not an experiment that changed it.
- 93 `503` of the diagnosis run fall at no large flush and are unexplained.

### Not tried

The autovacuum, checkpoint and memory settings of PostgreSQL (`shared_buffers` among them), a cooler or faster machine, and two values changed together. To see a stall again, run the full sequence twice on the same volumes, with `log_autovacuum_min_duration=0`, `log_checkpoints=on` and `log_lock_waits=on` given to PostgreSQL by a Compose file outside the repository.
