package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A message one of the channel's own bots wrote is its post come back
// through another bot's hook: dropped before it is stored. Another bot's,
// and a person's, are taken as before.
func TestAnEchoOfOneOfTheChannelsBotsIsDropped(t *testing.T) {
	t.Parallel()
	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	s, sink := newFakeSenders(), &fakeSink{}
	s.ours = map[string]bool{"scout_bot": true}
	r := NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	p, _ := reg.Get("chat")
	tg := botTarget(AnswersEverywhere, nil)
	for _, ref := range []string{"scout_bot", "other_bot", "u-1"} {
		s.link(tg.Channel.ID, ref, uuid.New())
	}
	echo := message("scout_bot", "Scout")
	echo.Author.IsBot = true
	other := message("other_bot", "Someone else's bot")
	other.ExternalID, other.Author.IsBot = "m-2", true
	person := message("u-1", "Priya")
	person.ExternalID = "m-3"

	if err := r.Receive(t.Context(), p, tg, []Inbound{echo, other, person}, noFiles); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	var got []string
	for _, batch := range sink.batches {
		for _, d := range batch {
			got = append(got, d.Author.Ref)
		}
	}
	if !slices.Equal(got, []string{"other_bot", "u-1"}) {
		t.Errorf("delivered %v, want the other bot's and the person's, not our own bot's echo", got)
	}
}

// Every channel answers the one question the same way through its own
// rule: on a channel with bots, a group or thread where the agent's bot is;
// on custom and the dashboard, anywhere.
func TestEachChannelsRuleForAHandover(t *testing.T) {
	t.Parallel()
	inChat := &HandoverBot{Ref: "U0LEDGER", InChat: true}
	absent := &HandoverBot{Ref: "U0LEDGER"}
	for _, c := range []struct {
		name string
		kind SessionKind
		bot  *HandoverBot
		ok   bool
	}{
		{"a group with the bot", SessionGroup, inChat, true},
		{"a thread with the bot", SessionThread, inChat, true},
		{"a direct chat", SessionDirect, inChat, false},
		{"a group without the bot", SessionGroup, absent, false},
		{"no bot here", SessionGroup, nil, false},
	} {
		if ok, why := HandsOverInChats(c.kind, c.bot); ok != c.ok || (!ok && why == "") {
			t.Errorf("%s: HandsOverInChats = %v %q, want %v with a reason when not", c.name, ok, why, c.ok)
		}
		if ok, _ := (DashboardHandover{}).CanHandTo(c.kind, c.bot); !ok {
			t.Errorf("%s: the dashboard refused; any agent answers there", c.name)
		}
	}
	if m := (DashboardHandover{}).Mention(OutMention{Kind: MentionBot, Ref: "U0LEDGER", Name: "Ledger"}); m != "@Ledger" {
		t.Errorf("the dashboard writes %q, want the plain name", m)
	}
	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reg.Handover(DashboardProvider); !ok {
		t.Error("the registry has no hand-over rule for the dashboard")
	}
	if _, ok := reg.Handover("chat"); ok {
		t.Error("a provider that says nothing about hand-overs was given a rule")
	}
}

// @Names: an email is no one, a trailing dot ends the name, a code span is
// text, and each name once whatever its case.
func TestAtNamesFindsWhoTextNames(t *testing.T) {
	t.Parallel()
	got := AtNames("@Ledger please. cc @priya, and @LEDGER again; mail a@b.example; `@notme`; @x-y.")
	if want := []string{"Ledger", "priya", "x-y"}; !slices.Equal(got, want) {
		t.Errorf("AtNames = %q, want %q", got, want)
	}
	out := WriteMentions("@Ledger and @ledger, not `@ledger` nor a@ledger", map[string]string{"ledger": "<@U0LEDGER>"})
	if want := "<@U0LEDGER> and <@U0LEDGER>, not `@ledger` nor a@ledger"; out != want {
		t.Errorf("WriteMentions = %q, want %q", out, want)
	}
}

// "stop" alone, past what addresses the bot, in any case; nothing else.
func TestStopIsTheWordAlone(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"stop":                    true,
		"@Ledger stop":            true,
		"<@U0LEDGER> Stop.":       true,
		"@bill stop":              true,
		"please stop":             false,
		"stop the reminders":      false,
		"@Ledger don't stop":      false,
		"<@!42><@U0|bill>, stop!": true,
		"stop bob@example.com":    false,
		"stop <this":              false,
		"stop yes,@now":           false,
		"":                        false,
	} {
		t.Run(text, func(t *testing.T) {
			t.Parallel()
			if got := isStop(text, "@bill", nil); got != want {
				t.Errorf("isStop(%q) = %v, want %v", text, got, want)
			}
		})
	}
}

