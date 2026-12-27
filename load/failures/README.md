# Failure tests

One script stops each component of the running environment in turn and checks the table of [docs/architecture.md](../../docs/architecture.md#failure-behavior), with AC-OPS-01 to AC-OPS-06.

```sh
make failures                                # brings the environment up to date, then everything, about 3 minutes
node load/failures/run.js redis-state        # some of it, on the running environment: the rest counts as not run
make load-test                               # the pure logic, without the environment; part of `make check`
```

`make failures` runs `make up` first, as `make load` does, so that what is confirmed is the code in the tree. It never runs in CI.

It needs Docker and Node, and installs nothing. Project and ports are found as in `make load`, from the Compose configuration, and it holds the same lock, so the two never run at once. The default limits of `deploy/compose.yaml` are enough. **Run it only on a local environment: it stops, kills and pauses its containers.** If the environment is not healthy, or a container is off its network, the script refuses to start and changes nothing.

It prints one line for each check, with its cell or criterion, and at the end the table of the document.

| Exit code | Meaning |
|---|---|
| 0 | Every check confirmed |
| 1 | A check failed or did not run |
| 2 | The script broke, was interrupted, or could not start |

## What it checks

`baseline` checks "Normal" before any failure: redirects, events stored within 2 s, the whole flow of an account, and the shared limits. After each failure, the environment has to be back to that.

| Scenario | What is done | What is checked |
|---|---|---|
| `redis-cache` | Stopped, then started | Redirects read PostgreSQL and the breaker opens. With the table of the links locked, 500 reads at once get 503, the ones over the limit at once. Metrics, management and shared limits as usual. Caching resumes without a restart (AC-OPS-02) |
| `redis-state` | Instances restarted, to empty their counters, then stopped | Redirects as usual. Every event dropped and counted. A login with valid input works. Each instance accepts the limit of each of the 7 authentication routes and of link creation on its own. The shared limits and the events come back. The limits are checked once, after both instances count in redis-state again |
| `postgres` | Stopped, then started | A cached link, by key and by alias, redirects until 5 s after it was read, then 503. Events pile up in the stream and are all stored afterwards. 19 management operations get a server error |
| `mailpit` | Stopped, then started | Redirects and events as usual. The account is created, the email is resent and verifies once Mailpit is back |
| `instance` | Stopped (SIGTERM) and killed (SIGKILL) under about 500 requests/s, half of them GETs of a link; killed with events taken from the stream and with requests in flight; disconnected with requests stuck on it; both replaced by the stand-ins of `deploy/smoke/echo.sh` | No GET or HEAD fails, a POST gets its answer or 502 and is never sent again, the second pass of each domain, the failures of each domain apart, what is lost, and that the instance serves again |

A drop is counted by comparing what was sent, marked by its `Referer`, with what is in `access_events` and what `events_dropped_total` grew. Under load, each GET has a mark of its own: a visit is lost if it has no event, and one that NGINX sent to both instances is one visit, whose second event is allowed only for a GET that the log of NGINX shows as sent twice. The count is taken when every visit has its event, or else when nothing is waiting in the stream and the count has stayed the same for twice the time an event takes to arrive.

Waits are for a condition, with a limit. Where the time is the thing under test, as with the 5 s of the cache, requests are sent across it. The read limit, the breaker pause, the claim time, the batch wait and the two rate limits are read from the running instance.

## What it changes and leaves behind

- Stops, kills, pauses, restarts and disconnects containers, and locks `links` and `access_events` for a few seconds, in transactions that end by themselves. At the end, also after an error or Ctrl-C, every component runs again, on the network. A second Ctrl-C does not cut this short. A process that is killed with SIGKILL restores nothing: run `make up`, and remove `/tmp/load-<project>.lock` and any `<project>-failures-standin-*` container.
- **Removes every rate limit counter** in redis-state, several times. Mailpit loses its messages when it is stopped.
- Leaves accounts `failures-<uuid>@mail.example` with random passwords that are not kept, their links, and their events. `make down` keeps them, `down --volumes` removes them.
- The counters in `/metrics` of the instances start again, because they are restarted.

## What it does not show

- The cap of 100,000 events is not reached: with PostgreSQL down, only 5 s of cached redirects produce events. AC-EVT-07 has its own tests.
- It is not a load test. "Normal" means correct answers, not the latency of the load test, and the read limit is reached with a locked table, not with traffic.
- With PostgreSQL down, only a stop is checked, not a database that hangs or refuses some statements. The same for the other components: they are stopped, not slowed.
- The loss of an instance is shown with one of two. Both hanging at once is not checked: [docs/architecture.md](../../docs/architecture.md#failure-behavior) says what happens.
- The second pass depends on when NGINX reads the DNS again. The experiment repeats until it is seen, up to 8 times, and fails on any GET or HEAD that is not answered.
- The most a killed instance may lose is estimated from the rate and the 100 ms of a batch, with a margin of 300 ms.
