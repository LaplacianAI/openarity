# brain — build and code quality targets.
#
#   make          list targets
#   make check    everything CI runs

GO              ?= go
COVER_PROFILE   := coverage.out
COVER_HTML      := coverage.html
COVER_MIN       := 70
MIGRATIONS_DIR  := internal/store/migrations
GENERATED_DIR   := internal/store/db

# Tool versions. CI runs `make tools`, so these are the only place a version
# is written down — pinning one here pins it everywhere. gopls is the
# exception: it is an editor tool, nothing verifies against it, and a stale
# one is worse than a floating one.
GOLANGCI_VERSION    := v2.15.0
GOVULNCHECK_VERSION := latest
GOOSE_VERSION       := v3.27.3
SQLC_VERSION        := v1.31.1
GOPLS_VERSION       := latest

# The database for tests that need one. Unset means they skip, which is what
# keeps `make check` useful with nothing running — so there is deliberately no
# default: liveDSN only checks that the variable is non-empty, so a default
# would turn "no Postgres" from a skip into a failure.
#
# The database has to exist — `make testdb db=name` creates it, and the tests
# make their own schema inside it. `db=postgres` needs no setup at all.
#
# It has to be Postgres 18 or newer, which the brain itself does not require —
# schema_test.go asserts a SQLSTATE that only 18 raises. internal/store refuses
# an older server by name rather than skipping. Note that `port` defaults to
# 5432 below: if there is a Postgres installed on this machine as well as one
# in compose, `db=postgres` alone reaches the installed one.
#
#   make testdb db=openarity_test     # once per machine
#   make check  db=openarity_test
#   make check  db=postgres           # or just use the database that exists
#   make check  db=openarity_test port=15432    # the compose database
#   make check  db=brain host=10.0.0.5 port=5433 user=alice
#
# Or export BRAIN_TEST_POSTGRES_DSN yourself; anything passed here wins.
db      ?=
host    ?= 127.0.0.1
port    ?= 5432
user    ?= $(USER)
sslmode ?= disable

ifneq ($(db),)
export BRAIN_TEST_POSTGRES_DSN := postgres://$(user)@$(host):$(port)/$(db)?sslmode=$(sslmode)
endif

# The FalkorDB for the graph tests in internal/graph. Unset means they skip,
# for the same reason there is no default database above. Each test makes a
# graph of its own and drops it, so the compose instance is safe to use:
#
#   make check db=openarity_test falkor=redis://127.0.0.1:6380
#
# Or export BRAIN_TEST_FALKOR_URL yourself; anything passed here wins.
falkor ?=

ifneq ($(falkor),)
export BRAIN_TEST_FALKOR_URL := $(falkor)
endif

.DEFAULT_GOAL := help

## help: list available targets
help:
	@grep -hE '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## tools: install the tooling `make check` needs — CI runs this too
tools:
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
	$(GO) install golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION)
	$(GO) install github.com/pressly/goose/v3/cmd/goose@$(GOOSE_VERSION)
	$(GO) install github.com/sqlc-dev/sqlc/cmd/sqlc@$(SQLC_VERSION)
	@echo "installed with $$($(GO) version)"

## tools-editor: install gopls — not needed by CI, rerun after a Go upgrade
tools-editor:
	$(GO) install golang.org/x/tools/gopls@$(GOPLS_VERSION)
	@echo "restart your editor's language server to pick up the new gopls"

## tidy: sync go.mod and go.sum
tidy:
	$(GO) mod tidy

## tidy-check: fail if go.mod or go.sum is out of date
tidy-check:
	$(GO) mod tidy -diff

## fmt: apply gofumpt and fix import order
fmt:
	golangci-lint fmt

## fmt-check: fail if anything is unformatted or imports are out of order
fmt-check:
	golangci-lint fmt --diff

## vet: go vet, the code-mode benchmark's tagged file too, so it never rots
vet:
	$(GO) vet ./...
	$(GO) vet -tags codebench ./internal/runtime/

## lint: run all linters, the code-mode benchmark's tagged file too
lint:
	golangci-lint run
	golangci-lint run --build-tags codebench ./internal/runtime/...

