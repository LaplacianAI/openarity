package main

import (
	"slices"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

// Every workflow another job hands out from its schedule or a queue is
// pruned with its batch: one left out keeps its record for good, a row a
// run for each run's queued check.
func TestTheRetentionJobPrunesEveryBatch(t *testing.T) {
	t.Parallel()
	for _, name := range []string{triggers.FireWorkflow, triggers.CheckWorkflow, runtime.QueuedWorkflow} {
		if !slices.Contains(retained, name) {
			t.Errorf("retained %q leaves out %s", retained, name)
		}
	}
}
