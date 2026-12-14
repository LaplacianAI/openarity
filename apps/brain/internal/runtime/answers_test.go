package runtime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// orphan is a child of parent started by call, running under a worker that
// stopped: its heartbeat stale seconds ago, and what it had done in its own
// transcript.
func (f *execFixture) orphan(t *testing.T, parent, agentID uuid.UUID, call string, stale int, did ...agent.Message) db.Run {
	t.Helper()
	id := uuid.New()
	r, err := f.store.StartChildRun(t.Context(), db.StartChildRunParams{
		ID: id, ParentID: parent, AgentID: agentID, TeamID: f.team,
		ParentToolCall: call + "#" + id.String(), Input: "find the bug in send.go", Worker: "w-dead", TokenBudget: maxTokens,
	})
	if err != nil {
		t.Fatalf("StartChildRun: %v", err)
	}
	f.mustExec(t, `UPDATE runs SET heartbeat_at = now() - make_interval(secs => $2) WHERE id = $1`, r.ID, stale)
	if len(did) > 0 {
		if err := f.sessions.Save(t.Context(), r.ID.String(), did); err != nil {
			t.Fatalf("seed the child's transcript: %v", err)
		}
	}
	return r
}

// delegated is a parent's turn that called delegate once per id, left open
// when its worker stopped.
func delegated(ids ...string) agent.Message {
	m := agent.Message{Role: agent.RoleAssistant}
	for _, id := range ids {
		m.ToolCalls = append(m.ToolCalls, agent.ToolCall{ID: id, Name: DelegateToolName, Arguments: []byte(delegateArgs)})
	}
	return m
}

// resultOf is the text the request gave call id's result.
func resultOf(msgs []agent.Message, id string) string {
	for _, m := range msgs {
		if m.Role == agent.RoleTool && m.ToolCallID == id {
			return m.Text()
		}
	}
	return ""
}

func (f *execFixture) get(t *testing.T, id uuid.UUID) db.Run {
	t.Helper()
	r, err := f.store.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	return r
}

// agentNamed is the id of the fixture team's agent called name.
func (f *execFixture) agentNamed(t *testing.T, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `SELECT id FROM agents WHERE team_id = $1 AND name = $2`, f.team, name).Scan(&id); err != nil {
		t.Fatalf("agent %s: %v", name, err)
	}
	return id
}

// A deploy stopped the worker while a child worked: the resumed parent takes
// it up, the child carries on from what it had done rather than starting
// again, and its report is the result of the call that started it.
func TestAResumedParentCarriesOnTheChildItsWorkerLeft(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the bug is on line 412", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120,
		userSaid("find the bug in send.go"), asked("x1"),
		agent.Message{Role: agent.RoleTool, ToolCallID: "x1", Content: []agent.Content{{Type: agent.ContentText, Text: "send.go read: the lease is never held"}}},
	)

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	got := f.get(t, child.ID)
	wantStatus(t, got, "succeeded", "")
	if deref(got.Output) != "the bug is on line 412" {
		t.Errorf("the child answered %q", deref(got.Output))
	}
	reqs := f.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("the model was asked %d times, want the child's and the parent's", len(reqs))
	}
	if !strings.Contains(textOf(reqs[0].Messages), "send.go read: the lease is never held") {
		t.Errorf("the child started again; its request does not hold what it had done:\n%s", textOf(reqs[0].Messages))
	}
	said := resultOf(reqs[1].Messages, "call_1")
	if !strings.Contains(said, "the bug is on line 412") || !strings.Contains(said, `run="`+child.ID.String()+`"`) || strings.Contains(said, endedMidCall) {
		t.Errorf("the parent's call_1 reads %q; want the child's report", said)
	}
	for _, e := range f.events(t) {
		if e.Kind == "delegated" {
			t.Errorf("the parent delegated again")
		}
	}
}

