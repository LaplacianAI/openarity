package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// fakeRequests keeps what the tool queues, in memory.
type fakeRequests struct {
	mu       sync.Mutex
	queued   []db.InsertMemoryRequestParams
	outsider bool
	// guest is a person who may not write their own memory.
	guest bool
	// handed is a run another agent handed work to while it was at work.
	handed bool
	// fail is what the store answers every insert with.
	fail error
}

func (f *fakeRequests) RunWasHandedTo(context.Context, uuid.UUID) (bool, error) { return f.handed, nil }

func (f *fakeRequests) MemberMay(_ context.Context, arg db.MemberMayParams) (bool, error) {
	return arg.Action == memory.WriteAction && !f.guest, nil
}

func (f *fakeRequests) CountRunMemoryRequests(_ context.Context, runID uuid.UUID) (int32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := int32(0)
	for _, q := range f.queued {
		if q.RunID != nil && *q.RunID == runID {
			n++
		}
	}
	return n, nil
}

func (f *fakeRequests) InsertMemoryRequest(_ context.Context, arg db.InsertMemoryRequestParams) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return uuid.Nil, f.fail
	}
	f.queued = append(f.queued, arg)
	return uuid.New(), nil
}

// SessionHasOutsider is read between the count and the insert, and takes a
// moment, as a database's read does: calls racing on one run would all pass
// the count if it and the insert were not held together.
func (f *fakeRequests) SessionHasOutsider(context.Context, db.SessionHasOutsiderParams) (bool, error) {
	time.Sleep(2 * time.Millisecond)
	return f.outsider, nil
}

func (f *fakeRequests) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.queued)
}

type rememberFixture struct {
	store   *fakeRequests
	builder *Builder
	person  uuid.UUID
	run     db.Run
	agent   db.Agent
	set     db.TeamSetting
	// here is who is in the run's chat.
	here takerSource
	// The kick happens after the tool's lock, so parallel calls kick at
	// once, as DBOS's enqueue may be called.
	kicking sync.Mutex
	kicked  []uuid.UUID
}

func newRememberFixture() *rememberFixture {
	f := &rememberFixture{store: &fakeRequests{}, person: uuid.New()}
	f.builder = (&Builder{}).WithMemoryRequests(f.store)
	f.builder.kickMemory = func(id uuid.UUID) {
		f.kicking.Lock()
		defer f.kicking.Unlock()
		f.kicked = append(f.kicked, id)
	}
	f.run = db.Run{ID: uuid.New(), TeamID: uuid.New(), SessionID: uuid.New(), UserID: &f.person, MessageID: new(uuid.New())}
	f.agent = db.Agent{ID: uuid.New()}
	model, tokens := "team/model", int32(2000)
	f.set = db.TeamSetting{Memory: true, MemoryUser: true, MemoryMaxChars: 500, ModelName: &model, ModelMaxTokens: &tokens}
	return f
}

func (f *rememberFixture) direct() *db.GetMemorySessionRow {
	return &db.GetMemorySessionRow{ID: f.run.SessionID, Kind: "direct", UserID: &f.person}
}

func (f *rememberFixture) call(t *testing.T, sess *db.GetMemorySessionRow, args map[string]any) (string, error) {
	t.Helper()
	return invokeRemember(t, f.tool(t, sess), args)
}

func (f *rememberFixture) tool(t *testing.T, sess *db.GetMemorySessionRow) agent.Tool {
	t.Helper()
	tool, ok := f.builder.rememberFor(f.run, f.agent, sess, f.set, f.here)
	if !ok {
		t.Fatal("no remember tool")
	}
	return tool
}

func invokeRemember(t *testing.T, tool agent.Tool, args map[string]any) (string, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	return tool.Invoke(t.Context(), raw)
}

