package main

import (
	"context"
	"log/slog"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/holds"
	"github.com/LaplacianAI/openarity/apps/brain/internal/worker"
)

// newHandoverJob delivers the hand-overs agents' posts make: each to its
// agent in its conversation, its run handed to the workers.
func newHandoverJob(logger *slog.Logger, dbStore *store.Store) worker.Job {
	return gateway.HandoverJob(handoverStore{dbStore}, logger, func(c dbos.Client) gateway.Enqueuer {
		return runtime.NewEnqueuer(c, dbStore, logger)
	})
}

type handoverStore struct{ *store.Store }

func (s handoverStore) InHandoverTx(ctx context.Context, fn func(gateway.HandoverQueries) error) error {
	return s.InTx(ctx, func(q *db.Queries) error { return fn(holding{q}) })
}

// holding is the store's queries with the people of runs held as the lock
// order says (holds.RunsUsers), for the gateway, which reaches the store
// only through its queries.
type holding struct{ *db.Queries }

func (h holding) HoldRunsUsers(ctx context.Context, runIDs ...uuid.UUID) error {
	return holds.RunsUsers(ctx, h.Queries, runIDs...)
}

// decideStore is where a run's replies' hand-overs are decided
// (gateway.HandoverDecider), after each post's said event is written in a
// transaction of its own.
type decideStore struct{ *store.Store }

func (s decideStore) InDecideTx(ctx context.Context, fn func(gateway.DecideQueries) error) error {
	return s.InTx(ctx, func(q *db.Queries) error { return fn(holding{q}) })
}