// More children than delegatesAtOnce, started together by a turn, are
// carried on delegatesAtOnce at a time, and each report is the result of its
// own call.
func TestChildrenCarriedOnAFewAtATimeEachAnswerTheirOwnCall(t *testing.T) {
	turns := []turn{}
	var calls []string
	for i := range delegatesAtOnce + 1 {
		turns = append(turns, answer("a report", 1, 1))
		calls = append(calls, fmt.Sprintf("call_%d", i+1))
	}
	f := newExecFixture(t, newScripted(append(turns, answer("carried on", 1, 1))...))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated(calls...)})
	children := map[string]db.Run{}
	for i, call := range calls {
		children[call] = f.orphan(t, f.run, f.agent, call, 120, userSaid(fmt.Sprintf("child %d", i+1)))
	}
	peak := newPeaking(f.model, "child", delegatesAtOnce, 50*time.Millisecond)
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return peak, nil },
		agent.Endpoint{BaseURL: "http://model.test"})

	f.mustExecute(t)

	if m := peak.most.Load(); m != delegatesAtOnce {
		t.Errorf("at most %d children worked at once, want %d", m, delegatesAtOnce)
	}

	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	for call, child := range children {
		wantStatus(t, f.get(t, child.ID), "succeeded", "")
		if said := resultOf(last, call); !strings.Contains(said, `run="`+child.ID.String()+`"`) {
			t.Errorf("%s reads %q; want child %s's report", call, said, child.ID)
		}
	}
}

// A child that still beats is another worker's: it is reaped, as before,
// and its call stays closed as ended.
func TestAChildThatStillBeatsIsReaped(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	beating := f.orphan(t, f.run, f.agent, "call_1", 5)

	f.mustExecute(t)

	wantStatus(t, f.get(t, beating.ID), "failed", reapReason)
	reqs := f.model.requests()
	if len(reqs) != 1 {
		t.Fatalf("the model was asked %d times; the child should not have run", len(reqs))
	}
	if said := resultOf(reqs[0].Messages, "call_1"); said != endedMidCall {
		t.Errorf("call_1 reads %q, want it closed as ended", said)
	}
}

// A child woken from a wait for room runs with its call already answered
// ("it waits for room"): a restart then carries it on, and its report is
// in the message the parent's model reads first, not lost to the reap.
func TestAChildWokenFromAWaitIsCarriedOnAfterARestart(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the scripts are revised", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, wokenFromAWait())
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("revise the scripts"))

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	got := f.get(t, child.ID)
	wantStatus(t, got, "succeeded", "")
	reqs := f.model.requests()
	if len(reqs) != 2 {
		t.Fatalf("the model was asked %d times, want the child's and the parent's", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1].Text()
	if !strings.HasPrefix(last, whileYouWaited) || !strings.Contains(last, "the scripts are revised") || !strings.Contains(last, `run="`+child.ID.String()+`"`) {
		t.Errorf("the parent's model read %q last; want the child's report in the catch-up", last)
	}
	if said := resultOf(reqs[1].Messages, "call_1"); said != "billing is waiting for room in the team's sandbox" {
		t.Errorf("call_1 reads %q; its answer is kept as it was", said)
	}
}

// The catch-up holding a carried-on child's report is stored before the
// parent's first request: the child is never listed again, so a worker that
// stops before that request must not take the report with it.
func TestACatchUpIsKeptBeforeTheParentsFirstRequest(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the scripts are revised", 1, 1)))
	var started atomic.Int32
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) {
		if started.Add(1) > 1 { // the parent's: its worker stops before it asks
			return nil, errors.New("the worker stopped")
		}
		return f.model, nil
	}, agent.Endpoint{BaseURL: "http://model.test"})
	f.resumes(t, wokenFromAWait())
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("revise the scripts"))

	if err := f.exec.Execute(t.Context(), f.run, worker); err != nil && !strings.Contains(err.Error(), "the worker stopped") {
		t.Fatalf("Execute = %v, want the parent stopped as it started", err)
	}
	if got := f.row(t); got.Status == "running" || !strings.Contains(deref(got.Error), "the worker stopped") {
		t.Fatalf("the parent is %s (%s); want it ended as its client failed", got.Status, deref(got.Error))
	}

	wantStatus(t, f.get(t, child.ID), "succeeded", "")
	msgs, err := f.sessions.Messages(t.Context(), transcriptOf(f.row(t)))
	if err != nil {
		t.Fatal(err)
	}
	last := msgs[len(msgs)-1].Text()
	if !strings.HasPrefix(last, whileYouWaited) || !strings.Contains(last, `run="`+child.ID.String()+`"`) {
		t.Errorf("the stored transcript ends %q; want the catch-up with the child's report", last)
	}
}