// A person's own memory is asked for only in their own chat, by a run for
// them alone: never in a group, another person's chat, a schedule's, or by
// a delegate.
func TestYourOwnMemoryIsAskedForOnlyInYourOwnChat(t *testing.T) {
	someoneElse := uuid.New()
	for name, sess := range map[string]func(f *rememberFixture) *db.GetMemorySessionRow{
		// The kind decides, not who the row names.
		"a group": func(f *rememberFixture) *db.GetMemorySessionRow {
			return &db.GetMemorySessionRow{ID: f.run.SessionID, Kind: "group", UserID: &f.person}
		},
		"another person's chat": func(f *rememberFixture) *db.GetMemorySessionRow {
			return &db.GetMemorySessionRow{ID: f.run.SessionID, Kind: "direct", UserID: &someoneElse}
		},
		"a schedule's chat": func(f *rememberFixture) *db.GetMemorySessionRow {
			s := f.direct()
			s.Automated = true
			return s
		},
		"a delegate": func(*rememberFixture) *db.GetMemorySessionRow { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			f := newRememberFixture()
			_, err := f.call(t, sess(f), map[string]any{"text": "I work in IST.", "scope": "user"})
			if err == nil || !strings.Contains(err.Error(), "own chat") {
				t.Errorf("err = %v, want refused for not being the person's own chat", err)
			}
			if f.store.count() != 0 {
				t.Error("a refused call queued a request")
			}
		})
	}

	f := newRememberFixture()
	out, err := f.call(t, f.direct(), map[string]any{"text": "I work in IST.", "scope": "user", "always": true})
	if err != nil || !strings.Contains(out, "for the person") {
		t.Fatalf("own chat = %q, %v; want noted for the person", out, err)
	}
	q := f.store.queued[0]
	if q.Scope != "user" || !q.Always || q.UserID == nil || *q.UserID != f.person || q.AgentID == nil || *q.AgentID != f.agent.ID {
		t.Errorf("queued %+v", q)
	}
	if len(f.kicked) != 1 {
		t.Errorf("kicked %d times, want once", len(f.kicked))
	}
}

// A guest, who keeps no memory of their own by hand, is not told an agent
// will keep one: nothing is queued, a correction neither. The team's memory
// they may still ask for, as it waits for a person's approval.
func TestAGuestIsNotToldTheirMemoryWillBeKept(t *testing.T) {
	f := newRememberFixture()
	f.store.guest = true
	for _, args := range []map[string]any{
		{"text": "I work in IST.", "scope": "user"},
		{"text": "", "scope": "user", "correction": true},
	} {
		if _, err := f.call(t, f.direct(), args); err == nil || !strings.Contains(err.Error(), "memory:write") {
			t.Errorf("%v: err = %v, want refused for memory:write", args, err)
		}
	}
	if f.store.count() != 0 {
		t.Fatalf("queued %d for a guest's own memory, want none", f.store.count())
	}
	if _, err := f.call(t, f.direct(), map[string]any{"text": "Prod runs on GKE.", "scope": "team"}); err != nil {
		t.Errorf("a guest asking for the team's: %v", err)
	}
}

// A conversation's memory is asked for in a group, not a direct chat; an
// agent's needs an agent, which the built-in hub has not.
func TestEachScopeIsAskedForWhereItBelongs(t *testing.T) {
	f := newRememberFixture()
	if _, err := f.call(t, f.direct(), map[string]any{"text": "This is release 3.2.", "scope": "conversation"}); err == nil {
		t.Error("conversation memory was asked for in a direct chat")
	}
	f.agent = db.Agent{}
	if _, err := f.call(t, f.direct(), map[string]any{"text": "Refunds go through Stripe.", "scope": "agent"}); err == nil ||
		!strings.Contains(err.Error(), "built-in hub") {
		t.Errorf("the hub's own memory: err = %v, want refused", err)
	}
	out, err := f.call(t, nil, map[string]any{"text": "Prod runs on GKE.", "scope": "team"})
	if err != nil || !strings.Contains(out, "approves") {
		t.Errorf("team memory = %q, %v; want noted for approval", out, err)
	}
	if f.store.count() != 1 {
		t.Errorf("queued %d, want only the team's", f.store.count())
	}
}

