package improve

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A model that asks to be left, rate-limited or unavailable, is waited out
// by a pass rather than tried on a fixed schedule: its cooldown lasts
// minutes, longer than a step's retries, and a pass runs once a day. A
// check or a digest is not waited for: retrying ends it at once, and the
// next hour's sweep tries it.
const (
	// waitUnsaid is the wait when the model did not say how long.
	waitUnsaid = 2 * time.Minute
	// waitLeast and waitMost bound one wait. A pass is marked alive as a
	// try begins and at each tool call, so the sweep of lost passes sees
	// one wait and one model call of silence: waitMost is at most half of
	// passAlive, and the other half is left to the model call, which no
	// timeout here bounds.
	waitLeast = 5 * time.Second
	waitMost  = 10 * time.Minute
	// waitingMost is all the waiting one step may do; after it the model's
	// error is the step's, tried and given up on as before.
	waitingMost = 30 * time.Minute
)

// notCooldown are the codes of a 429 or 503 that no waiting mends: the
// account is out of quota, or its billing is off.
var notCooldown = []string{"insufficient_quota", "billing_hard_limit_reached", "billing_not_active"}

// waitFor is how long to leave the model before trying again after err;
// false when err is not the model asking to be left. A RetryAfter of 0 is
// one the model did not say.
func waitFor(err error) (time.Duration, bool) {
	var answered *agent.ModelError
	if !errors.As(err, &answered) ||
		(answered.Status != http.StatusTooManyRequests && answered.Status != http.StatusServiceUnavailable) ||
		slices.Contains(notCooldown, answered.Code) {
		return 0, false
	}
	d := answered.RetryAfter
	if d == 0 {
		d = waitUnsaid
	}
	return min(max(d, waitLeast), waitMost), true
}

// tryOnce runs one try as a durable step, returning the wait it recorded:
// a recorded wait, not an error, so a workflow resumed after a restart
// reads the same wait back.
type tryOnce func(try func(context.Context) (time.Duration, error)) (time.Duration, error)

// waitingOut runs step, and while the model asks to be left, waits as asked
// and runs it again, until waitingMost has been spent. Any other error, and
// the model's once the waiting is spent, is returned as the step's. A wait
// cut short by the workflow ending ends it; one the store failed to keep
// is counted as waited, and the step is tried again.
func waitingOut(run tryOnce, sleep func(time.Duration) error, logger *slog.Logger, name string, step func(context.Context) error) error {
	var waited time.Duration
	for {
		wait, err := run(func(ctx context.Context) (time.Duration, error) {
			err := step(ctx)
			d, ok := waitFor(err)
			if !ok || waited+d > waitingMost {
				return 0, err
			}
			logger.InfoContext(ctx, "A model asked to wait", "step", name, "for", d, "waited", waited, "error", err)
			return d, nil
		})
		if err != nil || wait == 0 {
			return err
		}
		if err := sleep(wait); errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		} else if err != nil {
			logger.Warn("A model's wait could not be kept; trying again now", "step", name, "error", err)
		}
		waited += wait
	}
}

// modelStep is waitingOut as a workflow runs it: each try a step named
// name with opts, each wait a durable sleep.
func modelStep(ctx dbos.Context, logger *slog.Logger, name string, step func(context.Context) error, opts ...dbos.StepOption) error {
	opts = append([]dbos.StepOption{dbos.WithStepName(name)}, opts...)
	run := func(try func(context.Context) (time.Duration, error)) (time.Duration, error) {
		return dbos.RunAsStep(ctx, try, opts...)
	}
	sleep := func(d time.Duration) error {
		_, err := dbos.Sleep(ctx, d)
		return err
	}
	return waitingOut(run, sleep, logger, name, step)
}
