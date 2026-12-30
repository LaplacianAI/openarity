# brain

The Openarity backend. One Go module, one binary, two listeners.

What it does today, [its API](../../site/content/docs/reference/http-api.md) and
[every setting](../../site/content/docs/platform/configuration.md) are in the
docs — this file is for working on the module itself.

## Build and run

```sh
make run        # sources .env if present, Ctrl-C to shut down gracefully
make build      # compile everything (go build ./..., writes no binary)
```

Requires Go 1.27.5 and a Postgres 14 or newer — 14 is where SQL-standard
function bodies (`RETURN …`) arrived, which `run_spent` uses. Running the tests needs 18,
for a reason that belongs to them and not to the brain; see [the gate](#the-gate).
CI runs the tests against Postgres 18, and the migrations against 14 as well.

`make run` needs a database and a way to authenticate callers. The service
refuses to start with no authentication configured rather than serving an open
API, so the smallest working `.env` is:

```sh
OPENARITY_DEV_TOKEN=letmein
OPENARITY_SUPER_ADMINS=dev
```

`.env.example` documents the rest. Nothing loads it automatically — `make run`
sources it with `set -a`, which is what turns a sourced file into environment.

## The database

```sh
make testdb db=openarity_test    # create the local test database, once per machine

go run ./cmd/brain migrate up    # apply migrations
go run ./cmd/brain migrate down  # roll the last one back
go run ./cmd/brain backfill session-seq  # number sessions' history for their streams; once, after upgrading
```

Migrations are embedded in the binary and applied by it, never by the `goose`
CLI — the CLI reads files from disk while the binary carries its own copy, and
the two drift silently. In Kubernetes it is a Job that completes before the
Deployment rolls.

```sh
make migration name=add_tenants  # scaffold a timestamped migration
```

## The gate

```sh
make check db=postgres    # tidy-check, generate-check, fmt-check, vet, lint, build, cover, vuln
```

Run it before saying anything is done. CI runs the same steps, one by one,
against a Postgres service container, in the `brain` job of
[`.github/workflows/ci.yml`](../../.github/workflows/ci.yml).

**Always pass `db=` when measuring coverage.** Tests that need a database skip
when `BRAIN_TEST_POSTGRES_DSN` is empty, and `db=name` is what sets it. Without
it, `serve`, `migrateUp` and every query read 0% and the total drops from 97.6%
to 77.8% — which looks like a coverage problem and is not one. `make cover`
warns when the variable is unset for exactly this reason.

**The tests need Postgres 18, where the brain needs 14.** The schema tests
assert `SQLSTATE 23001`, and 18 is the first release to raise it — 14 through
17 report the same refusal as a plain foreign key violation, `23503`. The suite
refuses to run below 18 and names the version and the address it reached:

```text
BRAIN_TEST_POSTGRES_DSN points at PostgreSQL 14.17 (Homebrew) on 127.0.0.1:5432.
These tests need 18 or newer: schema_test.go asserts SQLSTATE 23001, and 18 is
the first release that raises it. ...
```

Worth reading rather than skimming, because `db=postgres` defaults to port
5432 — and on a machine with a Postgres installed as well as one in compose,
that is the wrong one. Pass `port=` to reach the compose database.

```sh
make cover db=postgres        # coverage, fails below the threshold
make cover-html db=postgres   # the annotated HTML report
make vuln                     # govulncheck
make fmt                      # apply gofumpt and fix import order
make tools                    # reinstall tooling — rerun after a Go upgrade
```

That skip is also what keeps `make check` useful with nothing running: on a
machine with no Postgres, the database tests skip rather than fail.

## Generated code

`internal/store/db` is generated from the migrations and
`internal/store/queries/*.sql` by [sqlc](https://sqlc.dev), and is
**committed**.

```sh
make generate         # regenerate
make generate-check   # regenerate and fail if the committed copy differs
```

Never edit a generated file, and never hand-write a `pool.Query` outside that
package.

## The API contract

`api/openapi.yaml` is **hand-written**, not generated from code. It is the
contract the CLI's client is generated from, and it is reviewed as a diff — a
change to what callers may rely on should be as hard to sneak past review as a
migration.

A test fails when the spec and the registered routes disagree, so a new
endpoint cannot land undocumented.

## Layout

```text
cmd/brain/           main(), argument parsing, the serve and migrate roles
internal/config/     configuration: load, validate, redact
internal/server/     the two listeners; mounts Routers
internal/middleware/ request logging, authentication, user resolution
internal/auth/       token in, Principal out — no database
internal/authz/      Can, CanInAnyTeam, the five scopes, the route table
internal/api/        Router, WriteJSON, DecodeJSON, Page
  <domain>/          one package per domain, each its own Router
internal/store/      Postgres: pool, migrations, queries
  migrations/        goose .sql files, embedded into the binary
  rbac.json          the permissions, roles and route mappings we ship
```

One binary. If a worker appears it becomes an argument (`brain worker`), not a
second `cmd/` — two binaries means every dependency bump is two images that can
drift.

`cmd/brain` is the composition root and the only place that knows every
dependency. `internal/server` never learns what Postgres is; `internal/api` will
never learn what a port is.

## Conventions and decisions

`AGENTS.md` holds the house style, the layout rationale, and the decisions worth
not relitigating. `.agents/skills/` holds the step-by-step guides for adding an
environment variable, a route, a middleware, a migration or a query.