// Children carried on outside a call report in the order of their rows,
// whichever ends first; two on one call: the first row reports in the call,
// the other in the catch-up.
func TestReportsOutsideACallComeInTheOrderOfTheirRows(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a report", 1, 1), answer("a report", 1, 1), answer("a report", 1, 1), answer("a report", 1, 1), answer("carried on", 1, 1)))
	// The first child started ends last.
	slowed := slowFor{inner: f.model, when: "the first child", by: 300 * time.Millisecond}
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return slowed, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.resumes(t, append(wokenFromAWait(), delegated("call_2")))
	one := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("the first child"))
	two := f.orphan(t, f.run, f.agent, "call_9", 120, userSaid("the second child"))
	inCall := f.orphan(t, f.run, f.agent, "call_2", 120, userSaid("the third child"))
	sameCall := f.orphan(t, f.run, f.agent, "call_2", 120, userSaid("the fourth child"))

	f.mustExecute(t)

	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	catchUp := last[len(last)-1].Text()
	first, second := strings.Index(catchUp, one.ID.String()), strings.Index(catchUp, two.ID.String())
	if first < 0 || second < 0 || first > second {
		t.Errorf("the catch-up reads %q; want %s's report before %s's", catchUp, one.ID, two.ID)
	}
	if said := resultOf(last, "call_2"); !strings.Contains(said, inCall.ID.String()) {
		t.Errorf("call_2 reads %q; want the first child started on it", said)
	}
	if !strings.Contains(catchUp, sameCall.ID.String()) {
		t.Errorf("the catch-up lacks the second child on call_2")
	}
}

// slowFor holds back the answer to a request whose messages hold when.
type slowFor struct {
	inner *scripted
	when  string
	by    time.Duration
}

func (s slowFor) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	if strings.Contains(textOf(req.Messages), s.when) {
		time.Sleep(s.by)
	}
	return s.inner.Complete(ctx, req)
}

func (s slowFor) Stream(ctx context.Context, req agent.Request) (agent.Stream, error) {
	return s.inner.Stream(ctx, req)
}

// What a resume caught up on is marked told only once the catch-up is kept:
// a catch-up that cannot be saved leaves the ended wait untold, to be told
// on the next resume.
func TestAnAnswerIsMarkedToldOnlyOnceTheCatchUpIsKept(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), {Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "It waits for room."}}}})
	row := f.row(t)
	f.mustExec(t, `INSERT INTO room_waits (team_id, run_id, root_run_id, session_id, reason, retry_at, ended, ended_at)
		VALUES ($1, $2, $2, $3, 'full', now(), 'room', now())`, f.team, f.run, row.SessionID)
	f.exec.sessions = savesFail{f.sessions}

	_ = f.exec.Execute(t.Context(), f.run, worker)

	if got := f.row(t); !strings.Contains(deref(got.Error), "keeping what run") {
		t.Fatalf("the run is %s (%s); want it failed keeping its catch-up", got.Status, deref(got.Error))
	}
	for _, w := range f.roomWaits(t) {
		if w.ToldAt != nil {
			t.Error("the wait was marked told, though its telling was never kept")
		}
	}
}

// savesFail is a transcript store whose saves fail.
type savesFail struct{ agent.Store }

func (savesFail) Save(context.Context, string, []agent.Message) error { return errors.New("disk full") }

// wokenFromAWait is a parent's transcript whose delegate call_1 was answered
// that the child waits for room, as it is when the child parks.
func wokenFromAWait() []agent.Message {
	return []agent.Message{
		userSaid(runInput), delegated("call_1"),
		{Role: agent.RoleTool, ToolCallID: "call_1", Content: []agent.Content{{Type: agent.ContentText, Text: "billing is waiting for room in the team's sandbox"}}},
		{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "It waits for the sandbox."}}},
	}
}

// While a delegate works, the turn that called it is in the transcript:
// a worker that stops now leaves the call open for the resumed run to find.
func TestATurnIsKeptWhileItsDelegateWorks(t *testing.T) {
	f := newExecFixture(t, newScripted(callTool("call_1", "delegate", delegateArgs), blocked()))
	f.teamLead(t)
	var kept atomic.Bool
	var failed atomic.Value
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 2 { // the second call is the child's: the parent's turn is in flight
			if !f.model.waitForACall(t.Context()) {
				return
			}
		}
		msgs, err := f.sessions.Messages(context.Background(), transcriptOf(f.row(t)))
		if err == nil {
			for _, m := range msgs {
				for _, c := range m.ToolCalls {
					kept.Store(kept.Load() || c.ID == "call_1")
				}
			}
		}
		if err := flagCancel(context.Background(), f.pool, f.run); err != nil {
			failed.Store(err.Error())
		}
	}()

	f.mustExecute(t)
	<-done
	if msg, ok := failed.Load().(string); ok {
		t.Fatalf("flag the cancel: %s", msg)
	}

	if !kept.Load() {
		t.Error("the transcript lacked call_1 while its delegate worked; a restart then would reap the child")
	}
}