## test: run tests with the race detector
#
# internal/store once migrated a fresh schema for each of its ~500 tests and
# passed go test's 10m default; it now copies one migrated template per test
# (testdb_test.go) and takes about a minute. The timeout stays generous for a
# slow CI runner.
TEST_TIMEOUT ?= 20m

test:
	$(GO) test -race -timeout $(TEST_TIMEOUT) ./...

## cover: run tests and fail below the coverage threshold
#
# -coverpkg=./... so a package exercised from another package's tests is
# credited. Without it the generated sqlc code reports 0% while every one of
# its functions is being called, and the total is wrong by ten points. The
# per-package percentages printed become "of statements in ./..." and are no
# longer meaningful on their own; the total on the last line is the number.
cover:
	@test -n "$$BRAIN_TEST_POSTGRES_DSN" || printf '%s\n%s\n\n' \
	  "warning: BRAIN_TEST_POSTGRES_DSN is unset — every database test will skip" \
	  "         and the coverage below is not the real number. See CONTRIBUTING.md."
	$(GO) test -race -timeout $(TEST_TIMEOUT) -covermode=atomic -coverpkg=./... -coverprofile=$(COVER_PROFILE) ./...
	@$(GO) tool cover -func=$(COVER_PROFILE) | tail -1
	@total=$$($(GO) tool cover -func=$(COVER_PROFILE) | tail -1 | grep -oE '[0-9]+\.[0-9]+'); \
	  awk -v t="$$total" -v m="$(COVER_MIN)" 'BEGIN { \
	    if (t+0 < m+0) { printf "coverage %.1f%% is below the %d%% minimum\n", t, m; exit 1 } \
	    else { printf "coverage %.1f%% meets the %d%% minimum\n", t, m } }'

## cover-html: write and open an HTML coverage report
cover-html: cover
	$(GO) tool cover -html=$(COVER_PROFILE) -o $(COVER_HTML)
	@echo "wrote $(COVER_HTML)"

## bench-code: code mode against ReAct on a real model; spends real tokens
#
#   make bench-code models=a,b [runs=20] [parallel=4] [tasks=T1,T6] [bench_out=codebench] [dry=1]
#
# Needs OPENARITY_LLM_BASE_URL (and OPENARITY_LLM_API_KEY), from the
# environment or .env, as make run reads it. The full benchmark is 7 tasks ×
# 6 arms × runs × models: 1,680 runs at the defaults with two models; dry=1
# says how many it would make, makes none, and needs no gateway. A variable
# given here wins over its CODEBENCH_ setting in .env, and one not given
# leaves that setting be; bench_out alone always has a value, codebench by
# default. Each run is appended to $(bench_out)/runs.jsonl
# as it ends, so running it again resumes; $(bench_out)/report.md is
# written at the end. The stub test that checks its counting runs in make
# check.
bench_out ?= codebench
bench-code:
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; \
	  $(if $(models),CODEBENCH_MODELS="$(models)") $(if $(runs),CODEBENCH_RUNS="$(runs)") \
	  $(if $(parallel),CODEBENCH_PARALLEL="$(parallel)") $(if $(tasks),CODEBENCH_TASKS="$(tasks)") \
	  $(if $(dry),CODEBENCH_DRY="$(dry)") CODEBENCH_OUT="$(abspath $(bench_out))" \
	  $(GO) test -tags codebench -run '^TestCodeBench$$' -timeout 0 -count=1 -v ./internal/runtime/

## vuln: check dependencies for known vulnerabilities
vuln:
	govulncheck ./...

# ---------------------------------------------------------------------------
# The dashboard.
#
# apps/dashboard builds into its own dist/, like any Vite project. Copying it
# here is this file's job rather than the Vite config's: //go:embed cannot
# reach outside the directory of the package that embeds it, so the bundle has
# to live beside ui.go — but that is a fact about Go, and a frontend config
# that encodes it breaks the day somebody moves a Go package.
#
# Deliberately not a prerequisite of build. `go build ./...` has to keep
# working on a machine with no Node, which is what the committed dist/.gitkeep
# and the "not built" page exist for.
DASHBOARD := ../dashboard
UI_DIST   := internal/api/ui/dist