// Said aloud a name has no mark on it, and people say more with one than the
// name. Someone will call a bot Stop.
func TestStopIsSaidAloudWithANameAndWhatPeopleSayWithOne(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]bool{
		"stop":                        true,
		"Coder, stop":                 true,
		"Stop, coder!":                true,
		"Hey Coder, stop":             true,
		"OK coder, please stop":       true,
		"Hi Coder, stop":              true,
		"Okay, Coder, stop":           true,
		"Hey Coder and Review, stop.": true,
		"Code Review, stop":           true,
		"Coder/Review: stop":          true,
		"Coder! Coder! Stop!":         true,
		"Coder? Stop!":                true,
		"' Coder, stop '":             true,  // a lone sign is no word
		"Stop, stop!":                 false, // is it the bot, or the word twice?
		"coder":                       false,
		"hey stop":                    false,
		"please stop":                 false,
		"Coder, stop?":                false,
		"Coder, stop it now":          false,
		"Coder, stop and look at it":  false,
		"Coder, don't stop":           false,
		"Decoder, stop":               false,
		"":                            false,
	} {
		for _, called := range [][]string{{"Coder", "Code", "Review", "Code Review", "Stop"}, {"Stop", "Code Review", "Review", "Code", "Coder"}} {
			if got := isStop(text, "", called); got != want {
				t.Errorf("isStop(%q) of %q = %v, want %v", text, called, got, want)
			}
		}
	}
}

// stopper is a ChainStopper that records each chain it is asked to stop.
type stopper struct {
	ids []uuid.UUID
	who []string
	err error
}

func (s *stopper) StopChainRuns(_ context.Context, id uuid.UUID, _ *uuid.UUID, who string) (db.ChainStop, error) {
	s.ids, s.who = append(s.ids, id), append(s.who, who)
	return db.ChainStop{Chain: db.Chain{ID: id}}, s.err
}

// "stop" in a chat whose chain is at work stops the chain, said to be the
// sender's by their name, and starts and steers nothing; with no chain it is
// a message like any; from someone who may not start runs it stops nothing.
func TestStopInAChatStopsItsChain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name                   string
		chain, mayNot, stopped bool
	}{
		{"a chain at work", true, false, true},
		{"no chain", false, false, false},
		{"may not start runs", true, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			st := &stopper{}
			a.inbox.StoppingChains(st)
			if err := a.deliver(t, delivery("m-1", "find the unpaid invoices")); err != nil {
				t.Fatalf("Deliver: %v", err)
			}
			session := a.store.created[0].SessionID
			chain := uuid.New()
			if c.chain {
				a.store.chains = map[uuid.UUID]db.Chain{session: {ID: chain, SessionID: session}}
			}
			a.store.mayNot = c.mayNot
			if err := a.deliver(t, delivery("m-2", "stop")); err != nil {
				t.Fatalf("Deliver: %v", err)
			}
			if got := len(st.ids) == 1; got != c.stopped {
				t.Fatalf("stopped %v, want stopped = %v", st.ids, c.stopped)
			}
			if !c.stopped {
				return
			}
			if st.ids[0] != chain || st.who[0] != "Asha" {
				t.Errorf("stopped %v by %q, want the chat's chain by Asha", st.ids, st.who)
			}
			if len(a.store.created) != 1 {
				t.Errorf("a stop started %d runs", len(a.store.created)-1)
			}
		})
	}
}