// A child carried on that needs a person parks, and its parent with it: the
// call's result is the child's waiting report, as when it first asked.
func TestAChildCarriedOnThatAsksParksTheTree(t *testing.T) {
	f, server, _ := treeFixture(t, newScripted(
		callTool("c1", "mail__send", `{"to":"billing@acme.example"}`),
		answer(billingAsks, 10, 5),
		answer(triageAsks, 10, 5),
	))
	billing := f.agentNamed(t, "billing")
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, billing, "call_1", 120, userSaid("Refund the duplicate charge on order 4411."))

	f.mustExecute(t)

	if root := f.row(t); root.Status != "waiting" || deref(root.Output) != triageAsks {
		t.Fatalf("triage is %s saying %q (%s), want waiting in its words", root.Status, deref(root.Output), deref(root.Error))
	}
	if got := f.get(t, child.ID); got.Status != "waiting" || deref(got.Output) != billingAsks {
		t.Fatalf("billing is %s saying %q, want waiting", got.Status, deref(got.Output))
	}
	reqs := f.model.requests()
	if said := resultOf(reqs[len(reqs)-1].Messages, "call_1"); !strings.Contains(said, "billing is waiting for a person's approval") {
		t.Errorf("triage's call_1 reads %q; want billing's waiting report", said)
	}
	if n := server.calls.Load(); n != 0 {
		t.Errorf("made %d time(s) before anyone answered", n)
	}
}

// A grandchild its worker left is carried on by the child that is carried
// on: each level takes up its own.
func TestAGrandchildIsCarriedOnByItsCarriedOnParent(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the grandchild's", 1, 1), answer("the child's", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("find it"), delegated("call_9"))
	grandchild := f.orphan(t, child.ID, f.agent, "call_9", 120, userSaid("look deeper"))

	f.mustExecute(t)

	for id, said := range map[uuid.UUID]string{grandchild.ID: "the grandchild's", child.ID: "the child's"} {
		got := f.get(t, id)
		wantStatus(t, got, "succeeded", "")
		if deref(got.Output) != said {
			t.Errorf("run %s answered %q, want %q", id, deref(got.Output), said)
		}
	}
}