## ui: build the dashboard and copy it into the binary's embedded bundle
ui:
	$(MAKE) -C $(DASHBOARD) deps build
	$(MAKE) ui-embed

## ui-embed: copy an already-built dashboard into the bundle, building nothing
#
# Split from ui so CI does not build the dashboard twice: it runs the
# dashboard's own `make check`, which ends in a build, and then only needs the
# copy. Running `make ui` there would reinstall and rebuild what it just made.
ui-embed:
	@test -f $(DASHBOARD)/dist/index.html || { \
	  echo "$(DASHBOARD)/dist is empty — run 'make ui', or 'make build' in $(DASHBOARD)"; \
	  exit 1; }
	rm -rf $(UI_DIST)
	mkdir -p $(UI_DIST)
	cp -R $(DASHBOARD)/dist/. $(UI_DIST)/
	@touch $(UI_DIST)/.gitkeep
	@echo "embedded $$(find $(UI_DIST) -type f ! -name .gitkeep | wc -l | tr -d ' ') files"

## ui-clean: empty the embedded bundle, leaving the directory embeddable
ui-clean:
	rm -rf $(UI_DIST)
	mkdir -p $(UI_DIST)
	@touch $(UI_DIST)/.gitkeep

## build: compile everything
build:
	$(GO) build ./...

## run: run the server with .env if present, Ctrl-C to shut it down gracefully
#
# `set -a` is what makes the file useful: it exports every assignment that
# follows, and without it they stay shell-local and the process sees nothing.
# Nothing in the code reads .env — config is env-only, by decision — so this
# target is the only thing that turns the file into environment.
#
# A missing .env is not an error. Every setting has a default, and the ones
# that do not have one fail with a message naming them.
run:
	@if [ -f .env ]; then set -a; . ./.env; set +a; fi; exec $(GO) run ./cmd/brain

## generate: run every code generator
#
# An umbrella, deliberately. Today sqlc is the only generator; the OpenAPI
# clients are coming, and when they do `make generate` keeps meaning "make the
# generated code match the source" without anyone having to learn a new target.
generate: generate-sql

## generate-sql: regenerate the sqlc query code from the migrations and queries
generate-sql:
	sqlc generate

## generate-check: fail if the generated code on disk is out of date
#
# Compares against the index rather than HEAD, so newly generated files that
# are staged but not yet committed pass. Against HEAD you could never get a
# green check before the first commit of a new query. CI checks out clean, so
# there anything sqlc rewrites shows up as an unstaged change either way.
generate-check: generate
	@if ! git diff --quiet -- $(GENERATED_DIR) || \
	    [ -n "$$(git ls-files --others --exclude-standard -- $(GENERATED_DIR))" ]; then \
	  echo "generated code is out of date — run 'make generate' and commit the result"; \
	  git --no-pager diff -- $(GENERATED_DIR); \
	  git ls-files --others --exclude-standard -- $(GENERATED_DIR); \
	  exit 1; \
	fi

## testdb: create the local database the tests point at — make testdb db=openarity_test
#
# Only the database. Each test makes its own schema inside it and drops it
# afterwards, so this is a once-per-machine step, and pointing it at a
# throwaway database is safe.
testdb:
	@test -n "$(db)" || { echo "usage: make testdb db=openarity_test"; exit 1; }
	@createdb -h $(host) -p $(port) -U $(user) $(db) 2>/dev/null \
	  && echo "created $(db)" \
	  || echo "$(db) already exists on $(host):$(port)"

## migration: scaffold a timestamped migration — make migration name=add_tenants
migration:
	@test -n "$(name)" || { echo "usage: make migration name=add_tenants"; exit 1; }
	@mkdir -p $(MIGRATIONS_DIR)
	goose -dir $(MIGRATIONS_DIR) create $(name) sql

## check: everything CI runs
check: tidy-check generate-check fmt-check vet lint build cover vuln

## clean: remove build and coverage artefacts
clean:
	rm -f $(COVER_PROFILE) $(COVER_HTML)
	$(GO) clean -testcache

.PHONY: ui ui-embed ui-clean help tools tools-editor testdb tidy tidy-check fmt fmt-check vet lint test cover cover-html vuln bench-code build run generate generate-sql generate-check migration check clean
