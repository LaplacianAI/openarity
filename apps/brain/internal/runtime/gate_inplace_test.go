package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// inPlaceRows is an in-place store whose reads are scripted: reads[i] runs
// on the i-th GetApproval, and every take-back is kept. The rest of the
// interface is never reached by wait.
type inPlaceRows struct {
	InPlaceStore
	mu        sync.Mutex
	reads     []func(ctx context.Context) (db.Approval, error)
	read      int
	takenBack []uuid.UUID
}

func (s *inPlaceRows) GetApproval(ctx context.Context, _ db.GetApprovalParams) (db.Approval, error) {
	s.mu.Lock()
	next := s.reads[min(s.read, len(s.reads)-1)]
	s.read++
	s.mu.Unlock()
	return next(ctx)
}

func (s *inPlaceRows) CancelPendingApproval(_ context.Context, id uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takenBack = append(s.takenBack, id)
	return 1, nil
}

func (s *inPlaceRows) MarkApprovalsTold(context.Context, []uuid.UUID) error { return nil }

func (s *inPlaceRows) taken() []uuid.UUID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uuid.UUID(nil), s.takenBack...)
}

func waitingOn(s *inPlaceRows) *waitInPlace {
	return &waitInPlace{
		inPlace: &inPlace{
			store:  s,
			prompt: func(context.Context, db.Run, db.Approval) error { return nil },
			every:  time.Millisecond,
		},
		run: db.Run{ID: uuid.New()},
	}
}

func neverCalled(t *testing.T) func() (agent.ToolResult, error) {
	return func() (agent.ToolResult, error) {
		t.Error("the call was made with no answer")
		return agent.ToolResult{}, nil
	}
}

// A cancel that wins the race with the tick fails the poll's read, not the
// select: the request is taken back all the same, so nobody is asked about a
// call that will never be made.
func TestACancelDuringThePollTakesTheRequestBack(t *testing.T) {
	id := uuid.New()
	pending := db.Approval{ID: id, Status: "pending", Tool: "mail__send"}
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("the run was cancelled")
	s := &inPlaceRows{reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return pending, nil },
		func(ctx context.Context) (db.Approval, error) {
			cancel(stopped)
			return db.Approval{}, ctx.Err()
		},
	}}

	_, err := waitingOn(s).wait(ctx, request{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, stopped) {
		t.Errorf("wait = %v, want the run's cancel", err)
	}
	if got := s.taken(); len(got) != 1 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}

// A read that fails while the run lives fails the call, and takes the
// request back too: nothing will make the call it asks about.
func TestAFailedPollTakesTheRequestBack(t *testing.T) {
	id := uuid.New()
	pending := db.Approval{ID: id, Status: "pending", Tool: "mail__send"}
	down := errors.New("connection refused")
	s := &inPlaceRows{reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return pending, nil },
		func(context.Context) (db.Approval, error) { return db.Approval{}, down },
	}}

	_, err := waitingOn(s).wait(t.Context(), request{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, down) {
		t.Errorf("wait = %v, want the read's error", err)
	}
	if got := s.taken(); len(got) != 1 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}

// A request that cannot be read at all, though made, is taken back.
func TestARequestThatCannotBeReadIsTakenBack(t *testing.T) {
	id := uuid.New()
	down := errors.New("connection refused")
	s := &inPlaceRows{reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return db.Approval{}, down },
	}}

	_, err := waitingOn(s).wait(t.Context(), request{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, down) {
		t.Errorf("wait = %v, want the read's error", err)
	}
	if got := s.taken(); len(got) != 1 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}
