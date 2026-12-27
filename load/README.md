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

**Alone, it did not make a run pass.** With only this setting, full runs still missed the target: see [Known limit](#known-limit).

**The report does not record this setting.** Runs with and without it are not comparable, even when `compare.js` does not say so. The reports of `7dffd35` were made with the logs compressed, and those of `877d06a`, `4d05976` and `cf257ba` without.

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

The long stall of the [known limit](#known-limit) came with millions of events stored. This procedure starts from them, so that one run takes about 10 minutes and every run starts from the same state. It was made to compare settings of PostgreSQL, and it is not the acceptance test.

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
| The last 450,000 stored after the vacuum of the table | With the [former settings](#seeing-the-stall-again), a large autovacuum of the events becomes due during the measured window, as in the second run of a sequence |
| `link_totals` added in the statement that stores the events | It agrees with them, as the server keeps it |
| A checkpoint, then a clean stop | No run starts with dirty pages or with a checkpoint under way. The statistics that autovacuum decides with are kept |

`ROWS` and `BACKLOG` change the two numbers. The events carry dates of today in UTC, so a state whose events are of another day cannot be restored: fill again. The copy is in the volume `<project>_postgres-saved`, which `down --volumes` does not remove: `docker volume rm` does.

`save` and `restore` work only on the data volume that Compose made, so after `down --volumes` run `make up` before `restore`. A volume made by anything else would be left by the next `down --volumes`, with its events: both commands stop and say how to delete it.

### What it shows with the present settings

The `BACKLOG` was chosen for the former settings of PostgreSQL. With the present ones it brings no large vacuum into the window: the 450,000 rows are more than the threshold of 200,000, so they are vacuumed as soon as the restored environment starts (2.5 s in the measurements). Wait for that before the run. In the window there is then a vacuum of the events each minute, of 0.4 s at most. So the procedure now shows that the redirect holds with small vacuums, not how it takes a large one.

The two runs that showed this restored a state saved with the former settings. A state filled with the present ones, where autovacuum can reach the backlog during the fill, was not tried.

### Seeing the stall again

The former values come from a Compose file of your own, outside the repository:

```yaml
services:
  postgres:
    command: ["postgres", "-c", "shared_buffers=128MB", "-c", "autovacuum_vacuum_insert_threshold=1000", "-c", "autovacuum_vacuum_insert_scale_factor=0.2"]
```

Follow the procedure above with two changes. Before the fill, after `make up`, apply the file: the fill must run with these values too, as with the present ones autovacuum takes the backlog before it is saved. After `restore`, **do not run `make up`**: start directly with the file, so that PostgreSQL never runs with the present values over the backlog. The images are already built by then.

```sh
docker compose -f deploy/compose.yaml -f <file> up --detach --wait
```

Use `node load/run.js`, not `make load`, which would bring the present values back. Before the run, check the values with `SHOW shared_buffers` and the other two, and that the backlog is still there: this must give 450,000 for the partition of today.

```sh
docker compose -f deploy/compose.yaml exec -T postgres psql -U shortener -d shortener -c \
  "SELECT relname, n_ins_since_vacuum FROM pg_stat_user_tables WHERE relname LIKE 'access_events_%' AND n_live_tup > 0"
```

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

## State of the target

**AC-LOD-01, AC-LOD-02 and AC-LOD-03 were met in three consecutive full runs** on 2026-12-27, on the reference machine, at commit `cf257ba`, on one set of containers and volumes, seeded once.

| Run | Redirects/s, at least 4,995 | p99 ms, below 20 | `503` | Not started | Events not stored | Events stored at the start |
|---|---|---|---|---|---|---|
| [1st](results/2026-12-27T132213Z-cf257ba.md) | 5,000.0 | 9.04 | 0 | 0 | 0 | 0 |
| [2nd](results/2026-12-27T134229Z-cf257ba.md) | 5,000.0 | 7.69 | 0 | 0 | 0 | 4,950,104 |
| [3rd](results/2026-12-27T140340Z-cf257ba.md) | 5,000.0 | 8.74 | 0 | 0 | 0 | 9,900,185 |

The table is the realistic scenario. The other two cannot fail the run: in the single link, the 2nd and 3rd runs had 28 and 30 requests not started. In no repetition, p99 was 18.7 to 19.9 ms, and the 1st and 3rd runs had 7 and 12 `503`. They were refused by the read limit, with no opening of the breaker. The same runs had 15 and 2 failed cache lookups. Their cause was not looked for.

**How the runs were made:**

- After `make up` and `make seed`, PostgreSQL was given the [logging settings](#logging-the-stall) by a Compose file outside the repository, with the present values repeated. The runs were started with `node load/run.js`, not `make load`. The containers and the volumes stayed the same across the three.
- Each run started with the mains connected, no autovacuum in progress, the CPU at least 90% idle over one minute and a 1-minute load average below 1.5. Idle, the average stayed at 1.24 to 1.32, and in six samples the only waiting task was a kernel worker of the display driver. That the worker is what holds the average up is an inference.
- [Compression of the container logs](#compression-of-the-container-logs) was off.

**What the runs do not show:**

- It is one sequence of three, on one machine, on one day.
- At most about 14.85 million events were stored, at the end of the third run.
- **The cause of the former stall is still not proven.** Three runs without it are evidence, not proof that it cannot come back.

**Against the runs of slice 24.** `compare.js` accepts the reports of `7dffd35`, `877d06a` and `4d05976` as comparable with these: same machine, rate and duration, all full and valid. The code of the server is the same apart from tests. Other things differ: the settings of PostgreSQL ([slice 25](#the-long-stall-slice-25)), its logging, the day and the state of the machine, and for some of those reports the compression of the [logs](#compression-of-the-container-logs) or of the [volumes](#the-setting-of-the-volumes). None of these was isolated in full runs, so the difference cannot be credited to one of them.

## Known limit

**The stall that kept the target from being met has no proven cause.** In slices 24 and 25 it made runs miss AC-LOD-01 and AC-LOD-02. Slice 25 took over the long stall and changed three settings of PostgreSQL, and it did not come in the [three runs that followed](#state-of-the-target). What follows is what was seen and tried before them.

### What failed in slice 24

Three attempts, each with full runs on one commit and one set of volumes, seeded once. The first run of each passed. The second missed the limit of failures in the realistic scenario, and the third was not run. All reports are in `results/`.

| Commit of the second run | `503` | Not started | Failures, limit 0.1% | Redirects/s, at least 4,995 | p99 ms |
|---|---|---|---|---|---|
| `7dffd35` | 150 | 1,549 | 0.113% | 4,994.3 | 16.97 |
| `877d06a` | 189 | 1,582 | 0.118% | 4,994.1 | 12.39 |
| `4d05976` | 183 | 1,396 | 0.105% | 4,994.7 | 13.96 |

p99 of the realistic scenario stayed below 20 ms in every run, and every `302` was stored. No repetition, which cannot fail the run, had 0.153% to 0.285% of failures in every run of the three attempts.

### From the stall to the failures

Calls to `redis-cache` time out (50 ms), 10 failures in a row open the circuit breaker, every lookup then goes to PostgreSQL through 10 connections, and the limit of 100 concurrent reads answers the excess with `503`. Meanwhile the 500 virtual users of k6 stay busy, so requests are not started. Both kinds count as failures.

### The long stall (slice 25)

With the [short run](#short-run-with-events-already-stored), the stall came in all five runs with the former settings, and in neither of the two with the present ones. Each run is 30 s of warm-up and 5 min of the realistic scenario, from the same saved state, in the order below. The reports are not committed.

| Settings | Runs | `503` | Not started | Failures, limit 0.1% | p99 ms |
|---|---|---|---|---|---|
| Former: insert threshold 1,000, scale factor 0.2, `shared_buffers` 128 MB | 1st, 2nd, 5th, 8th, 10th | 361, 1, 170, 174, 361 | 804, 1,819, 1,048, 918, 2,192 | 0.078, 0.121, 0.081, 0.073, 0.170% | 11.9 to 15.6 |
| Insert threshold 200,000 and scale factor 0 alone | 3rd | 38 | 207 | 0.016% | 14.5 |
| `shared_buffers` 1 GB alone | 4th | 62 | 439 | 0.033% | 11.8 |
| `autovacuum_vacuum_cost_delay` 20 ms | 6th | 94 | 403 | 0.033% | 18.0 |
| `max_wal_size` 4 GB, `checkpoint_timeout` 15 min | 7th | 261 | 1,892 | 0.144% | 13.2 |
| **Present:** insert threshold 200,000, scale factor 0, `shared_buffers` 1 GB | 9th, 11th | 0, 0 | 0, 122 | 0.000, 0.008% | 11.2, 10.2 |

- **The cause is not proven.** All 14 groups of `503` began 2 to 31 s after an autovacuum of the events ended. With the present settings the vacuums in the window read no page from outside `shared_buffers`, and there was no group.
- A checkpoint is not needed for the stall: it came with none in the window (7th run). It may still add to it.
- What makes the processes wait after such a vacuum was not tested. The writeback of what it dirtied, compressed by btrfs, is the likely step, but writebacks as large happen many times in a run with no `503`.
- The settings tried alone and not adopted had one run each, so their differences from one another are within what equal runs gave.

**How far this goes:**

- Two runs of 5 minutes, up to 6.6 million rows. The full runs of slice 72 went further: see [State of the target](#state-of-the-target).
- The realistic scenario only: not the single link, not no repetition, not `make load`. Slice 72 ran the three scenarios, also without `make load`.
- With 200,000 as the threshold, alone or together, the rows not yet vacuumed at the start were vacuumed **before the window**, and in the runs with the former settings they were not. So part of the gain could come from that. Against it: the former settings also stalled after their second vacuum, which had nothing to do with those rows.
- The three present values were measured only together.

#### Logging the stall

To tie a stall to a vacuum or a checkpoint, give PostgreSQL the logging settings too, by a Compose file of your own, outside the repository. A `command` replaces the whole one, so it repeats the present values:

```yaml
services:
  postgres:
    command: ["postgres", "-c", "shared_buffers=1GB", "-c", "autovacuum_vacuum_insert_threshold=200000", "-c", "autovacuum_vacuum_insert_scale_factor=0", "-c", "log_autovacuum_min_duration=0", "-c", "log_checkpoints=on", "-c", "log_lock_waits=on"]
```

`make load` brings the environment up without that file, so apply it after `make up` with `docker compose -f deploy/compose.yaml -f <file> up --detach --wait` (it recreates PostgreSQL and keeps the data), and run `node load/run.js`.

### Tried for the short stalls (slice 24)

| Change | Result |
|---|---|
| Non-blocking container logs (`mode: non-blocking`, 16 MB), one run | Stalled every 31 s as before (149 `503`, 168 not started). No log line lost. Not adopted |
| Compression off for the logs | The 31 s rhythm went away. Adopted, see [above](#compression-of-the-container-logs) |
| Compression off for the volumes, in the runs of `4d05976` | No sign of effect: run 1 wrote 8.40 GB against 8.32 GB with compression, and run 2 still failed. Not part of the procedure, see [below](#the-setting-of-the-volumes) |
| Breaker failures 1000, two runs of 5 min | No `503` and no opening, 0.039% and 0.026% of failures, all not started |
| Read limit 1000, two runs of 5 min | No `503`, 0.015% and 0.018% of failures. The breaker still opened |
| Breaker pause 100 ms, two runs of 5 min | 0.003% and 0.079% of failures: no clear gain |

The three values of the breaker and of the read limit were measured at `7dffd35`, with the logs compressed, where the present values gave 0.024% to 0.058%. None was tried on a full sequence of two runs, or with the present settings of PostgreSQL, so their effect on the long stall is unknown. All three stay as they were.

#### The setting of the volumes

Turning compression off for the volumes (`/var/lib/docker/volumes`) is **not part of the procedure**, and on the reference machine it is off: it was undone on 2026-12-26, so the data of the volumes is compressed again. The setting of the [container logs](#compression-of-the-container-logs) is on. The runs of slice 25 were made that way. To read the setting of the volumes:

```sh
sudo btrfs property get /var/lib/docker/volumes compression
```

### Not proven, not tried

- The mechanism of either stall, and that compression is what takes the CPU.
- The present settings from a state with no rows left to vacuum, against the former ones.
- `shared_buffers` between 128 MB and 1 GB, other thresholds, `wal_compression`, the `*_flush_after` settings, a cooler or faster machine.
- The autovacuum that freezes old rows, and crash recovery with the present settings.
