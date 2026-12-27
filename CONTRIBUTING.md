# Contributing to Openarity

Thanks for taking the time. This document is short on purpose — most of it is
the path to running one command, `make check`, which is what CI runs.

Openarity is early. The design still moves. **For anything larger than a bug
fix, open an issue first** — it saves you building against something that is
about to change.

## Prerequisites

| Tool     | Version | Notes                                                  |
| -------- | ------- | ------------------------------------------------------ |
| Go       | 1.27.5  | pinned by `go.work` and each app's `go.mod`; `sdk/agent` asks its users for 1.26.12 only |
| make     | any     |                                                        |
| Node     | 24      | the dashboard only; CI runs 24                         |
| Postgres | 14+     | optional — database tests skip without one; CI runs 18 (14 for migrations) |

## Getting set up

```sh
git clone https://github.com/LaplacianAI/openarity
cd openarity/apps/brain
make tools
make check

cd ../cli
make tools
make check

cd ../../sdk/agent
make tools
make check

cd ../stream
make tools
make check
```

Each module installs its own tooling, because each pins its own versions. The
brain needs `golangci-lint`, `govulncheck`, `gopls` and `goose`; the CLI needs
`golangci-lint`, `govulncheck` and `oapi-codegen`; `sdk/agent` and `sdk/stream`
need the first two and nothing else. Rerun `make tools` after a Go
upgrade — anything installed with `go install` is compiled against the Go
present at the time, and breaks with a version-mismatch error until reinstalled.

`make` on its own lists every target.

## Repository layout

```text
apps/brain/        the Go backend
apps/cli/          oa, the command-line client
apps/device/       the app for people's own computers; not released yet
apps/dashboard/    the web dashboard, built into the brain and served at /ui
sdk/agent/         the agent loop, as a library
  examples/        runnable agents; `make example` runs every one of them
sdk/stream/        a conversation as resumable server-sent events, as a library
site/              the documentation site, built with Zensical and published
                   to https://laplacianai.github.io/openarity
deployment/        manifests
go.work            ties every Go module in the repository together
```

Each app is **its own Go module**, tied together by `go.work` at the root, and
so is `sdk/agent` — being a separate module is what makes it unable to import
`apps/brain/internal`, which is the rule that keeps an agent loop from
persisting or authorising anything. Run `make` from inside the module
directory, not from the repository root. `go build
./...` at the root builds every Go module in the workspace and ignores
directories with no Go files, so the dashboard's toolchain never collides with
Go's.

## Before you open a pull request

Run the gate in every module you touched.

```sh
cd apps/brain && make check db=postgres
cd apps/cli   && make check
cd apps/device && make check
cd apps/dashboard && make deps && make check
cd sdk/agent  && make check
cd sdk/stream && make check
cd site       && make check
```

That is `tidy-check`, `generate-check`, `fmt-check`, `vet`, `lint`, `build` and
the tests — the same steps `.github/workflows/ci.yml` runs, in the same order,
as jobs named `brain`, `cli`, `device`, `dashboard` and `sdk`. CI adds `cover` and `vuln`
on top for the Go modules. If it passes locally it passes there.

The dashboard's `make check` is its formatting, lint, types, tests with
coverage (minimums in `vite.config.ts`), build, and `npm audit`, which fails on
any high or critical advisory, dev dependencies included.

`sdk/agent` has one step the others do not: `boundary`, which fails if a pattern
or the core package links a provider SDK. Everything outside that module
arrives through an interface, and nothing but this check stops somebody
importing `openai-go` for one convenient type and making `ModelClient`
decorative. `sdk/stream` has a `boundary` of its own: the `stream` package links
only the standard library, so a client that reads the stream never gets the
agent SDK with it. Its checks run as the last step of the `sdk` job.

Adding a reasoning pattern or a runnable example there has a skill each:
`sdk/agent/.agents/skills/add-a-pattern` and `.../add-an-example`. Both record
traps that cost a debugging session the first time — dispatching a tool call
from a turn that was truncated at `MaxTokens`, and a stub gateway that repeats
its usage on every chunk so the run reports five times the tokens it spent.