// AdoptOrphan takes only the parent's own child that is running and stale:
// not one that waits, not one that beats, not a run at the top, not another
// parent's.
func TestAnOrphanIsAdoptedOnlyWhenItsWorkerIsGone(t *testing.T) {
	f := newExecFixture(t, newScripted())
	stale := f.orphan(t, f.run, f.agent, "call_1", 120)
	beating := f.orphan(t, f.run, f.agent, "call_2", 5)
	waiting := f.orphan(t, f.run, f.agent, "call_3", 120)
	f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, waiting.ID)
	f.mustExec(t, `UPDATE runs SET status = 'running', worker = 'w-dead', heartbeat_at = now() - interval '2 minutes' WHERE id = $1`, f.run)

	listed, err := f.store.ListOrphanedChildren(t.Context(), db.ListOrphanedChildrenParams{ParentID: f.run, StaleSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != stale.ID {
		t.Errorf("listed %d orphans, want only the stale running child", len(listed))
	}
	other := f.orphan(t, stale.ID, f.agent, "call_4", 120) // another parent's
	for id, want := range map[uuid.UUID]bool{stale.ID: true, beating.ID: false, waiting.ID: false, f.run: false, other.ID: false} {
		got, err := f.store.AdoptOrphan(t.Context(), db.AdoptOrphanParams{ID: id, ParentID: f.run, Worker: "w-new", StaleSeconds: 60})
		if (err == nil) != want {
			t.Errorf("AdoptOrphan(%s) = %v, want taken %v", id, err, want)
		}
		if want && (got.Worker == nil || *got.Worker != "w-new" || got.Status != "running") {
			t.Errorf("adopted %+v, want running under w-new", got)
		}
	}
}

// A real result in the last turn is never written over: only a call closed
// as ended is open, and the turn's results end at the first message that is
// not one.
func TestOpenCallsAreTheEndedOnesOfTheLastTurn(t *testing.T) {
	t.Parallel()

	ended := func(id string) agent.Message {
		return agent.Message{Role: agent.RoleTool, ToolCallID: id, Content: []agent.Content{{Type: agent.ContentText, Text: endedMidCall}}}
	}
	real := agent.Message{Role: agent.RoleTool, ToolCallID: "call_1", Content: []agent.Content{{Type: agent.ContentText, Text: "a real answer"}}}
	files := agent.Message{Role: agent.RoleUser, Attached: true}
	for name, c := range map[string]struct {
		msgs []agent.Message
		want map[string]int
	}{
		"one real, one ended":         {[]agent.Message{userSaid("go"), delegated("call_1", "call_2"), real, ended("call_2")}, map[string]int{"call_2": 3}},
		"past a files message":        {[]agent.Message{userSaid("go"), delegated("call_2"), ended("call_2"), files}, map[string]int{"call_2": 2}},
		"an earlier turn's":           {[]agent.Message{userSaid("go"), delegated("call_1"), ended("call_1"), userSaid("then")}, map[string]int{}},
		"an ended call before a real": {[]agent.Message{delegated("call_1"), ended("call_1"), userSaid("later"), delegated("call_2"), real}, map[string]int{}},
	} {
		got := openCalls(c.msgs)
		if len(got) != len(c.want) {
			t.Errorf("%s: open %v, want %v", name, got, c.want)
			continue
		}
		for id, at := range c.want {
			if got[id] != at {
				t.Errorf("%s: %s at %d, want %d", name, id, got[id], at)
			}
		}
	}
}

// A call id with a "#" of its own still finds its child: the run's id follows
// the last.
func TestTheStartingCallIsCutAtTheLastHash(t *testing.T) {
	t.Parallel()

	for stored, want := range map[string]string{
		"call_1#9b2c": "call_1",
		"#E1#9b2c":    "#E1",
		"a#b#9b2c":    "a#b",
		"call_legacy": "call_legacy",
	} {
		if got := startingCall(db.Run{ParentToolCall: &stored}); got != want {
			t.Errorf("startingCall(%q) = %q, want %q", stored, got, want)
		}
	}
	if got := startingCall(db.Run{}); got != "" {
		t.Errorf("no parent call gave %q", got)
	}
}

// failingGet is the store with one run's read failing, as a child that
// could not be read back after it ran.
type failingGet struct {
	Store
	id uuid.UUID
}

func (s failingGet) GetRun(ctx context.Context, id uuid.UUID) (db.Run, error) {
	if id == s.id {
		return db.Run{}, errors.New("connection reset")
	}
	return s.Store.GetRun(ctx, id)
}

// A child that cannot be carried on costs the run only its report: its call
// stays ended and it is reaped, while its sibling's report is kept and the
// run goes on.
func TestAChildThatFailsToCarryOnLeavesItsSiblingsReport(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a report", 1, 1), answer("a report", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1", "call_2")})
	one := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("one"))
	two := f.orphan(t, f.run, f.agent, "call_2", 120, userSaid("two"))
	f.exec.store = failingGet{Store: f.exec.store, id: two.ID}

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	if said := resultOf(last, "call_1"); !strings.Contains(said, `run="`+one.ID.String()+`"`) {
		t.Errorf("call_1 reads %q; want its child's report", said)
	}
	if said := resultOf(last, "call_2"); said != endedMidCall {
		t.Errorf("call_2 reads %q; want it still ended", said)
	}
}

// failingReap is the store with the reap failing, as a run that stops
// between carrying its children on and its next call.
type failingReap struct {
	Store
	parent uuid.UUID
}

func (s failingReap) ReapChildren(ctx context.Context, arg db.ReapChildrenParams) ([]uuid.UUID, error) {
	if arg.ParentID == s.parent {
		return nil, errors.New("connection reset")
	}
	return s.Store.ReapChildren(ctx, arg)
}

// The reports are kept as soon as they are written: a run that stops before
// its next call still finds them in its transcript, as its children, carried
// on to their end, are never listed again.
func TestACarriedOnReportIsKeptBeforeTheRunsNextCall(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the child's report", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("find it"))
	f.exec.store = failingReap{Store: f.exec.store, parent: f.run}

	_ = f.execute(t, t.Context())

	if n := len(f.model.requests()); n != 1 {
		t.Fatalf("the model was asked %d times, want the child's alone", n)
	}
	stored, err := f.sessions.Messages(t.Context(), transcriptOf(f.row(t)))
	if err != nil {
		t.Fatal(err)
	}
	if said := resultOf(stored, "call_1"); !strings.Contains(said, `run="`+child.ID.String()+`"`) {
		t.Errorf("the stored call_1 reads %q; want the child's report kept", said)
	}
}