// A run asks at most ten times, even all at once in one turn; a refused
// call queues nothing.
func TestARunAsksAtMostTenTimes(t *testing.T) {
	f := newRememberFixture()
	tool := f.tool(t, nil)
	var wg sync.WaitGroup
	for range 15 {
		wg.Go(func() { _, _ = invokeRemember(t, tool, map[string]any{"text": "Prod runs on GKE.", "scope": "team"}) })
	}
	wg.Wait()
	if n := f.store.count(); n != requestsPerRun {
		t.Fatalf("queued %d, want %d", n, requestsPerRun)
	}
	if len(f.kicked) != requestsPerRun {
		t.Errorf("kicked %d times, want one for each queued", len(f.kicked))
	}
	if _, err := f.call(t, nil, map[string]any{"text": "One more.", "scope": "team"}); err == nil || !strings.Contains(err.Error(), "the most") {
		t.Errorf("the eleventh: err = %v, want refused", err)
	}
}

// The text meets the rules every memory does, unless it is a correction
// with nothing true to keep; a team with no model, or with people's memory
// off, is told why.
func TestARequestIsHeldToTheRules(t *testing.T) {
	f := newRememberFixture()
	for name, args := range map[string]map[string]any{
		"an invisible character": {"text": "Prod\u200b runs on GKE.", "scope": "team"},
		"too long":               {"text": strings.Repeat("x", 501), "scope": "team"},
		"empty":                  {"text": "  ", "scope": "team"},
		"no such scope":          {"text": "x", "scope": "world"},
		"a secret":               {"text": "The deploy key is ghp_abcdefghijklmnopqrstuvwxyz0123456789.", "scope": "team"},
	} {
		if _, err := f.call(t, nil, args); err == nil {
			t.Errorf("%s was queued", name)
		}
	}
	if _, err := f.call(t, nil, map[string]any{"text": "", "scope": "team", "correction": true}); err != nil {
		t.Errorf("a correction with no text: %v", err)
	}

	if f.store.count() != 1 {
		t.Errorf("queued %d, want only the correction", f.store.count())
	}
	f = newRememberFixture()
	f.set.MemoryUser = false
	if _, err := f.call(t, f.direct(), map[string]any{"text": "I work in IST.", "scope": "user"}); err == nil || !strings.Contains(err.Error(), "off") {
		t.Errorf("people's memory off: err = %v", err)
	}
}

// The builder, a team with memory off and a team with no model to sort
// requests with have no remember; a replay has a stand-in that queues
// nothing; a script cannot call it, and a chat is not told it was used.
func TestRememberIsWhereItShouldBe(t *testing.T) {
	f := newRememberFixture()
	builder := f.run
	builder.Builder = true
	if _, ok := f.builder.rememberFor(builder, f.agent, nil, f.set, f.here); ok {
		t.Error("the builder was given remember")
	}
	off := f.set
	off.Memory = false
	if _, ok := f.builder.rememberFor(f.run, f.agent, nil, off, f.here); ok {
		t.Error("a team with memory off was given remember")
	}
	none := f.set
	none.ModelName = nil
	if _, ok := f.builder.rememberFor(f.run, f.agent, nil, none, f.here); ok {
		t.Error("a team with no model was given remember")
	}
	judged := none
	judge, tokens := "team/judge", int32(1000)
	judged.JudgeModelName, judged.JudgeModelMaxTokens = &judge, &tokens
	if _, ok := f.builder.rememberFor(f.run, f.agent, nil, judged, f.here); !ok {
		t.Error("a team with only a judge model has no remember")
	}
	if _, ok := spoken(agent.ToolCallEvent{Name: RememberToolName}); ok {
		t.Error("a chat is told remember was used")
	}

	replay := &Builder{replay: true, memoryRequests: f.store}
	tool, ok := replay.rememberFor(f.run, f.agent, nil, f.set, f.here)
	if !ok {
		t.Fatal("a replay has no stand-in")
	}
	if _, err := tool.Invoke(t.Context(), json.RawMessage(`{"text":"Prod runs on GKE.","scope":"team"}`)); err == nil ||
		!strings.Contains(err.Error(), "replay") {
		t.Errorf("the stand-in: err = %v, want nothing kept for a replay", err)
	}
	if f.store.count() != 0 {
		t.Error("a replay queued a request")
	}
	if !slices.Contains(codeDirect, RememberToolName) {
		t.Error("remember is not kept out of scripts")
	}
}

