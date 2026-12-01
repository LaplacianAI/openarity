package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

func TestTheRunsRoutesAreMounted(t *testing.T) {
	t.Parallel()

	routes := servedRoutes(t, config.EnvironmentProduction)
	for _, want := range []string{
		"POST /teams/{id}/runs",
		"GET /teams/{id}/runs/{runID}",
		"GET /teams/{id}/runs/{runID}/events",
		"POST /teams/{id}/runs/{runID}/cancel",
	} {
		if !slices.Contains(routes, want) {
			t.Errorf("%s is not served", want)
		}
	}
}

// freshDatabase is an empty database of the test's own: the tests here run
// the migrate command themselves.
func freshDatabase(t *testing.T) string {
	t.Helper()
	return storetest.Empty(t)
}

func hasDBOSTables(t *testing.T, dsn string) bool {
	t.Helper()

	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(t.Context())) }()

	var exists bool
	if err := conn.QueryRow(t.Context(),
		"SELECT to_regclass('dbos.workflow_status') IS NOT NULL").Scan(&exists); err != nil {
		t.Fatalf("look for DBOS's tables: %v", err)
	}
	return exists
}

// runtimeEnv is a fresh database, not yet migrated, with nothing in the
// environment that would make the worker reach past it.
func runtimeEnv(t *testing.T) (dsn, apiBind string) {
	t.Helper()

	dsn, apiBind = freshDatabase(t), freeAddr(t)
	baseServeEnv(t, dsn, apiBind)
	t.Setenv("OPENARITY_ENVIRONMENT", "development")
	t.Setenv("OPENARITY_SECRETS_BACKEND", "static")
	t.Setenv("OPENARITY_OBJECTS_BACKEND", "memory")
	t.Setenv("OPENARITY_EMBEDDING_MODEL", "")
	return dsn, apiBind
}

func stopped(t *testing.T, role string, done <-chan error, log *syncBuffer) {
	t.Helper()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("%s after a clean shutdown = %v\n%s", role, err, log.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("%s never returned after the context was cancelled", role)
	}
}

// DBOS migrates its own tables and takes no lock to do it, so two processes
// starting together on a database it has never seen both run the CREATEs and
// one dies on a duplicate type. The migrate Job runs before anything else, so
// it creates them, and serve and the workers only ever find them current.
func TestMigrateUpCreatesTheDurableRuntimesTables(t *testing.T) {
	dsn, _ := runtimeEnv(t)
	if hasDBOSTables(t, dsn) {
		t.Fatal("the fresh database already has DBOS's tables, so this test proves nothing")
	}

	mustMigrate(t)

	if !hasDBOSTables(t, dsn) {
		t.Error("migrate up finished and DBOS's tables are not there")
	}
}

