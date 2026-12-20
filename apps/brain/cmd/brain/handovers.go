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
	return s.InTx(ctx, func(q *db.Queries) error { return fn(q) })
}

// handing is a run's replies handing work over: each decided against the
// store in a transaction of its own, after the post's said event is written
// in its own, through the channels' rules in reg.
type handing struct {
	store *store.Store
	reg   gateway.Registry
}

func (h handing) DecideHandovers(ctx context.Context, runID uuid.UUID, seq int32, text string, names []string) (gateway.HandoverDecision, error) {
	var out gateway.HandoverDecision
	err := h.store.InTx(ctx, func(q *db.Queries) error {
		var err error
		out, err = gateway.DecideHandovers(ctx, q, h.reg, runID, seq, text, names)
		return err
	})
	return out, err
}
