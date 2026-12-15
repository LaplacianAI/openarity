package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const toBackground = `{"agent":"billing","objective":"Refund the duplicate charge on order 4411.","output":"The refund id.","background":true}`

// byWhom answers a delegate's requests from child and its root's from root,
// as the two ask at once: a delegate's first message is its brief.
type byWhom struct{ root, child *scripted }

func (b byWhom) Complete(ctx context.Context, req agent.Request) (agent.Response, error) {
	for _, m := range req.Messages {
		if m.Role != agent.RoleUser {
			continue
		}
		if strings.Contains(m.Text(), "Objective: ") {
			return b.child.Complete(ctx, req)
		}
		break
	}
	return b.root.Complete(ctx, req)
}

func (byWhom) Stream(context.Context, agent.Request) (agent.Stream, error) {
	return nil, errors.New("these runs do not stream")
}

// routed has the fixture's root answered by root and its delegates by
// child, its delegates' approvals read every few milliseconds.
func (f *execFixture) routed(t *testing.T, root, child *scripted) {
	t.Helper()
	f.model = root
	f.exec = f.executor(t, func(agent.Endpoint) (agent.ModelClient, error) { return byWhom{root, child}, nil },
		agent.Endpoint{BaseURL: "http://model.test"})
	f.exec.builder.inPlace.every = 10 * time.Millisecond
	// The worker's life ends with the test, so one that fails while a
	// delegate still waits in place ends too, rather than hanging.
	life, end := context.WithCancel(context.Background())
	f.exec.life = life
	t.Cleanup(func() {
		end()
		f.exec.WaitBackground()
	})
}

// waitUntil polls ok until it holds, or fails the test after 10s.
func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within 10s", what)
		}
	}
}

func (f *execFixture) runOf(t *testing.T, id uuid.UUID) db.Run {
	t.Helper()
	r, err := f.store.GetRun(t.Context(), id)
	if err != nil {
		t.Fatalf("GetRun(%s): %v", id, err)
	}
	return r
}

// A background delegate's call answers before the delegate ends. A root that
// then has nothing to do parks for it, holding no worker; the report wakes
// it, and the resumed root reads the report as a note before its first
// request, once, with an event where it read it.
func TestABackgroundDelegateAnswersAtOnceAndItsReportWakesTheParkedRoot(t *testing.T) {
	release := make(chan struct{})
	root := newScripted(
		callTool("call_1", "delegate", toBackground),
		answer("Billing is on it; I'll tell you when it's done.", 10, 5),
		answer("Refunded: re_118.", 10, 5),
	)
	child := newScripted(turn{resp: answer("re_118", 2, 2).resp, release: release})
	f := newExecFixture(t, root)
	f.teamLead(t)
	f.routed(t, root, child)

	f.mustExecute(t)

	parked := f.row(t)
	if parked.Status != "waiting" || parked.WaitingFor == nil || *parked.WaitingFor != "delegates" || parked.Worker != nil {
		t.Fatalf("the root is %s for %v, held by %v; want parked for its delegates, held by nobody",
			parked.Status, parked.WaitingFor, parked.Worker)
	}
	kids := f.children(t, f.run)
	if len(kids) != 1 || !kids[0].Background || kids[0].Status != "running" {
		t.Fatalf("children %+v; want one, in the background, still running", kids)
	}
	if said := resultOf(root.requests()[1].Messages, "call_1"); !strings.Contains(said, "in the background as run "+kids[0].ID.String()) {
		t.Fatalf("the call answered %q; want it started, named", said)
	}

	close(release)
	f.exec.WaitBackground()
	if got := f.row(t); got.Status != "queued" || got.Attempt != parked.Attempt+1 {
		t.Fatalf("after the report the root is %s at attempt %d; want queued under its next attempt", got.Status, got.Attempt)
	}

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	reqs := root.requests()
	first := textOf(reqs[2].Messages)
	if !strings.Contains(first, "in the background (call call_1) has finished") || !strings.Contains(first, "re_118") {
		t.Errorf("the resumed root's first request does not hold the report:\n%s", first)
	}
	if strings.Count(textOf(reqs[len(reqs)-1].Messages), "has finished") != 1 {
		t.Error("the report was read more than once")
	}
	if f.runOf(t, kids[0].ID).ToldAt == nil {
		t.Error("the report is untold after the root read it")
	}
	if got := kinds(f.events(t)); !slices.Contains(got, "reported") {
		t.Errorf("the root's events %v hold no reported event", got)
	}
}

