package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// A run parked for its background delegates is parked and woken with its row
// locked first, by these two and nothing else. An update skips a row that
// does not match in its snapshot without waiting for its lock, so without it
// a delegate finishing during a park could try to wake the run, find it still
// running, and pass; and the park, its snapshot taken before the finish,
// would then leave the run waiting for a report already in. Locked, whichever
// comes second sees what the first did: a park after the finish sees the
// report and refuses, and a wake after the park finds the run parked.
// Written by hand beside the generated code, as two queries in one step.
//
// Inside a transaction only: the lock is held until the transaction ends, and
// on a pool it ends with the lock's own statement, so the race comes back
// unseen. Store.WakeParked and the callers' InTx give them one.

// ParkForDelegatesLocked parks arg's run to wait for its background
// delegates, as ParkForDelegates says, with its row locked first. 0 is a run
// with a report in, or none at work: it is not parked.
func (q *Queries) ParkForDelegatesLocked(ctx context.Context, arg ParkForDelegatesParams) (int64, error) {
	if err := q.LockRunRow(ctx, arg.ID); err != nil {
		return 0, fmt.Errorf("lock run %s: %w", arg.ID, err)
	}
	n, err := q.ParkForDelegates(ctx, arg)
	if err != nil {
		return 0, fmt.Errorf("park run %s for its delegates: %w", arg.ID, err)
	}
	return n, nil
}

// WakeParked queues run again if it is parked for its background delegates,
// as WakeForReport says, with its row locked first. ok is false for a run
// not parked for them: running, parked for something else, or gone.
func (q *Queries) WakeParked(ctx context.Context, run uuid.UUID) (woke WakeForReportRow, ok bool, err error) {
	if err := q.LockRunRow(ctx, run); err != nil {
		return WakeForReportRow{}, false, fmt.Errorf("lock run %s: %w", run, err)
	}
	woke, err = q.WakeForReport(ctx, run)
	if errors.Is(err, pgx.ErrNoRows) {
		return WakeForReportRow{}, false, nil
	}
	if err != nil {
		return WakeForReportRow{}, false, fmt.Errorf("wake run %s: %w", run, err)
	}
	return woke, true, nil
}