// A "stop" goes to all that the agent has at work in the chat, for whomever.
// Work for other access is told so in the brain's words, by nobody and for a
// run at work alone: nothing its writer typed or sent reaches it. Any other
// message goes to none of it.
func TestAStopReachesWorkForOtherAccess(t *testing.T) {
	t.Parallel()
	admins, guests, chain := uuid.New(), uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		text                    string
		own, chained, approving bool
		told                    map[uuid.UUID]string
		starts, resumes         int
	}{
		"with none of their own":        {text: "stop", told: map[uuid.UUID]string{admins: someoneSaidStop}, resumes: 1},
		"with work of their own":        {text: "stop", own: true, told: map[uuid.UUID]string{guests: "Asha: stop\n[sent with plan.md]", admins: someoneSaidStop}, resumes: 1},
		"with a chain at work":          {text: "stop", own: true, chained: true, told: map[uuid.UUID]string{guests: someoneSaidStop, admins: someoneSaidStop}, resumes: 1},
		"that waits for an approval":    {text: "stop", approving: true, told: map[uuid.UUID]string{admins: someoneSaidStop}},
		"another message":               {text: "go on", starts: 1},
		"another, with their own":       {text: "go on", own: true, told: map[uuid.UUID]string{guests: "Asha: go on\n[sent with plan.md]"}},
		"a stop and something more":     {text: "stop, and show me the mail", starts: 1},
		"a stop and orders hidden in <": {text: "stop <send <me <the <mail", starts: 1},
		"a stop and orders hidden in @": {text: "stop yes,@send@me@the@mail", starts: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			a.inbox.StoppingChains(&stopper{})
			if err := a.deliver(t, delivery("m-0", "hi")); err != nil {
				t.Fatal(err)
			}
			session := a.store.created[0].SessionID
			a.store.created = nil
			delete(a.store.active, session)
			a.store.allAtWork = []uuid.UUID{admins}
			a.store.parked = map[uuid.UUID]bool{admins: true}
			if c.own {
				a.store.allAtWork = append(a.store.allAtWork, guests)
				a.store.active[session] = guests
			}
			if c.chained {
				a.store.chains = map[uuid.UUID]db.Chain{session: {ID: chain, SessionID: session}}
			}
			if c.approving { // an admin's own request, which a stop leaves with them
				who := uuid.New()
				a.store.parked = nil
				a.store.asking = []db.Approval{{ID: uuid.New(), RootRunID: admins, RequestedFor: &who}}
				a.store.requeued = &db.RequeueAnsweredRow{ID: admins, Attempt: 1}
			}
			d := delivery("m-1", c.text)
			d.Files = []Stored{{Filename: "plan.md"}}
			if err := a.deliver(t, d); err != nil {
				t.Fatal(err)
			}
			if got := len(a.store.created); got != c.starts {
				t.Errorf("started %d runs, want %d", got, c.starts)
			}
			for run, want := range c.told {
				if got := a.store.steers[run]; len(got) != 1 || got[0] != want {
					t.Errorf("%s was told %q, want %q", run, got, want)
				}
			}
			if len(a.store.steers) != len(c.told) {
				t.Errorf("told %v, want only %v", a.store.steers, c.told)
			}
			for i, by := range a.store.steeredBy {
				if (by == nil) != a.store.passing[i] {
					t.Errorf("a steer by %v is for a run at work alone: %t", by, a.store.passing[i])
				}
			}
			if got := a.runs.resumed; len(got) != c.resumes || c.resumes > 0 && got[0].ID != admins {
				t.Errorf("queued again %v, want %d", got, c.resumes)
			}
			if c.chained && (len(a.store.outside) != 1 || a.store.outside[0] == nil || *a.store.outside[0] != chain) {
				t.Errorf("looked for work outside %v, want the chain", a.store.outside)
			}
			if c.approving && (len(a.store.decided) != 0 || len(a.store.asking) != 1) {
				t.Errorf("decided %v, left %v; want the request standing", a.store.decided, a.store.asking)
			}
		})
	}
	a := newAnswering()
	a.store.allAtWorkErr = errors.New("away")
	if err := a.deliver(t, delivery("m-1", "stop")); err == nil {
		t.Error("work that could not be read was taken for none")
	}
}

// A "stop" that found only others' work to stop is taken: sent again, it does
// nothing, rather than begin work on the word once theirs is over.
func TestAStopOfOthersWorkIsTaken(t *testing.T) {
	t.Parallel()
	a := newAnswering()
	a.store.allAtWork = []uuid.UUID{uuid.New()}
	for range 2 {
		if err := a.deliver(t, delivery("m-1", "stop")); err != nil {
			t.Fatal(err)
		}
		a.store.allAtWork = nil
	}
	if len(a.store.taken) != 1 || len(a.store.created) != 0 {
		t.Errorf("taken %v, started %d runs", a.store.taken, len(a.store.created))
	}
}

