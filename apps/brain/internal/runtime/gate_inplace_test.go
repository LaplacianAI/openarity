package runtime

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
	spent     bool
	// team, when set, is the only team a take-back finds the request under.
	team uuid.UUID
}

func (s *inPlaceRows) GetApproval(ctx context.Context, _ db.GetApprovalParams) (db.Approval, error) {
	s.mu.Lock()
	next := s.reads[min(s.read, len(s.reads)-1)]
	s.read++
	s.mu.Unlock()
	return next(ctx)
}

func (s *inPlaceRows) CancelPendingApproval(_ context.Context, id, team uuid.UUID) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.team != uuid.Nil && team != s.team {
		return 0, nil
	}
	s.takenBack = append(s.takenBack, id)
	return 1, nil
}

func (s *inPlaceRows) MarkApprovalsTold(context.Context, []uuid.UUID) error { return nil }

// ClaimApprovalUse spends an approval, or finds it spent (spent).
func (s *inPlaceRows) ClaimApprovalUse(context.Context, uuid.UUID) (db.Approval, error) {
	if s.spent {
		return db.Approval{}, pgx.ErrNoRows
	}
	return db.Approval{}, nil
}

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
	id, team := uuid.New(), uuid.New()
	pending := db.Approval{ID: id, TeamID: team, Status: "pending", Tool: "mail__send"}
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("the run was cancelled")
	s := &inPlaceRows{team: team, reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return pending, nil },
		func(ctx context.Context) (db.Approval, error) {
			cancel(stopped)
			return db.Approval{}, ctx.Err()
		},
	}}

	_, err := waitingOn(s).wait(ctx, askedFor{id: id, callID: "c1"}, neverCalled(t))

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

	_, err := waitingOn(s).wait(t.Context(), askedFor{id: id, callID: "c1"}, neverCalled(t))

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

	_, err := waitingOn(s).wait(t.Context(), askedFor{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, down) {
		t.Errorf("wait = %v, want the read's error", err)
	}
	if got := s.taken(); len(got) != 1 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}

// A delegate whose task runs out of time while it waits in place takes its
// request back and stops for its time, as any call in progress does: the
// wait is not credited back as a park's is.
func TestATaskOutOfTimeWhileWaitingTakesTheRequestBack(t *testing.T) {
	id, team := uuid.New(), uuid.New()
	pending := db.Approval{ID: id, TeamID: team, Status: "pending", Tool: "mail__send"}
	s := &inPlaceRows{team: team, reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return pending, nil },
	}}
	ctx, cancel := context.WithDeadlineCause(t.Context(), time.Now().Add(20*time.Millisecond), errWallClock)
	defer cancel()

	_, err := waitingOn(s).wait(ctx, askedFor{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, errWallClock) {
		t.Errorf("wait = %v, want the task's time up", err)
	}
	if got := s.taken(); len(got) == 0 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}

// A request whose prompt cannot be sent is taken back, and the call fails:
// the person would never see it.
func TestARequestNotPromptedIsTakenBack(t *testing.T) {
	id := uuid.New()
	pending := db.Approval{ID: id, Status: "pending", Tool: "mail__send"}
	s := &inPlaceRows{reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) { return pending, nil },
	}}
	w := waitingOn(s)
	down := errors.New("connection refused")
	w.prompt = func(context.Context, db.Run, db.Approval) error { return down }

	_, err := w.wait(t.Context(), askedFor{id: id, callID: "c1"}, neverCalled(t))

	if !errors.Is(err, down) {
		t.Errorf("wait = %v, want the prompt's error", err)
	}
	if got := s.taken(); len(got) != 1 || got[0] != id {
		t.Errorf("taken back %v, want the request %s", got, id)
	}
}

// An answer already given when the wait begins is acted on at once, and an
// expired one says so without the call.
func TestAnExpiredRequestIsNotMade(t *testing.T) {
	id := uuid.New()
	s := &inPlaceRows{reads: []func(context.Context) (db.Approval, error){
		func(context.Context) (db.Approval, error) {
			return db.Approval{ID: id, Status: "expired", Tool: "mail__send"}, nil
		},
	}}

	_, err := waitingOn(s).wait(t.Context(), askedFor{id: id, callID: "c1", again: true}, neverCalled(t))

	var said toModel
	if !errors.As(err, &said) || string(said) != expiredCall {
		t.Errorf("wait = %v, want the model told it expired", err)
	}
	if got := s.taken(); len(got) != 0 {
		t.Errorf("taken back %v, want nothing: it was answered", got)
	}
}

// An approval already spent, as by a worker that stopped during its call, is
// never made again: the model reads that nobody knows whether it was.
func TestASpentApprovalIsNotMadeAgain(t *testing.T) {
	id := uuid.New()
	approved := db.Approval{ID: id, Status: "approved", Tool: "mail__send"}
	for _, spent := range []bool{false, true} {
		s := &inPlaceRows{spent: spent, reads: []func(context.Context) (db.Approval, error){
			func(context.Context) (db.Approval, error) { return approved, nil },
		}}
		made := 0
		_, err := waitingOn(s).wait(t.Context(), askedFor{id: id, callID: "c1", again: true}, func() (agent.ToolResult, error) {
			made++
			return agent.ToolResult{}, nil
		})
		var said toModel
		switch {
		case spent && (made != 0 || !errors.As(err, &said) || string(said) != usedCall):
			t.Errorf("spent: made %d time(s), %v; want none, and the model told", made, err)
		case !spent && (made != 1 || err != nil):
			t.Errorf("unspent: made %d time(s), %v; want once", made, err)
		}
	}
}
