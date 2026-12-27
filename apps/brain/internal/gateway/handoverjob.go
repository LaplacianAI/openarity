package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
	"github.com/google/uuid"
)

const (
	handoverQueue      = "openarity-handovers"
	handoverWorkflow   = "openarity.gateway.handover"
	handoversPerWorker = 2
	sweepHandoverFlow  = "openarity.gateway.handovers-sweep"
	handoverSweepName  = "gateway-handovers-sweep"
	handoverSweepCron  = "45 * * * * *"
)

type handoverJob struct {
	store  HandoverStore
	logger *slog.Logger
	// runs is how a delivered hand-over's run reaches the workers, given
	// the worker's own client once the job is registered.
	runs func(dbos.Client) Enqueuer
	// handovers delivers, made at Register with the worker's client.
	handovers *Handovers
}

// HandoverJob delivers pending hand-overs from s: when a post that tagged
// kicks it, and on a sweep every minute for one whose kick was lost. runs
// hands the runs it starts or wakes to the workers, through the client it is
// given.
func HandoverJob(s HandoverStore, logger *slog.Logger, runs func(dbos.Client) Enqueuer) *handoverJob {
	return &handoverJob{store: s, logger: logger, runs: runs}
}

func (*handoverJob) Name() string { return "gateway.handovers" }

func (j *handoverJob) Register(d dbos.Context) ([]dbos.ScheduleSpec, error) {
	if j.store == nil || j.runs == nil {
		return nil, errors.New("the hand-over job has nothing to deliver with, so every hand-over would wait forever")
	}
	j.handovers = NewHandovers(j.store, j.runs(d), j.logger)
	if _, err := dbos.RegisterQueue(d, handoverQueue, dbos.WithWorkerConcurrency(handoversPerWorker)); err != nil {
		return nil, fmt.Errorf("registering the hand-over queue: %w", err)
	}
	dbos.RegisterWorkflow(d, j.kicked, dbos.WithWorkflowName(handoverWorkflow))
	dbos.RegisterWorkflow(d, j.sweep, dbos.WithWorkflowName(sweepHandoverFlow))
	// No backfill: a missed tick has no work of its own.
	return []dbos.ScheduleSpec{{
		ScheduleName: handoverSweepName, Schedule: handoverSweepCron,
		WorkflowName: sweepHandoverFlow, AutomaticBackfill: false,
	}}, nil
}

// kicked drains everything pending, not only what kicked it: key is the
// post that asked, so a double kick is one delivery.
func (j *handoverJob) kicked(ctx dbos.Context, key string) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		_, err := j.handovers.Drain(sctx)
		return key, err
	})
}

func (j *handoverJob) sweep(ctx dbos.Context, in dbos.ScheduledWorkflowInput) (string, error) {
	return dbos.RunAsStep(ctx, func(sctx context.Context) (string, error) {
		_, err := j.handovers.Drain(sctx)
		return in.ScheduledTime.UTC().Format(time.RFC3339), err
	})
}

// KickHandovers has the hand-overs a post made delivered at once, rather than
// at the next sweep. The workflow id is the post's (its run and event), so a
// post kicked twice is delivered once.
func KickHandovers(c dbos.Client, runID uuid.UUID, seq int32) error {
	key := fmt.Sprintf("handover:%s:%d", runID, seq)
	if _, err := dbos.Enqueue[string](c, handoverQueue, handoverWorkflow, key, dbos.WithEnqueueWorkflowID(key)); err != nil {
		return fmt.Errorf("kicking the hand-overs of run %s: %w", runID, err)
	}
	return nil
}
