# AGENTS.md

URL shortener rebuilt as a local scale lab: Go modular monolith, React SPA, PostgreSQL, two Redis instances and NGINX.

## Read first

- [Requirements](docs/requirements.md): acceptance criteria and out of scope
- [Architecture](docs/architecture.md): modules, flows and failure behavior
- [Design](docs/design.md): look and behavior of the web app, with its quality rules
- [ADRs](docs/adr/): reasons behind the decisions
- [Plan](docs/plan.md): slices, dependencies and path ownership

## Decisions belong to Mateus

- Agents implement. **Only Mateus decides requirements and architecture.**
- If a document has a gap, a conflict or seems wrong, stop and ask. Do not fill it in.
- Never implement anything listed as out of scope, not even partially.
- A change in requirements or architecture starts in the document, with Mateus's approval, before the code.
- New dependencies not listed in an ADR need approval.

## Commands

`make check`, `make test`, `make up`, `make down`, `make generate`, `make seed`, `make e2e` and `make load` are available.

| Command | Purpose | Slice |
|---|---|---|
| `make check` | Lint, types, tests and generated code. Required before a PR | 01 |
| `make test` | Tests. Needs Docker from slice 06 on | 01 |
| `make up` / `make down` | Start or stop the full environment | 02 |
| `make generate` | Regenerate code from OpenAPI and SQL | 04 |
| `make seed` | Fill the running environment with 100,000 links | 10 |
| `make e2e` | End-to-end tests, against the environment of `make up` | 60 |
| `make load` | Load test. Run alone, never in CI | 11 |

## Conventions

- Everything in the repository is in English.
- A module never accesses another module's tables or creates foreign keys to them.
- Never edit generated code or merged migrations.
- `api/openapi.yaml` only changes in its own slice.
- Integration tests use real PostgreSQL and Redis. Mocks do not replace them.
- Tests of a criterion cite its ID, such as `AC-RED-01`.
- Never log passwords, tokens, cookies or client IPs.
- Conventional Commits, on a `slice/NN-short-name` branch.
- Do not use the code under the `v1-legacy` tag as a reference: it has known bugs.

## Mockups before screens

Before a slice builds a new screen, or changes the layout of an existing one, an agent makes mockups of it:

- With the `frontend-design` skill, in `.claude/skills/`, and based on `docs/design.md`, which wins where they differ
- In desktop and at 360 px, with every state that changes the layout
- Mateus approves them or asks for changes. The implementer starts only after the approval
- What the approval decides beyond `docs/design.md` goes into that document first
- The approved mockups are attached to the PR, never committed, and the reviewer compares the screens with them

## Suggestions for the interface

When a review, a mockup or an agent raises suggestions for the interface, Mateus decides them one at a time:

- One suggestion per message, numbered, such as "3 of 11". The next one comes only after the answer
- Each has the problem, the proposed solution, a preview of both, before and after, and a recommendation with its reason. If no screen changes, the message says so instead of the preview
- Mateus accepts, refuses or asks for something else, which gets a new preview when it changes the look
- The implementer gets all the decisions together, after the last answer. What they change in `docs/design.md` goes into that document before the code

## Roles

- **Implementer:** works on one slice, in its own worktree, changing only the paths it owns.
- **Reviewer:** a different agent. Checks each criterion against the code, not just whether tests pass, and reports without fixing.

## Definition of done

1. The slice's criteria are met and tested
2. `make check` passes locally and CI passes on the PR
3. The PR lists criteria, how they were verified, and anything left undone. If it changes what the web app renders, it also includes screenshots of each affected screen and state:
   - Taken from the running environment, in desktop and mobile widths, with the previous version when the screen already existed
   - Attached to the PR, never committed, and updated when a correction changes the screen
   - With fictitious data only and no visible tokens, because the repository is public
   - Checked by the reviewer against the running app. They do not replace tests
   - If nothing visible changed, the PR says so
4. The reviewer has reported
5. Mateus has approved. Agents never merge