// An MCP tool named remember is refused where the run holds the brain's, and
// left alone where it does not.
func TestRememberIsReservedWhereItIsHeld(t *testing.T) {
	f := newRememberFixture()
	builder := f.run
	builder.Builder = true
	off := f.set
	off.Memory = false
	for name, held := range map[string]bool{
		"a run":             f.builder.remembers(f.run, f.set),
		"a replay":          (&Builder{replay: true}).remembers(f.run, f.set),
		"the builder":       f.builder.remembers(builder, f.set),
		"memory off":        f.builder.remembers(f.run, off),
		"no memory to keep": (&Builder{}).remembers(f.run, f.set),
	} {
		want := name == "a run" || name == "a replay"
		if held != want {
			t.Errorf("%s holds remember: %v, want %v", name, held, want)
		}
		if got := reserved(RememberToolName, reservedFor{remember: held}); got != held {
			t.Errorf("%s: an MCP tool named remember reserved = %v, want %v", name, got, held)
		}
	}
}

// A run holding both show and remember reserves both names: an MCP tool may
// take neither. Holding one reserves only that one.
func TestShowAndRememberAreReservedSideBySide(t *testing.T) {
	both := reservedFor{show: true, remember: true}
	if !reserved(ShowToolName, both) || !reserved(RememberToolName, both) {
		t.Error("a run holding both left one name to an MCP tool")
	}
	if reserved(RememberToolName, reservedFor{show: true}) {
		t.Error("holding show reserved remember")
	}
	if reserved(ShowToolName, reservedFor{remember: true}) {
		t.Error("holding remember reserved show")
	}
}

// A store that fails is told to the agent plainly: what the store said stays
// in the error's cause, out of what the model reads.
func TestAStoreFailureIsToldPlainly(t *testing.T) {
	f := newRememberFixture()
	cause := errors.New(`ERROR: duplicate key value violates unique constraint "memory_requests_pkey" (SQLSTATE 23505)`)
	f.store.fail = cause
	_, err := f.call(t, nil, map[string]any{"text": "Prod runs on GKE.", "scope": "team"})
	if err == nil || strings.Contains(err.Error(), "SQLSTATE") || !strings.Contains(err.Error(), "try again later") {
		t.Errorf("err = %v, want a plain refusal", err)
	}
	if !errors.Is(err, cause) {
		t.Error("the store's error is not the cause")
	}
}

// A run for a person deleted since it began, as a sender's move deletes the
// channel user it leaves, is told so: trying again names them again.
func TestARequestForAPersonGoneSaysSo(t *testing.T) {
	f := newRememberFixture()
	f.store.fail = &pgconn.PgError{Code: "23503", ConstraintName: RequestUserFK}
	_, err := f.call(t, f.direct(), map[string]any{"text": "I work in IST.", "scope": "user"})
	if err == nil || !strings.Contains(err.Error(), "no longer a user") || strings.Contains(err.Error(), "try again") {
		t.Errorf("err = %v, want the person gone, not a retry", err)
	}
}

// Whether someone who is not a member spoke in the conversation goes with
// the request, for the approver to see.
func TestARequestSaysWhetherAnOutsiderSpoke(t *testing.T) {
	f := newRememberFixture()
	f.store.outsider = true
	if _, err := f.call(t, nil, map[string]any{"text": "Prod runs on GKE.", "scope": "team"}); err != nil {
		t.Fatal(err)
	}
	if !f.store.queued[0].Outsider {
		t.Error("the outsider was not kept")
	}
}