`site` needs [uv](https://docs.astral.sh/uv/) and Go: `uvx` fetches Zensical at
the version the Makefile pins, so nothing is installed into the system.
`make serve` renders at `http://localhost:8000` as you write, and `make check`
compiles every Go program the documentation quotes against the working tree —
a rename in `sdk/agent` fails there rather than publishing a page that cannot
compile.

Run the brain's **with a database**. The coverage floor is 70%, and with the
Postgres tests skipping the suite lands close enough to it that an unrelated
change can trip it. The CLI needs nothing running.

Run `make fmt` to apply formatting rather than fixing it by hand — the project
uses `gofumpt` and `gci`, and both are enforced.

## Tests that need a database

Tests that talk to Postgres read `BRAIN_TEST_POSTGRES_DSN` and **skip** when it
is unset, so `make check` stays useful with nothing running.

Point them at a database by passing its name:

```sh
make testdb db=openarity_test           # once per machine
make check  db=openarity_test
make cover-html db=openarity_test       # the annotated report
```

The database has to exist; `make testdb` creates it. Each test then makes its
own schema inside it and drops it afterwards, so a throwaway database is safe
and one database serves the whole suite.

To skip that step entirely, point at the `postgres` database every server
already has:

```sh
make check db=postgres
```

`db=` alone leaves `port` at 5432, so on a machine with Postgres installed
*and* Postgres in compose it reaches the installed one. That has cost real
hours here — see the version floor below.

`host`, `port`, `user` and `sslmode` all have defaults and take overrides —
`make check db=brain host=10.0.0.5 port=5433 user=alice`. Only `db` is
required, and passing it is what switches these tests on. Exporting
`BRAIN_TEST_POSTGRES_DSN` yourself works too.

There is deliberately no default database. The skip triggers on the variable
being *empty*, not on the server being unreachable — so a default would turn
"no Postgres installed" from a skip into a wall of failures.

CI always sets it from a Postgres service container, so these tests always run
there. Each test creates its own schema and drops it afterwards, so pointing
this at a scratch database is safe.

### The tests need Postgres 18; the brain needs 14

Two floors, and only one of them is about the product.

The brain needs **14**, because `run_spent` in
`20261128090000_run_cached_tokens.sql` writes its body as `RETURN …`, without
quotes, and 14 is where that became valid. Every migration applies and rolls
back cleanly on 14, and 13 stops at that one with `SQLSTATE 42601`. (13 is
also where `gen_random_uuid()`, which the first migration calls, became
built-in, so 12 fails sooner, with `SQLSTATE 42883`.)

The tests need **18**, because `schema_test.go` asserts `SQLSTATE 23001` for an
`ON DELETE RESTRICT` refusal, and 18 is the first release that raises it. Every
version from 14 to 17 reports the same refusal as `23503`, a plain foreign key
violation. Nothing in `internal/api` reads a code that moved — the only one
production matches on is `23505` — so this floor is the test suite's alone.

`internal/store` refuses to run below it, before any test, naming the version
*and the address it reached*:

```text
BRAIN_TEST_POSTGRES_DSN points at PostgreSQL 14.17 (Homebrew) on 127.0.0.1:5432.
These tests need 18 or newer: schema_test.go asserts SQLSTATE 23001, and 18 is
the first release that raises it. The brain itself runs on 14 or newer — this
floor belongs to the test suite, not to the product.
If a compose database is up, this is probably not it. Try:
    make check db=openarity_test port=15432
```

It names the address because the failure it exists for was not a wrong
assertion but a green run against a database nobody meant to use. It fails
rather than skipping for the same reason: a skip would have been the same
silence in a different colour.

New database tests should follow `apps/brain/.agents/skills/test-with-postgres`.

## Tests that need a secret store

The same shape, with two variables instead of one. Tests that talk to OpenBao
read `BRAIN_TEST_SECRETS_ADDR` and `BRAIN_TEST_SECRETS_TOKEN`, and **skip**
when either is unset:

```sh
docker run -d --name openbao -p 8200:8200 \
  -e BAO_DEV_ROOT_TOKEN_ID=dev-root \
  -e BAO_DEV_LISTEN_ADDRESS=0.0.0.0:8200 \
  openbao/openbao:2.6.2

export BRAIN_TEST_SECRETS_ADDR=http://127.0.0.1:8200
export BRAIN_TEST_SECRETS_TOKEN=dev-root
```

Both `BAO_` names matter. `VAULT_DEV_ROOT_TOKEN_ID` leaves the server running
with a randomly generated root token, so the tests fail with 403 instead of
skipping; and without `BAO_DEV_LISTEN_ADDRESS` the dev listener binds loopback
*inside* the container and the port mapping reaches nothing.

The token is a root token, and the tests use it only to set up the AppRole and
policy the store under test then authenticates with — the store itself never
sees it. Dev mode keeps everything in memory, so a restart is a clean slate.

`deployment/docker-compose.yml` runs the same thing as a service if you would
rather not manage the container by hand. CI runs an OpenBao service container,
so these tests always run there.

## Tests that need a graph

The same shape again. Tests in `apps/brain/internal/graph` read
`BRAIN_TEST_FALKOR_URL` and **skip** when it is unset:

```sh
make check db=openarity_test falkor=redis://127.0.0.1:6380   # the compose FalkorDB
```

Each test makes a graph of its own, named `team:<a random id>`, and drops it
afterwards, so they run in parallel and the compose instance is safe to point
them at. For a throwaway one instead:

```sh
docker run -d --name falkordb -p 6380:6379 \
  -e REDIS_ARGS="--appendonly yes --appendfsync always" \
  falkordb/falkordb:v4.20.6
```

Use the pinned version rather than `latest`. The graph client depends on what
this version does with things it could have refused — a vector of the wrong
width, an edge to a node that is not there — and its tests are what would
notice a release that changed one.


## Tests that need an object store

The same shape again. Tests in `internal/objects/s3` read
`BRAIN_TEST_S3_ENDPOINT` and **skip** when it is unset;
`BRAIN_TEST_S3_BUCKET`, `BRAIN_TEST_S3_ACCESS_KEY` and
`BRAIN_TEST_S3_SECRET_KEY` fill in the rest.

```sh
cd deployment && make objects   # SeaweedFS on 19000, bucket created
```

It prints the four exports. 19000 rather than the gateway's own 8333, so it
sits with the stack's other 1-prefixed ports and every overlay can run at once.

The other two object backends need nothing: `inmemory` and `filesystem` are
tested with a `t.TempDir()` and always run. Only the S3 adapter has a belief
about somebody else's API to check, and the belief worth checking is what a
real store returns for a key that is not there — AWS answers with a typed
`NoSuchKey`, several clones answer with a bare 404, and a stub can assert
neither.

## Running the server

Ports and addresses all have working defaults, and they match what
`deployment/docker-compose.yml` publishes. Authentication does not — the brain
refuses to start with no way to identify a caller, so a bare run exits 1:

```sh
cd apps/brain
cp .env.example .env
make run
```

`make run` sources `.env` when it exists; nothing in the code reads it, because
configuration is environment-only by decision. The file is gitignored, so a
local token never reaches a branch.

Configuration is prefixed with `OPENARITY_` and can also be passed inline:

```sh
OPENARITY_LOG_LEVEL=debug OPENARITY_API_BIND=127.0.0.1:8080 make run
```

A setting present in `.env` wins over one passed that way — the file is
sourced after make already has its environment. Comment the line out in `.env`
rather than fighting it.

`internal/config/config.go` is the full list. Adding a setting is documented in
`apps/brain/.agents/skills/add-env-var`.

## Queries

SQL lives in `internal/store/queries/*.sql`. The Go that runs it is generated
by [sqlc](https://sqlc.dev) into `internal/store/db` and **committed** — never
edited by hand.

```sql
-- name: GetTeam :one
SELECT * FROM teams WHERE id = $1;
```

```sh
make generate
```

`:one` returns a row, `:many` a slice, `:exec` only an error. sqlc reads the
schema straight from the goose migrations, so there is no second copy to keep
in sync.

CI runs `make generate-check`, which regenerates and fails if the result
differs from what is committed. Change a query, run `make generate`, commit
both files together.

Writes that must all succeed or all fail go through `Store.InTx`, which hands
the callback a `*db.Queries` bound to the transaction.

## Migrations

```sh
cd apps/brain
make migration name=add_teams
```

Migrations are timestamped, applied with `brain migrate up`, and rolled back
with `brain migrate down` — never with the `goose` CLI, which does not take the
same advisory lock.

**Never edit a migration that has already been applied anywhere.** Write a new
one. Always write the `Down`. `apps/brain/.agents/skills/write-migration`
covers locking, expand–contract changes and batched backfills.

## Working on the CLI

`oa` needs no database and no services. Its gate is one command:

```sh
cd apps/cli
make check
make install    # put oa on your PATH to try it
```

`internal/client/client.gen.go` is generated from `apps/brain/api/openapi.yaml`
by [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) and
**committed** — never edited by hand.

```sh
make generate
```

CI runs `make generate-check`, which regenerates and fails if the result
differs from what is committed. That is the job that catches a spec change
landing in the brain without the client being rebuilt: change an endpoint, run
`make generate` in `apps/cli`, and commit both modules together.

Coverage there excludes `internal/client`. It is roughly two thousand generated
lines nobody wrote, so counting it measures oapi-codegen rather than the module.

Adding a command, a setting or an output format is documented in
`apps/cli/.agents/skills/`.

## Branches and pull requests

`main` is protected: no direct pushes, no force-pushes, and CI must pass.

1. Branch off `main` — `feat/…`, `fix/…`, `docs/…`, `chore/…`
2. Push and open a pull request against `main`
3. CI runs on every push to the branch
4. Pull requests are squash-merged, so the **pull request title becomes the
   commit subject** — write it as a real commit message
5. Branches are deleted automatically on merge

## Commit messages

[Conventional Commits](https://www.conventionalcommits.org), scoped by app:

```text
feat(brain): serve the API and webhook listeners
feat(cli): contexts, and settings that say where they came from
fix(brain): close the pool when migrate fails
docs(cli): record why the dev token never leaves loopback
chore: bump checkout and setup-go to v7
```

Types in use: `feat`, `fix`, `docs`, `chore`, `refactor`, `test`, `ci`.

Subject in the imperative, no trailing period, under about 72 characters. Put
*why* in the body — the diff already shows *what*.

There is no CLA and no sign-off requirement.

## Coding agents

Instructions are in `AGENTS.md` at the repo root and in `apps/brain`,
`apps/brain/internal/gateway`, `apps/cli`, `apps/device` and `apps/dashboard`; each has a
one-line `CLAUDE.md` beside it that imports it with `@AGENTS.md`. Skills are in
`.agents/skills/<name>/SKILL.md` at the root and in `apps/brain`, `apps/cli`,
`apps/dashboard` and `sdk/agent`. The `.claude/skills/<name>` entries beside
them are symlinks to those folders, which is how Claude Code finds them; Codex
and OpenCode read `.agents/skills` directly. Start the agent in the app's
directory to get that app's instructions and skills.

On Windows, git checks symlinks out as plain files unless Developer Mode is on
and `core.symlinks` is true. Without that, Claude Code does not see the skills;
Codex and OpenCode still do.

## Releasing `sdk/agent` and `sdk/stream`

`sdk/agent` and `sdk/stream` are the modules anyone installs from here. Each is
released on its own, and each is a module in a subdirectory, so **the tag
carries the path**: `sdk/agent/v0.3.0`, `sdk/stream/v0.1.0`. A bare `v0.2.0` tags the
repository root, which has no `go.mod` and which nobody imports; `go get` would
keep resolving a pseudo-version and nothing would say why.

First, a pull request that moves the version everywhere it is stated: the root
`README.md`, `sdk/agent/README.md`, `site/content/docs/agent-sdk/install.md`,
and the client version `tools/mcp` sends to every MCP server
(`sdk/agent/tools/mcp/mcp.go`). Merged later, the docs tell people to pin
something older than what `@latest` gives them.

Once it has merged and `ci` has passed on main, tag the merge commit with the
release notes as the tag's message, and push it. The message's first line is
the version (`sdk/agent v0.2.0`); the notes are everything below it:

```sh
git switch main && git pull
git tag -a sdk/agent/v0.2.0 -F notes.md
git push origin sdk/agent/v0.2.0
```

`sdk/stream` is tagged the same way.

[`release-sdk`](.github/workflows/release-sdk.yml) does the rest. It refuses a
tag that is not `sdk/agent/vMAJOR.MINOR.PATCH` or `sdk/stream/vMAJOR.MINOR.PATCH`, is lightweight or has no
notes below its first line, is not on main, or names a commit `ci` did not pass on. Then it
publishes the GitHub release with the tag's message as its notes, and asks the
Go module proxy for the version, which is what makes `go get` and pkg.go.dev see
it at once.

Choose the number with `gorelease`, which compares the module with its last
tag and says whether anything is incompatible:

```sh
cd sdk/agent
go run golang.org/x/exp/cmd/gorelease@latest -base=v0.1.0
```

**A published version is immutable.** Once the proxy has served it, moving the
tag does not move the module — the original bytes keep being served, and anyone
who fetched the first one starts seeing checksum mismatches. Never re-tag a
number that has been fetched; release the next one.

While the module is `v0`, nothing about the API is promised. Say what changed in
the release notes anyway; `v0` is a licence to break things, not to do it
quietly.

## Reporting bugs and security issues

Bugs go in [issues](https://github.com/LaplacianAI/openarity/issues).

**Security vulnerabilities do not.** See [SECURITY.md](SECURITY.md).

## Code of conduct

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md). By taking
part you agree to uphold it.