// lostGet is the store reading one run back as still running, as a child
// another worker took while this one carried it on.
type lostGet struct {
	Store
	id uuid.UUID
}

func (s lostGet) GetRun(ctx context.Context, id uuid.UUID) (db.Run, error) {
	r, err := s.Store.GetRun(ctx, id)
	if id == s.id {
		r.Status = "running"
	}
	return r, err
}

// A child lost to another worker reports there, not here: its call stays
// ended, never an empty report.
func TestALostChildLeavesItsCallEnded(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a report", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("find it"))
	f.exec.store = lostGet{Store: f.exec.store, id: child.ID}

	f.mustExecute(t)

	reqs := f.model.requests()
	if said := resultOf(reqs[len(reqs)-1].Messages, "call_1"); said != endedMidCall {
		t.Errorf("call_1 reads %q; want it still ended", said)
	}
}

// A child that fails as it carries on reports its failure, which is its
// call's result: the run reads what became of the work.
func TestAChildThatFailsReportsItsFailure(t *testing.T) {
	f := newExecFixture(t, newScripted(turn{err: errors.New("the model is down")}, answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("find it"))

	f.mustExecute(t)

	if got := f.get(t, child.ID); got.Status != "failed" {
		t.Errorf("the child is %s, want failed", got.Status)
	}
	reqs := f.model.requests()
	if said := resultOf(reqs[len(reqs)-1].Messages, "call_1"); !strings.Contains(said, `status="failed"`) {
		t.Errorf("call_1 reads %q; want the child's failed report", said)
	}
}

// A child carried on reports what it told the person before its worker
// stopped, as a child that never stopped does, so the parent does not say it
// again.
func TestACarriedOnReportSaysWhatTheChildToldThePerson(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("the bug is on line 412", 1, 1), answer("carried on", 1, 1)))
	f.resumes(t, []agent.Message{userSaid(runInput), delegated("call_1")})
	child := f.orphan(t, f.run, f.agent, "call_1", 120, userSaid("find the bug in send.go"))
	if _, err := f.store.AppendBrainRunEvent(t.Context(), db.AppendBrainRunEventParams{
		RunID: child.ID, Kind: "said", Payload: []byte(`{"tool_call_id":"x1","agent":"a","text":"reading send.go now"}`),
	}); err != nil {
		t.Fatal(err)
	}

	f.mustExecute(t)

	said := resultOf(f.model.requests()[1].Messages, "call_1")
	if !strings.Contains(said, "[it told the person while it worked, so do not tell them again:\n- reading send.go now]") {
		t.Errorf("the parent's call_1 reads %q; want what the child said in its report", said)
	}
}

// A resumed parent takes its waiting children back together, as a turn's
// delegate calls run, and reads their reports in the order of their rows.
func TestWaitingChildrenAreTakenBackTogether(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a report", 1, 1), answer("a report", 1, 1), answer("caught up", 1, 1)))
	met := newMeeting(f.model, "the first child", "the second child")
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return met, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.resumes(t, wokenFromAWait())
	one := f.orphan(t, f.run, f.agent, "call_1", 0, userSaid("the first child"))
	two := f.orphan(t, f.run, f.agent, "call_2", 0, userSaid("the second child"))
	for _, c := range []uuid.UUID{one.ID, two.ID} {
		f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, c)
	}

	f.mustExecute(t)

	if n := met.met.Load(); n != 2 {
		t.Errorf("%d requests met the other child's at work, want 2: one for each", n)
	}
	reqs := f.model.requests()
	last := reqs[len(reqs)-1].Messages
	catchUp := last[len(last)-1].Text()
	first, second := strings.Index(catchUp, one.ID.String()), strings.Index(catchUp, two.ID.String())
	if first < 0 || second < 0 || first > second {
		t.Errorf("the catch-up reads %q; want %s's report before %s's", catchUp, one.ID, two.ID)
	}
}

// refusingHandover is a store that fails to hand one child to its parent's
// worker, as a store that errors would, once after has closed.
type refusingHandover struct {
	Store
	child uuid.UUID
	after <-chan struct{}
}

