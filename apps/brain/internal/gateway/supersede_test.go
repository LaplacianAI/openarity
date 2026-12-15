package gateway

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// superseding is a tree with nothing a person was asked and nothing waited
// for in the sandbox: whether its root is parked for its delegates is all
// that is left to decide.
type superseding struct {
	parked bool
	woken  int
}

func (s *superseding) SupersedeApprovals(context.Context, db.SupersedeApprovalsParams) ([]db.Approval, error) {
	return nil, nil
}

func (s *superseding) EndTreeRoomWaits(context.Context, db.EndTreeRoomWaitsParams) (int64, error) {
	return 0, nil
}

func (s *superseding) AppendDecidedEvents(context.Context, []uuid.UUID) error { return nil }

func (s *superseding) RequeueAnswered(context.Context, uuid.UUID) (db.RequeueAnsweredRow, error) {
	panic("nothing ended, so nothing is requeued for an answer")
}

func (s *superseding) WakeParked(_ context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error) {
	s.woken++
	if !s.parked {
		return db.WakeForReportRow{}, false, nil
	}
	return db.WakeForReportRow{ID: run, Attempt: 2}, true, nil
}

// A message to a run with nothing to give up wakes it only if it is parked for
// its delegates in the background; one running, or parked for anything else,
// is queued by nothing here.
func TestAMessageWakesARunOnlyIfParkedForItsDelegates(t *testing.T) {
	run := uuid.New()
	for _, parked := range []bool{true, false} {
		q := &superseding{parked: parked}
		got, err := Supersede(t.Context(), q, run, uuid.New(), "slack")
		if err != nil {
			t.Fatalf("Supersede: %v", err)
		}
		switch {
		case q.woken != 1:
			t.Errorf("parked %v: woken %d time(s), want once", parked, q.woken)
		case parked && (got == nil || got.ID != run || got.Attempt != 2):
			t.Errorf("parked: %+v, want it queued under its next attempt", got)
		case !parked && got != nil:
			t.Errorf("not parked: %+v, want nothing queued", got)
		}
	}
}