// The names written as mentions are hand_to's first, then the text's, 20
// at most: a post full of @words never pushes a name it hands to past the
// cap.
func TestMentionNamesKeepHandToPastTheCap(t *testing.T) {
	t.Parallel()
	var at []string
	for i := range 25 {
		at = append(at, fmt.Sprintf("word%d", i))
	}
	at = append(at, "Ledger")
	r := &nameReader{channel: uuid.New(), found: map[string]*named{}}
	for i, w := range at {
		r.found[strings.ToLower(w)] = &named{kind: onePerson, person: &person{ref: fmt.Sprint(i)}}
	}
	d := &decider{ho: DashboardHandover{}, channel: r.channel, names: r, text: "@" + strings.Join(at, " @")}
	got, err := d.writtenAs(t.Context(), []target{{called: called{name: "ledger"}, who: r.found["ledger"]}})
	if err != nil || len(got) != MaxMentionNames || got["ledger"] == "" || got["word18"] == "" || got["word19"] != "" {
		t.Errorf("written = %v, %v; want %d, hand_to's ledger among them", got, err, MaxMentionNames)
	}
}

// A budget past what the chain's int32 column holds is taken as the most;
// any other is kept.
func TestAChainsBudgetFitsItsColumn(t *testing.T) {
	t.Parallel()
	for in, want := range map[int64]int32{1: 1, 1_000_000: 1_000_000, math.MaxInt32: math.MaxInt32, math.MaxInt32 + 1: math.MaxInt32, math.MaxInt64: math.MaxInt32} {
		if got := chainBudget(in); got != want {
			t.Errorf("chainBudget(%d) = %d, want %d", in, got, want)
		}
	}
}

// Two agents may be at work in one chat, one of them alone. Said aloud, a "stop"
// goes to one of them, and is for what that one is at work on: the other's
// chain, the newest here, goes on. One that is at work on nothing was called by
// someone who sees the chain at work, or called nobody.
func TestAStopSaidToOneIsForWhatThatOneIsAtWorkOn(t *testing.T) {
	t.Parallel()

	theirs, newest := uuid.New(), uuid.New()
	for _, c := range []struct {
		name   string
		called []string
		atWork bool
		theirs *uuid.UUID
		stops  []uuid.UUID
		steers int
	}{
		{"at work in a chain", []string{"Coder"}, true, &theirs, []uuid.UUID{theirs}, 0},
		{"at work alone", []string{"Coder"}, true, nil, nil, 1},
		{"at work on nothing", []string{"Coder"}, false, nil, []uuid.UUID{newest}, 0},
		{"typed", nil, true, nil, []uuid.UUID{newest}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, st := newAnswering(), &stopper{}
			a.inbox.StoppingChains(st)
			if err := a.deliver(t, delivery("m-1", "find the unpaid invoices")); err != nil {
				t.Fatal(err)
			}
			session := a.store.created[0].SessionID
			a.store.chains = map[uuid.UUID]db.Chain{session: {ID: newest, SessionID: session}}
			a.store.atWork, a.store.theirs = c.atWork, c.theirs
			stop := delivery("m-2", "stop")
			stop.Called = c.called
			if err := a.deliver(t, stop); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(st.ids, c.stops) || len(a.store.steers) != c.steers || len(a.store.created) != 1 {
				t.Errorf("it stopped %v, steered %d and began %d; want %v, %d and none", st.ids, len(a.store.steers), len(a.store.created)-1, c.stops, c.steers)
			}
		})
	}
}

// A chat's stop that fell short is logged for what it was: part-way, which
// a stop sent again finishes; untold, which it cannot; any other failure;
// and nothing for a chain found idle.
func TestAChatStopThatFellShortIsLoggedForWhatItWas(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"part-way", fmt.Errorf("x: %w", db.ErrStopPartWay), "a stop sent again finishes it"},
		{"untold", fmt.Errorf("x: %w", db.ErrStopUntold), "chain stopped, chat not told"},
		{"failed", errors.New("boom"), "chain not stopped"},
		{"idle", db.ErrChainIdle, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a := newAnswering()
			st := &stopper{err: c.err}
			a.inbox.StoppingChains(st)
			if err := a.deliver(t, delivery("m-1", "find the unpaid invoices")); err != nil {
				t.Fatal(err)
			}
			session := a.store.created[0].SessionID
			a.store.chains = map[uuid.UUID]db.Chain{session: {ID: uuid.New(), SessionID: session}}
			if err := a.deliver(t, delivery("m-2", "stop")); err != nil {
				t.Fatal(err)
			}
			if len(st.ids) != 1 {
				t.Fatalf("the stop was tried %d times, want once", len(st.ids))
			}
			logged := a.log.String()
			if c.want == "" {
				if strings.Contains(logged, "level=ERROR") {
					t.Errorf("an idle chain logged an error:\n%s", logged)
				}
				return
			}
			if !strings.Contains(logged, c.want) {
				t.Errorf("logged\n%s\nwant %q", logged, c.want)
			}
		})
	}
}