// refuse waits for after, for meetWithin at most: a test whose order never
// comes fails with an error that is not the store's, rather than hanging to
// its watchdog or passing without the order it is about.
func (r refusingHandover) refuse(ctx context.Context) error {
	t := time.NewTimer(meetWithin)
	defer t.Stop()
	select {
	case <-r.after:
	case <-ctx.Done():
	case <-t.C:
		return errors.New("refused too early: the order the test waits for never came")
	}
	return errors.New("the store failed")
}

func (r refusingHandover) AdoptChild(ctx context.Context, arg db.AdoptChildParams) (db.Run, error) {
	if arg.ID == r.child {
		return db.Run{}, r.refuse(ctx)
	}
	return r.Store.AdoptChild(ctx, arg)
}

func (r refusingHandover) AdoptOrphan(ctx context.Context, arg db.AdoptOrphanParams) (db.Run, error) {
	if arg.ID == r.child {
		return db.Run{}, r.refuse(ctx)
	}
	return r.Store.AdoptOrphan(ctx, arg)
}

// signalling closes seen at the first request whose messages hold when.
type signalling struct {
	agent.ModelClient
	when string
	seen chan struct{}
	once *sync.Once
}

func (s signalling) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	if strings.Contains(textOf(req.Messages), s.when) {
		s.once.Do(func() { close(s.seen) })
	}
	return s.ModelClient.Complete(ctx, req)
}

// A resume whose store fails to hand back the first of delegatesAtOnce+2
// delegates, once the second is at work, takes back no more: the second runs
// to its end, as cutting it off would leave it running with no worker; the
// last two, which wait for a slot, are never taken back; and the run fails with the
// store's error. Orphans whose calls were open keep the reports they wrote
// into them, as a child carried on to its end is never listed again; waiting
// children's reports were for the catch-up, which is never made.
func TestAFailedHandoverTakesBackNoMoreDelegates(t *testing.T) {
	for _, c := range []struct {
		name    string
		waiting bool // waiting children, taken back by catchUp; else orphans, by carryOn
	}{
		{name: "waiting children", waiting: true},
		{name: "orphans", waiting: false},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The rest of the first's slots each answer once.
			var turns []turn
			for range delegatesAtOnce - 1 {
				turns = append(turns, answer("a report", 1, 1))
			}
			f := newExecFixture(t, newScripted(turns...))
			var calls []string
			for i := range delegatesAtOnce + 2 {
				calls = append(calls, fmt.Sprintf("call_%d", i+1))
			}
			if c.waiting {
				f.resumes(t, wokenFromAWait())
			} else {
				f.resumes(t, []agent.Message{userSaid(runInput), delegated(calls...)})
			}
			var kids []db.Run
			for i, call := range calls {
				kids = append(kids, f.orphan(t, f.run, f.agent, call, 120, userSaid(fmt.Sprintf("child %d", i+1))))
			}
			if c.waiting {
				for _, k := range kids {
					f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, k.ID)
				}
			}
			// The first is refused once the second is at work; the others'
			// requests are slow, so none frees a slot before the failure.
			seen := make(chan struct{})
			slowed := slowFor{inner: f.model, when: "child", by: 300 * time.Millisecond}
			model := signalling{ModelClient: slowed, when: "child 2", seen: seen, once: &sync.Once{}}
			f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return model, nil },
				agent.Endpoint{BaseURL: "http://model.test"})
			// child is the nth child, counted from 1 as their messages are.
			child := func(n int) db.Run { return kids[n-1] }
			f.exec.store = refusingHandover{Store: f.exec.store, child: child(1).ID, after: seen}
			// The refused one, and the two that wait for a slot.
			never := []int{1, delegatesAtOnce + 1, delegatesAtOnce + 2}

			if err := f.execute(t, t.Context()); err != nil {
				t.Fatalf("Execute: %v", err)
			}
			wantStatus(t, f.row(t), "failed", "the store failed")
			wantStatus(t, f.get(t, child(2).ID), "succeeded", "")
			for _, n := range never {
				if got := f.get(t, child(n).ID); got.Status == "succeeded" {
					t.Errorf("child %d succeeded; want it never taken back", n)
				}
			}
			// The parent's failure ends the children it never took back, so
			// whether one was taken back shows in the requests that reached
			// the model.
			for _, r := range f.model.requests() {
				text := textOf(r.Messages)
				for _, n := range never {
					if strings.Contains(text, fmt.Sprintf("child %d", n)) {
						t.Errorf("a request for child %d reached the model; want it never taken back", n)
					}
				}
			}

			kept, err := f.sessions.Messages(t.Context(), transcriptOf(f.row(t)))
			if err != nil {
				t.Fatal(err)
			}
			second := `run="` + child(2).ID.String() + `"`
			if c.waiting {
				if strings.Contains(textOf(kept), second) {
					t.Errorf("the second child's report was kept; want it unread, as the catch-up is never made")
				}
				return
			}
			if said := resultOf(kept, "call_2"); !strings.Contains(said, second) {
				t.Errorf("call_2 was kept as %q; want the second child's report", said)
			}
		})
	}
}