// A deploy rolls the API and the workers at once, after the migrate Job.
// Neither may fail because the other started first.
func TestServeAndAWorkerStartingTogetherDoNotFightOverDBOSsTables(t *testing.T) {
	_, apiBind := runtimeEnv(t)
	mustMigrate(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var serveLog, workerLog syncBuffer
	served, worked := make(chan error, 1), make(chan error, 1)
	go func() { served <- run(ctx, &serveLog, nil) }()
	go func() { worked <- run(ctx, &workerLog, []string{"worker"}) }()

	waitForHealthz(t, apiBind)

	deadline := time.Now().Add(30 * time.Second)
	for !strings.Contains(workerLog.String(), "Worker running") {
		select {
		case err := <-worked:
			t.Fatalf("the worker stopped while starting beside serve: %v\n%s", err, workerLog.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the worker never said it was running:\n%s", workerLog.String())
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancel()
	stopped(t, "serve", served, &serveLog)
	stopped(t, "worker", worked, &workerLog)
}

// Kubernetes runs `migrate up` in every brain pod's init container, so the
// replicas of a rollout run it together. Ours serialise on goose's advisory
// lock; DBOS's take none, and a duplicate-key error is not one DBOS retries.
// The first deploy hides it, because goose's own work spaces the pods out.
// A release where only DBOS has something to apply - its library upgraded,
// our schema unchanged - does not: every pod is through goose in
// milliseconds and they all CREATE at once. Dropping DBOS's schema after a
// full migrate up is that release.
func TestMigrateUpTwiceAtOnceDoesNotFightOverDBOSsTables(t *testing.T) {
	const together = 4
	dsn, _ := runtimeEnv(t)
	mustMigrate(t)

	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	_, err = conn.Exec(t.Context(), "DROP SCHEMA dbos CASCADE")
	_ = conn.Close(context.WithoutCancel(t.Context()))
	if err != nil {
		t.Fatalf("drop DBOS's schema: %v", err)
	}

	type finished struct {
		err     error
		version int64
	}
	logs := make([]syncBuffer, together)
	done := make(chan finished, together)
	start := make(chan struct{})
	for i := range together {
		go func() {
			<-start
			if err := run(t.Context(), &logs[i], []string{"migrate", "up"}); err != nil {
				done <- finished{err: err}
				return
			}
			// Read the moment it returns, not after the others: an init
			// container that exits early lets its pod start against a
			// schema another pod is still migrating.
			version, err := dbosVersion(t.Context(), dsn)
			done <- finished{err: err, version: version}
		}()
	}
	close(start)

	seen := make([]int64, 0, together)
	for range together {
		f := <-done
		if f.err != nil {
			for i := range logs {
				t.Logf("migrate up %d:\n%s", i, logs[i].String())
			}
			t.Fatalf("migrate up beside %d others = %v", together-1, f.err)
		}
		seen = append(seen, f.version)
	}

	final, err := dbosVersion(t.Context(), dsn)
	if err != nil {
		t.Fatalf("read DBOS's version: %v", err)
	}
	for i, v := range seen {
		if v != final {
			t.Errorf("migrate up %d returned with DBOS at version %d of %d", i, v, final)
		}
	}
}

// dbosVersion is how far DBOS's own migrations have got, or 0 before its
// table exists. Returns an error rather than failing, for use off the test's
// goroutine.
func dbosVersion(ctx context.Context, dsn string) (int64, error) {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return 0, err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	// Two queries, because Postgres resolves every table a statement names
	// when it plans it: a guard in the same statement never gets to run.
	var exists bool
	if err := conn.QueryRow(ctx,
		"SELECT to_regclass('dbos.dbos_migrations') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return 0, err
	}

	var version int64
	err = conn.QueryRow(ctx, "SELECT version FROM dbos.dbos_migrations LIMIT 1").Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return version, err
}

// A worker starts a code sandbox, whose children are this binary in the
// codebox role, and hands its runs the sandbox's memory.
func TestAWorkerStartsItsCodeSandbox(t *testing.T) {
	pool, err := newCodeSandbox(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("newCodeSandbox = %v", err)
	}
	if pool == nil {
		t.Skip("this machine has too little memory for a code sandbox")
	}
	d := &runDeps{code: pool}
	defer d.close()
	if d.codeMemory() != pool.Memory() || d.codeMemory() == 0 {
		t.Errorf("codeMemory = %d, the sandbox's is %d", d.codeMemory(), pool.Memory())
	}
	if (&runDeps{}).codeMemory() != 0 {
		t.Error("a worker with no sandbox has memory for one")
	}
	(&runDeps{}).close() // with none, nothing to close
}

// A worker whose memory is too small, or cannot be read, starts without a
// sandbox; one whose sandbox broke does not start.
func TestAWorkerRunsWithoutASandboxOnlyWhenItCannotBeSized(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]bool{
		fmt.Errorf("%w: 300 MiB", codebox.ErrTooSmall): true,
		codebox.ErrUnknownMemory:                       true,
		errors.New("the code sandbox could not start"): false,
	} {
		if got := runsWithoutSandbox(err); got != want {
			t.Errorf("runsWithoutSandbox(%v) = %v, want %v", err, got, want)
		}
	}
}
