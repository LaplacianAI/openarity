package worker

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dbos-inc/dbos-transact-golang/dbos"
)

// startingJob counts its starts, and can enqueue as it starts, as the run
// job's first sweep does.
type startingJob struct {
	*blockingJob
	starts atomic.Int32
	err    error
}

func (j *startingJob) Start(d dbos.Context) error {
	j.starts.Add(1)
	if j.err != nil {
		return j.err
	}
	_, err := dbos.RunWorkflow(d, j.run, "first")
	return err
}

// A job's first work runs as the worker starts, and one that fails to start
// it is left to its schedules, with the worker running.
func TestAJobStartsWithItsWorker(t *testing.T) {
	for name, fails := range map[string]error{"started": nil, "failed": errors.New("no")} {
		t.Run(name, func(t *testing.T) {
			dsn := testDB(t)
			job := &startingJob{blockingJob: newBlockingJob(t), err: fails}
			// The client first: it and a worker would both make the schema.
			c := testClient(t, dsn)
			startWorkerOf(t, dsn, job)
			if fails == nil {
				select {
				case got := <-job.started:
					if got != "first" {
						t.Errorf("ran %q", got)
					}
				case <-time.After(pickUpTimeout):
					t.Fatal("its first work did not run")
				}
			} else {
				enqueue(t, c, job.blockingJob, "second")
				select {
				case <-job.started:
				case <-time.After(pickUpTimeout):
					t.Fatal("the worker runs nothing")
				}
			}
			if n := job.starts.Load(); n != 1 {
				t.Errorf("started %d times", n)
			}
		})
	}
}