// errFirst is the failure TestEachAtOnceStopsOnACancelOrAFailure's first
// call returns.
var errFirst = errors.New("the first failed")

// eachAtOnce on a context already ended starts nothing and says why, once;
// one whose first call fails while the rest of its slots are held starts none
// of the calls waiting for a slot, and returns that failure as it was, since
// a call's failure names its own delegate.
func TestEachAtOnceStopsOnACancelOrAFailure(t *testing.T) {
	t.Parallel()

	t.Run("a cancel", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var ran atomic.Int32
		err := eachAtOnce(ctx, "taking back run R's delegates", 3, func(int) error { ran.Add(1); return nil })
		if !errors.Is(err, context.Canceled) || err.Error() != "taking back run R's delegates: context canceled" {
			t.Errorf("err = %v, want context.Canceled after what was being done", err)
		}
		if n := ran.Load(); n != 0 {
			t.Errorf("%d ran, want none", n)
		}
	})
	t.Run("a failure", func(t *testing.T) {
		t.Parallel()
		var (
			mu      sync.Mutex
			ran     []int
			started sync.WaitGroup
			failed  = make(chan struct{})
		)
		started.Add(delegatesAtOnce - 1)
		err := eachAtOnce(t.Context(), "taking back run R's delegates", delegatesAtOnce+2, func(i int) error {
			mu.Lock()
			ran = append(ran, i)
			mu.Unlock()
			if i == 0 {
				// Fails once the rest of its slots have started.
				all := make(chan struct{})
				go func() { started.Wait(); close(all) }()
				select {
				case <-all:
				case <-time.After(meetWithin):
					t.Errorf("only some of the first %d started together", delegatesAtOnce)
				}
				close(failed)
				return errFirst
			}
			started.Done()
			// Held until the first has failed, so its failure, not one of
			// these ending, frees the slot the next waits for. The first
			// returns its error just after failed closes, and the group
			// cancels before it frees that slot; the group's context is
			// not the test's to watch, so a while longer stands for it.
			select {
			case <-failed:
				time.Sleep(200 * time.Millisecond)
			case <-time.After(meetWithin):
				t.Errorf("each(%d): the first never failed", i)
			}
			return nil
		})
		if err == nil || err.Error() != errFirst.Error() {
			t.Errorf("err = %v, want the first's failure, as it was", err)
		}
		slices.Sort(ran)
		var want []int
		for i := range delegatesAtOnce {
			want = append(want, i)
		}
		if !slices.Equal(ran, want) {
			t.Errorf("ran %v, want only the first %d", ran, delegatesAtOnce)
		}
	})
}

// failingRead is a store that fails to read one run.
type failingRead struct {
	Store
	run uuid.UUID
}

func (r failingRead) GetRun(ctx context.Context, id uuid.UUID) (db.Run, error) {
	if id == r.run {
		return db.Run{}, errors.New("the store failed")
	}
	return r.Store.GetRun(ctx, id)
}

// A waiting child taken back that runs to its end but cannot then be read
// fails the run naming that child's run, not with the store's bare error.
func TestAChildThatCannotBeReadAfterItRanIsNamed(t *testing.T) {
	f := newExecFixture(t, newScripted(answer("a report", 1, 1)))
	f.resumes(t, wokenFromAWait())
	child := f.orphan(t, f.run, f.agent, "call_1", 0, userSaid("the child"))
	f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now() WHERE id = $1`, child.ID)
	f.exec.store = failingRead{Store: f.exec.store, run: child.ID}

	if err := f.execute(t, t.Context()); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	wantStatus(t, f.row(t), "failed", "reading run "+child.ID.String()+" after it ran: the store failed")
	wantStatus(t, f.get(t, child.ID), "succeeded", "")
}
