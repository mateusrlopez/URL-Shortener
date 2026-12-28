# URL Shortener

A URL shortener built as a **local scale lab**: a place to study software architecture and the orchestration of AI agents. It is not a product. It has no users and no public deployment.

With an account, verified by email, you can create short links with a random key or an alias of your choice, give them an expiration, deactivate them, and see the visits of each one.

It is made of a Go modular monolith, a React web app, PostgreSQL, two Redis instances and NGINX.

![A short link is created with the alias summer-sale, copied and opened, and then its visits are seen in the web app](docs/images/demo.gif)

*Recorded in the running app, inside a drawn browser window. The account, the links and their dates, the destination page and the earlier visits are made up.*

## What it is not

- **It runs on one machine.** There is no deployment, and the credentials and secrets in the repository are development values. The two Go instances test shared state and the loss of a process, not capacity.
- **It leaves many things out on purpose**, such as an admin panel, account deletion, rate limiting of redirects and monitoring dashboards: see [Out of scope](docs/requirements.md#out-of-scope) and [Accepted limitations](docs/requirements.md#accepted-limitations).
- **It stores the full IP address of each visit**, which is personal data, although it only shows a masked one. A real deployment would need a legal basis and more: see [ADR 0005](docs/adr/0005-event-model-privacy.md).

## Start it

You need:

- Git
- Docker, with the Compose plugin (`docker compose`), and access to it without `sudo`
- GNU Make

It was tried on Linux, with Docker 29.10.2, Compose 5.8.1 and Make 4.4.1. Go and Node are not needed to run it: everything is built in containers, and the first build downloads images and dependencies.

```sh
git clone https://github.com/mateusrlopez/URL-Shortener.git
cd URL-Shortener
make up
```

`make up` builds the images, runs the database migrations and returns when every service is healthy.

## Use it

| Address | What is there |
|---|---|
| http://app.localhost:8080 | The web app |
| http://localhost:8025 | Mailpit, where every email of the app arrives. No email leaves your machine |
| `http://s.localhost:8080/...` | The short links |

1. Open the web app and create an account. Any email address does, such as `ana@mail.example`.
2. Open Mailpit and follow the link in the verification email.
3. Log in, create a link, and open its short address.
4. Open the link in the web app to see the visit. Reload the page if it is not there yet.

Browsers resolve `*.localhost` to your own machine. A tool that does not needs the `Host` header. It was tried in Chromium only.

**If a port is taken**, choose others in the shell where you run the commands. The short links and the links in the emails follow the port.

```sh
export NGINX_PORT=8081 MAILPIT_PORT=8026
make up
```

A second copy on the same machine also needs its own `COMPOSE_PROJECT_NAME`, or it shares the containers and the data of the first. The other settings that the shell can change are listed at the top of [deploy/compose.yaml](deploy/compose.yaml).

**Seed.** `make seed` adds 100,000 links, made for the load test. They belong to no account, so they do not appear in the web app, but they redirect. This is the first one:

```sh
curl -I http://s.localhost:8080/1DJcy1p
```

**Stop it** with `make down`, which keeps the data. To delete the data too:

```sh
docker compose -f deploy/compose.yaml down --volumes
```

## How it is built

```mermaid
flowchart LR
    B[Browser] --> N[NGINX]
    N -->|web app| W[React files]
    N -->|API and short links| G[Go, two instances]
    G --> RC[(redis-cache)]
    G --> RS[(redis-state)]
    G --> P[(PostgreSQL)]
    G --> M[Mailpit]
```

- **A redirect:** NGINX passes `GET /{key}` to one of the instances. It takes the link from `redis-cache`, or from PostgreSQL if it is not there, and answers `302`.
- **Its event:** the instance puts the visit in a buffer in memory, never making the redirect wait. A batch goes to a stream in `redis-state`, and a consumer stores it in PostgreSQL, where the metrics are read from.

Modules, flows and what happens when a component fails are in [the architecture](docs/architecture.md).

## Develop and test

Besides Docker and Make, you need [Go](server/go.mod) 1.27.5, [Node](web/package.json) 26.15.1 with npm, and a C compiler, which the Go race detector uses.

| Command | What it does |
|---|---|
| `make check` | Lint, types and tests of the server, the web app and the scripts. Needs Docker |
| `make test` | The tests only. Needs Docker |
| `make generate` | Regenerates code from the API contract and the SQL |
| `make up`, `make down` | Start and stop the environment |
| `make seed` | Adds the 100,000 links to the running environment |
| `make e2e` | End-to-end tests in a browser, see below |
| `make failures` | Stops each component in turn and checks what still works. It disrupts the running environment: see [failure tests](load/failures/README.md) |
| `make load` | Load test of the seeded environment. Run it alone: see [load test](load/README.md) |

The end-to-end tests run against the running environment, on the ports set in the shell. They send more authentication requests than the default limit allows, so start it with a higher one. The browser is installed once:

```sh
npm --prefix web ci --ignore-scripts
npm --prefix web exec playwright install chromium
RATE_LIMIT_AUTH_REQUESTS=1000 make up
make e2e
```

Chromium also needs some system libraries. If it does not start, install them for your distribution: [the CI workflow](.github/workflows/ci.yml) shows how it is done on Ubuntu.

CI runs `make check`, checks that the generated code is current and runs `make e2e`. The failure and load tests never run in CI.

Agents that make mockups or review screens use the `frontend-design` skill, from the official plugins of Claude Code. It is not needed to run or test the project:

```sh
claude plugin install frontend-design@claude-plugins-official
```

## Load target

On a reference laptop, the target is 5,000 redirects per second with p99 below 20 ms, with limits on failures and on lost events: see [the criteria](docs/requirements.md#load-lod).

**It was met in three consecutive full runs on 2026-12-27.** That is one sequence on one machine, on one day, with up to about 14.85 million events stored, and the cause of a stall that made earlier runs miss it is not proven. See [the state of the target](load/README.md#state-of-the-target).

## Documents

| Document | What it holds |
|---|---|
| [Requirements](docs/requirements.md) | Acceptance criteria and what is out of scope |
| [Architecture](docs/architecture.md) | Modules, flows, data and failure behavior |
| [Design](docs/design.md) | Look and behavior of the web app |
| [ADRs](docs/adr/) | The reasons behind the decisions |
| [Plan](docs/plan.md) | The slices the project was built in |
| [API](api/openapi.yaml) | The contract of the API |
| [AGENTS.md](AGENTS.md) | The rules for the agents that wrote it |