// A report that lands while the root's last turn runs is read on a new
// attempt at once: the root is parked and queued in one step, never left
// waiting for a report already in.
func TestAReportInBeforeTheTurnEndsQueuesTheRootAtOnce(t *testing.T) {
	release := make(chan struct{})
	root := newScripted(
		callTool("call_1", "delegate", toBackground),
		turn{resp: answer("Billing is on it.", 10, 5).resp, release: release},
		answer("Refunded: re_118.", 10, 5),
	)
	child := newScripted(answer("re_118", 2, 2))
	f := newExecFixture(t, root)
	f.teamLead(t)
	f.routed(t, root, child)
	go func() {
		defer close(release)
		for range 1000 {
			var done bool
			_ = f.pool.QueryRow(context.Background(),
				`SELECT bool_or(finished_at IS NOT NULL) FROM runs WHERE parent_run_id = $1`, f.run).Scan(&done)
			if done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	f.mustExecute(t)

	if got := f.row(t); got.Status != "queued" {
		t.Fatalf("the root is %s with a report in; want queued again at once", got.Status)
	}
	f.exec.WaitBackground()
	f.mustExecute(t)
	wantStatus(t, f.row(t), "succeeded", "")
	if said := textOf(root.requests()[2].Messages); !strings.Contains(said, "re_118") {
		t.Errorf("the root did not read the report:\n%s", said)
	}
}

// Only the agent the person talks to hands work to the background: a
// delegate's own delegate tool has no such field, and refuses it if sent.
func TestOnlyARootMayHandWorkToTheBackground(t *testing.T) {
	f := newDelegateFixture()
	offers := func() bool {
		t.Helper()
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(f.tool().Schema, &schema); err != nil {
			t.Fatal(err)
		}
		_, ok := schema.Properties["background"]
		return ok
	}
	if !offers() {
		t.Fatal("a root's schema does not offer background")
	}

	parent := uuid.New()
	f.parent.ParentRunID = &parent
	if offers() {
		t.Error("a delegate's schema offers background")
	}
	f.refused(t, toBackground, "only the agent the person is talking to may hand work to the background")
}

// A fifth background delegate at work is refused and writes nothing.
func TestAFifthBackgroundDelegateIsRefused(t *testing.T) {
	f := newExecFixture(t, newScripted())
	d := f.delegation(t, "call_5")
	d.Background = true
	for range maxBackground {
		f.mustExec(t, `INSERT INTO runs (id, team_id, session_id, parent_run_id, root_run_id, parent_tool_call, depth,
			agent_id, agent_name, user_id, status, input, token_budget, started_at, worker, heartbeat_at, background)
			SELECT gen_random_uuid(), p.team_id, p.session_id, p.id, p.root_run_id, gen_random_uuid()::text, 1,
			       p.agent_id, p.agent_name, p.user_id, 'running', 'earlier', 1000, now(), 'w9', now(), true
			FROM runs p WHERE p.id = $1`, f.run)
	}

	_, err := f.delegate(t, t.Context(), d)
	if !errors.Is(err, errBackgroundFull) {
		t.Fatalf("err = %v, want the background full", err)
	}
	if n := len(f.children(t, f.run)); n != maxBackground {
		t.Errorf("%d children, want the %d there were", n, maxBackground)
	}
}

// parkedWithOneAtWork is the fixture's root parked for billing, which runs on
// in the background until release closes.
func parkedWithOneAtWork(t *testing.T, rest ...turn) (*execFixture, *scripted, db.Run, chan struct{}) {
	t.Helper()
	release := make(chan struct{})
	root := newScripted(append([]turn{
		callTool("call_1", "delegate", toBackground),
		answer("Billing is on it.", 10, 5),
	}, rest...)...)
	child := newScripted(turn{resp: answer("re_118", 2, 2).resp, release: release})
	f := newExecFixture(t, root)
	f.teamLead(t)
	f.routed(t, root, child)
	f.mustExecute(t)
	if got := f.row(t); got.Status != "waiting" {
		t.Fatalf("the root is %s, want parked", got.Status)
	}
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	return f, root, f.onlyChild(t), release
}

// A person's message while the root is parked for its delegates wakes it, to
// be read now rather than at the next report, and goes to the root, never
// down to the delegate in the background.
func TestAMessageWakesARunParkedForItsDelegates(t *testing.T) {
	f, root, child, _ := parkedWithOneAtWork(t, answer("Yes, billing is still on it.", 10, 5), answer("Still on it.", 1, 1))

	var resumed *db.RequeueAnsweredRow
	if err := f.store.InTx(t.Context(), func(q *db.Queries) error {
		if err := gateway.SteerTree(t.Context(), q, f.run, "is the refund done?"); err != nil {
			return err
		}
		var err error
		resumed, err = gateway.Supersede(t.Context(), q, f.run, uuid.New(), "cli")
		return err
	}); err != nil {
		t.Fatalf("steer and supersede: %v", err)
	}
	if resumed == nil || resumed.ID != f.run {
		t.Fatalf("resumed %+v, want the parked root", resumed)
	}
	var session string
	if err := f.raw.QueryRow(t.Context(), `SELECT session FROM agent_steers`).Scan(&session); err != nil || session != transcriptOf(f.row(t)) {
		t.Fatalf("the message was left for %q (%v), want the root's transcript", session, err)
	}
	if child.Status != "running" {
		t.Fatalf("billing is %s, want still at work", child.Status)
	}

	f.mustExecute(t)

	if said := textOf(root.requests()[2].Messages); !strings.Contains(said, "is the refund done?") {
		t.Errorf("the woken root did not read the message:\n%s", said)
	}
	if got := f.row(t); got.Status != "waiting" || got.WaitingFor == nil || *got.WaitingFor != "delegates" {
		t.Errorf("after answering, the root is %s for %v; want parked again for billing", got.Status, got.WaitingFor)
	}
}

// A root woken with nothing to read, its delegate still at work, parks again
// without asking its model anything, and keeps what it last said.
func TestARootWokenWithNothingNewWaitsAgainQuietly(t *testing.T) {
	f, root, _, _ := parkedWithOneAtWork(t)
	before := f.row(t)
	if _, err := f.store.WakeForReport(t.Context(), f.run); err != nil {
		t.Fatalf("WakeForReport: %v", err)
	}
	asked := len(root.requests())

	f.mustExecute(t)

	got := f.row(t)
	if got.Status != "waiting" || got.WaitingFor == nil || *got.WaitingFor != "delegates" {
		t.Fatalf("the root is %s for %v; want parked again for its delegates", got.Status, got.WaitingFor)
	}
	if n := len(root.requests()); n != asked {
		t.Errorf("the model was asked %d more times, want none", n-asked)
	}
	if deref(got.Output) != deref(before.Output) {
		t.Errorf("the root's output became %q, want what it said: %q", deref(got.Output), deref(before.Output))
	}
}

// A background delegate whose worker stopped is carried on in the
// background by its root's resume, which does not wait for it: the root
// parks again, quietly, and the report wakes it.
func TestALostBackgroundDelegateIsCarriedOnInTheBackground(t *testing.T) {
	release := make(chan struct{})
	root := newScripted(answer("Refunded: re_118.", 10, 5))
	child := newScripted(turn{resp: answer("re_118", 2, 2).resp, release: release})
	f := newExecFixture(t, root)
	billing := f.teamLead(t)
	f.routed(t, root, child)
	f.resumes(t, []agent.Message{
		{Role: agent.RoleUser, Content: []agent.Content{{Type: agent.ContentText, Text: runInput}}},
		{Role: agent.RoleAssistant, Content: []agent.Content{{Type: agent.ContentText, Text: "Billing is on it."}}},
	})
	var lost uuid.UUID
	if err := f.raw.QueryRow(t.Context(), `INSERT INTO runs (id, team_id, session_id, parent_run_id, root_run_id,
		parent_tool_call, depth, agent_id, agent_name, status, input, token_budget, started_at, worker, heartbeat_at, background)
		SELECT gen_random_uuid(), p.team_id, p.session_id, p.id, p.root_run_id, 'call_1#x', 1,
		       $2, 'billing', 'running', $3, 1000, now(), 'gone', now() - interval '1 hour', true
		FROM runs p WHERE p.id = $1 RETURNING id`, f.run, billing, childBrief).Scan(&lost); err != nil {
		t.Fatalf("insert the lost delegate: %v", err)
	}

	f.mustExecute(t)

	if got := f.row(t); got.Status != "waiting" {
		t.Fatalf("the root is %s; want it parked again while billing works", got.Status)
	}
	if len(root.requests()) != 0 {
		t.Fatalf("the root asked its model %d times before any report", len(root.requests()))
	}
	close(release)
	f.exec.WaitBackground()
	if got := f.runOf(t, lost); got.Status != "succeeded" || deref(got.Worker) != worker {
		t.Fatalf("billing is %s, held by %v; want carried on here to its end", got.Status, got.Worker)
	}
	waitUntil(t, "the root's wake", func() bool { return f.row(t).Status == "queued" })

	f.mustExecute(t)

	wantStatus(t, f.row(t), "succeeded", "")
	if said := textOf(root.requests()[0].Messages); !strings.Contains(said, "re_118") {
		t.Errorf("the root did not read the carried-on report:\n%s", said)
	}
}

// A background delegate's call that needs a person asks them at once and
// waits in place, as Claude Code's background agents do: the request is
// asked under the delegate, so the root never parks for it, and once
// approved the call is made, once, and the delegate goes on to its report.
func TestABackgroundDelegatesApprovalWaitsInPlace(t *testing.T) {
	root := newScripted(
		callTool("call_1", "delegate", toBackground),
		answer("Billing is on it.", 10, 5),
		answer("Billing sent it.", 10, 5),
	)
	child := newScripted(
		callTool("c1", "mail__send", `{"to":"billing@acme.example"}`),
		answer("Sent: the refund notice.", 10, 5),
	)
	f, server, sam := treeFixture(t, root)
	f.routed(t, root, child)
	f.exec.builder.WithApprovals(f.store)

	f.mustExecute(t)

	if got := f.row(t); got.WaitingFor == nil || *got.WaitingFor != "delegates" {
		t.Fatalf("the root waits for %v; want its delegates, not a person", got.WaitingFor)
	}
	billing := f.onlyChild(t)
	var req db.Approval
	waitUntil(t, "billing's request", func() bool {
		got, err := f.store.ListRunApprovals(t.Context(), billing.ID)
		if err == nil && len(got) == 1 {
			req = got[0]
		}
		return len(got) == 1
	})
	if req.RootRunID != billing.ID {
		t.Fatalf("the request is asked under %s, want billing's own run %s", req.RootRunID, billing.ID)
	}
	if got := f.runOf(t, billing.ID); got.Status != "running" {
		t.Fatalf("billing is %s while it waits, want running: it waits in place", got.Status)
	}
	if n := server.calls.Load(); n != 0 {
		t.Fatalf("made %d time(s) before anyone answered", n)
	}

	r := &resumes{}
	if _, err := Decide(t.Context(), f.store, r, Answer{
		ApprovalID: req.ID, TeamID: f.team, By: sam, Approve: true, Via: "dashboard", MaySelf: true,
	}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if len(r.got) != 0 {
		t.Errorf("the answer queued %v; want nothing queued, the call waits in place", r.got)
	}
	f.exec.WaitBackground()
	if n := server.calls.Load(); n != 1 {
		t.Errorf("made %d time(s), want once", n)
	}
	wantStatus(t, f.runOf(t, billing.ID), "succeeded", "")
	if got, err := f.store.GetApproval(t.Context(), db.GetApprovalParams{ID: req.ID, TeamID: f.team}); err != nil || got.ToldAt == nil {
		t.Errorf("the request is untold after the call (%v); a resume would act on it again", err)
	}

	f.mustExecute(t)
	wantStatus(t, f.row(t), "succeeded", "")
}

// A declined request waiting in place is not made, and the delegate reads
// why; one the run stops waiting for is taken back.
func TestABackgroundDelegatesDeclinedRequestIsNotMade(t *testing.T) {
	root := newScripted(callTool("call_1", "delegate", toBackground), answer("Billing is on it.", 10, 5))
	child := newScripted(
		callTool("c1", "mail__send", `{"to":"billing@acme.example"}`),
		answer("Not sent: they declined.", 10, 5),
	)
	f, server, sam := treeFixture(t, root)
	f.routed(t, root, child)
	f.exec.builder.WithApprovals(f.store)
	f.mustExecute(t)
	billing := f.onlyChild(t)
	var req db.Approval
	waitUntil(t, "billing's request", func() bool {
		got, _ := f.store.ListRunApprovals(t.Context(), billing.ID)
		if len(got) == 1 {
			req = got[0]
		}
		return len(got) == 1
	})

	if _, err := Decide(t.Context(), f.store, nil, Answer{
		ApprovalID: req.ID, TeamID: f.team, By: sam, Approve: false, Reason: "not this week", Via: "dashboard", MaySelf: true,
	}); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	f.exec.WaitBackground()

	if n := server.calls.Load(); n != 0 {
		t.Errorf("made %d time(s), want none", n)
	}
	reqs := child.requests()
	if said := textOf(reqs[len(reqs)-1].Messages); !strings.Contains(said, "A person declined this call") || !strings.Contains(said, "not this week") {
		t.Errorf("billing did not read the decline:\n%s", said)
	}
}

// Cancelling a root parked for its delegates ends them at once, each with
// its finished event (q12): one waiting in place for a person stops waiting,
// and its request is taken back, so nobody is asked for a call nobody makes.
func TestCancellingAParkedRootEndsItsBackgroundDelegates(t *testing.T) {
	root := newScripted(callTool("call_1", "delegate", toBackground), answer("Billing is on it.", 10, 5))
	child := newScripted(callTool("c1", "mail__send", `{"to":"billing@acme.example"}`))
	f, server, _ := treeFixture(t, root)
	f.routed(t, root, child)
	f.exec.builder.WithApprovals(f.store)
	f.mustExecute(t)
	billing := f.onlyChild(t)
	var req db.Approval
	waitUntil(t, "billing's request", func() bool {
		got, _ := f.store.ListRunApprovals(t.Context(), billing.ID)
		if len(got) == 1 {
			req = got[0]
		}
		return len(got) == 1
	})

	if _, err := f.store.RequestRunCancel(t.Context(), f.run); err != nil {
		t.Fatalf("RequestRunCancel: %v", err)
	}
	f.exec.WaitBackground()

	wantStatus(t, f.row(t), "cancelled", "")
	wantStatus(t, f.runOf(t, billing.ID), "cancelled", "")
	if got := kinds(f.eventsOf(t, billing.ID)); !slices.Contains(got, "finished") {
		t.Errorf("billing's events %v end with no finished event", got)
	}
	if got, err := f.store.GetApproval(t.Context(), db.GetApprovalParams{ID: req.ID, TeamID: f.team}); err != nil || got.Status != "cancelled" {
		t.Errorf("billing's request is %s (%v), want taken back", got.Status, err)
	}
	if n := server.calls.Load(); n != 0 {
		t.Errorf("made %d time(s), want none", n)
	}
}

// A run in the background asks no questions: it has no ask tool, and says
// why, as Claude Code's background agents have none.
func TestARunInTheBackgroundIsNotGivenAsk(t *testing.T) {
	f := newExecFixture(t, newScripted())
	d := f.delegation(t, "call_1")
	parent := f.row(t)
	child, _, _, err := f.store.StartBackgroundChild(t.Context(), db.StartChildRunParams{
		ID: uuid.New(), ParentID: parent.ID, AgentID: d.Agent.ID, TeamID: parent.TeamID,
		ParentToolCall: "call_1#x", Input: childBrief, Worker: worker, TokenBudget: 1000,
	}, parent.RootRunID, maxTreeRuns, maxBackground)
	if err != nil {
		t.Fatalf("StartBackgroundChild: %v", err)
	}
	waits, err := f.exec.builder.backgroundOf(t.Context(), child)
	if err != nil || waits == nil || waits.under != child.ID {
		t.Fatalf("backgroundOf = %+v, %v; want it in the background under itself", waits, err)
	}
	if waits, err := f.exec.builder.backgroundOf(t.Context(), parent); err != nil || waits != nil {
		t.Errorf("the root is in the background (%+v, %v)", waits, err)
	}
	_, ok, why := (&Builder{questions: fakeQuestions{}, noteSeq: func(context.Context, uuid.UUID, string, string, any) (int32, error) { return 0, nil }}).
		askFor(child, Lineage{}, db.GetReplyReachRow{Asks: true}, time.Hour, agent.PatternReAct, true)
	if ok || why == nil || why.Name != AskToolName {
		t.Errorf("askFor in the background: given %v, unavailable %+v; want not given, and why", ok, why)
	}
}

// The sweep wakes each root parked for its delegates that nothing else will
// wake, here a report whose wake was lost with its worker, and hands it to
// the workers; one woken meanwhile is passed over.
func TestTheSweepWakesARootParkedForLostDelegates(t *testing.T) {
	f := newExecFixture(t, newScripted())
	f.delegation(t, "call_1")
	f.mustExec(t, `INSERT INTO runs (id, team_id, session_id, parent_run_id, root_run_id, parent_tool_call, depth,
		agent_id, agent_name, status, input, output, token_budget, started_at, finished_at, background)
		SELECT gen_random_uuid(), p.team_id, p.session_id, p.id, p.root_run_id, 'call_1#x', 1,
		       p.agent_id, 'billing', 'succeeded', 'earlier', 're_118', 1000, now(), now(), true
		FROM runs p WHERE p.id = $1`, f.run)
	f.mustExec(t, `UPDATE runs SET status = 'waiting', worker = NULL, heartbeat_at = NULL, waiting_since = now(),
		waiting_for = 'delegates' WHERE id = $1`, f.run)
	var resumed []string
	j := &Job{store: f.store, logger: quietLogger(), resume: func(id uuid.UUID, attempt int32) error {
		resumed = append(resumed, workflowID(id, attempt))
		return nil
	}}

	if errs := j.wakeParkedForLostDelegates(t.Context()); len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if want := []string{workflowID(f.run, f.row(t).Attempt)}; !slices.Equal(resumed, want) || f.row(t).Status != "queued" {
		t.Fatalf("resumed %v, root %s; want the root queued and handed on: %v", resumed, f.row(t).Status, want)
	}
	if errs := j.wakeParkedForLostDelegates(t.Context()); len(errs) != 0 || len(resumed) != 1 {
		t.Errorf("a second sweep: %v, resumed %v; want nothing more", errs, resumed)
	}
}

// fakeQuestions is a QuestionStore no test here reaches.
type fakeQuestions struct{ QuestionStore }