// A run of a team with memory on and a model is built with remember; one of
// a team that never saved its settings is held to the defaults, not to none.
func TestARunIsBuiltWithRemember(t *testing.T) {
	f := newMemoryFixture()
	f.runIn(f.direct, &f.person)
	requests := &fakeRequests{}
	f.builder.WithMemoryRequests(requests)
	set := defaultTeamSettings()
	set.TeamID = f.run.TeamID
	model, tokens := "team/model", int32(2000)
	set.ModelName, set.ModelMaxTokens = &model, &tokens
	f.store.settings = &set

	built := f.build(t)
	i := slices.IndexFunc(built.Spec.Tools, func(t agent.Tool) bool { return t.Name == RememberToolName })
	if i < 0 {
		t.Fatal("the run has no remember")
	}
	out, err := built.Spec.Tools[i].Invoke(t.Context(), json.RawMessage(`{"text":"I work in IST.","scope":"user"}`))
	if err != nil || requests.count() != 1 {
		t.Errorf("asking in the person's own chat = %q, %v; queued %d", out, err, requests.count())
	}
	if defaultTeamSettings().MemoryMaxChars == 0 {
		t.Error("a team with no saved settings holds memories to no characters at all")
	}
}

// How long a memory may be is the team's, and the tool says so before it is
// asked, rather than refusing what it never spoke of. A replay is told the
// same, or it would not show what the run would do.
func TestRememberSaysHowLongAMemoryMayBe(t *testing.T) {
	f := newRememberFixture()
	f.set.MemoryMaxChars = 700
	live := f.tool(t, f.direct())
	f.builder.replay = true
	replayed := f.tool(t, f.direct())

	if want := "At most 700 characters, or 200 with about,"; !strings.Contains(live.Description, want) {
		t.Errorf("description = %q, want it to say %q", live.Description, want)
	}
	var schema struct {
		Properties struct{ Text struct{ MaxLength int } }
	}
	if err := json.Unmarshal(live.Schema, &schema); err != nil || schema.Properties.Text.MaxLength != 700 {
		t.Errorf("the text's maxLength = %d, %v; want the team's 700", schema.Properties.Text.MaxLength, err)
	}
	if replayed.Description != live.Description || string(replayed.Schema) != string(live.Schema) {
		t.Errorf("a replay's remember differs from a run's:\n%s\n%s", replayed.Description, replayed.Schema)
	}
}

// What people say of themselves is asked for unprompted only where the team
// keeps it as theirs, as it is refused anywhere else; and a replay is told
// what a run is.
func TestPeopleAreRememberedUnaskedOnlyWhereItIsTheirs(t *testing.T) {
	for _, theirs := range []bool{true, false} {
		f := newRememberFixture()
		f.set.MemoryUser = theirs
		live := f.tool(t, f.direct())
		f.builder.replay = true

		if !strings.Contains(live.Description, "someone corrects such a fact") {
			t.Errorf("with people's memory %t, a correction is not asked for:\n%s", theirs, live.Description)
		}
		for _, words := range []string{"about themselves", "Leave out what is private", "unless they ask you to remember it"} {
			if strings.Contains(live.Description, words) != theirs {
				t.Errorf("with people's memory %t, the description says %q: %t", theirs, words, !theirs)
			}
		}
		if got := f.tool(t, f.direct()).Description; got != live.Description {
			t.Errorf("with people's memory %t, a replay is told:\n%s\nand a run:\n%s", theirs, got, live.Description)
		}
	}
}

// What is said of someone is asked for in a group chat, of one person in it,
// by someone who may say it; and each refusal says why, and queues nothing.
func TestWhatIsSaidOfSomeoneIsQueued(t *testing.T) {
	t.Parallel()
	raj, priya := uuid.New(), uuid.New()
	other := uuid.New()
	group := func(f *rememberFixture) *db.GetMemorySessionRow {
		return &db.GetMemorySessionRow{ID: f.run.SessionID, Kind: "thread"}
	}
	of := func(name, key string, value any) map[string]any {
		args := map[string]any{"text": "approves payouts over 5,000", "about": name}
		if key != "" {
			args[key] = value
		}
		return args
	}
	for name, tc := range map[string]struct {
		args  map[string]any
		sess  func(*rememberFixture) *db.GetMemorySessionRow
		setup func(*rememberFixture, *decider)
		// why is what a refusal says, "" for one queued of person.
		why    string
		person uuid.UUID
	}{
		"of another":            {args: of("Raj", "", nil), person: raj},
		"a guest of themselves": {args: of("Priya", "", nil), setup: func(f *rememberFixture, _ *decider) { f.store.guest = true }, person: priya},
		"a guest of another":    {args: of("Raj", "", nil), setup: func(f *rememberFixture, _ *decider) { f.store.guest = true }, why: "what they do themselves"},
		"no one here":           {args: of("Zed", "", nil), why: "is called Zed"},
		"with a scope":          {args: of("Raj", "scope", "team"), why: "takes no scope"},
		"always":                {args: of("Raj", "always", true), why: "takes no always"},
		"a secret":              {args: of("Raj", "text", "password: hunter2!"), why: "a password"},
		"the scope by its name": {args: map[string]any{"text": "x", "scope": "about"}, why: "scope is user"},
		"neither":               {args: map[string]any{"text": "x"}, why: "scope is user"},
		"in a direct chat":      {args: of("Raj", "", nil), sess: (*rememberFixture).direct, why: "a group chat"},
		"a delegate's":          {args: of("Raj", "", nil), sess: func(*rememberFixture) *db.GetMemorySessionRow { return nil }, why: "a group chat"},
		"the orchestrator's": {args: of("Raj", "", nil), setup: func(f *rememberFixture, d *decider) {
			f.agent, f.here = db.Agent{}, orchestrating(d)
		}, person: raj},
		"where nobody is listed": {args: of("Raj", "", nil), setup: func(f *rememberFixture, _ *decider) { f.here = takerSource{} }, why: "a group chat"},
		"a schedule's": {args: of("Raj", "", nil), sess: func(f *rememberFixture) *db.GetMemorySessionRow {
			return &db.GetMemorySessionRow{ID: f.run.SessionID, Kind: "group", Automated: true}
		}, why: "nobody is speaking"},
		"handed over, or a follow-up's": {args: of("Raj", "", nil), setup: func(f *rememberFixture, _ *decider) { f.run.MessageID = nil }, why: "not started by a person's message"},
		"handed work while at it":       {args: of("Raj", "", nil), setup: func(f *rememberFixture, _ *decider) { f.store.handed = true }, why: "another agent handed this run work"},
		"a phone number":                {args: of("Raj", "text", "call +49 170 1234567"), why: "a phone number"},
		"nobody's":                      {args: of("Raj", "", nil), setup: func(f *rememberFixture, _ *decider) { f.run.UserID = nil }, why: "nobody is speaking"},
		"the store failing":             {args: of("Raj", "", nil), setup: func(_ *rememberFixture, d *decider) { d.err = errors.New("gone") }, why: "could not be written down"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRememberFixture()
			d := &decider{here: map[string]gateway.Someone{"Raj": {ID: raj, UserID: &other}, "Priya": {ID: priya, UserID: &f.person}}}
			f.here = takerSource{hand: d, run: f.run.ID}
			if tc.setup != nil {
				tc.setup(f, d)
			}
			sess := group(f)
			if tc.sess != nil {
				sess = tc.sess(f)
			}
			got, err := f.call(t, sess, tc.args)
			if tc.why != "" {
				if err == nil || !strings.Contains(err.Error(), tc.why) || f.store.count() != 0 {
					t.Fatalf("= %q, %v, %d queued; want refused: %s", got, err, f.store.count(), tc.why)
				}
				return
			}
			if err != nil || !strings.Contains(got, "this chat alone") {
				t.Fatalf("= %q, %v", got, err)
			}
			q := f.store.queued[0]
			if q.Scope != "about" || q.PersonID == nil || *q.PersonID != tc.person || len(f.kicked) != 1 {
				t.Errorf("queued %+v", q)
			}
		})
	}
}
