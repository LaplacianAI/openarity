package gateway

import (
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// botsOf is one channel seen through two of its bots, each speaking for an
// agent of its own, as the store knows them.
func botsOf(store *inboxStore) (a, b Channel) {
	ch, team := uuid.New(), uuid.New()
	botA, botB := uuid.New(), uuid.New()
	a = Channel{ID: ch, TeamID: team, BotID: &botA, AgentID: anAgent()}
	b = Channel{ID: ch, TeamID: team, BotID: &botB, AgentID: anAgent()}
	store.botAgent = map[uuid.UUID]uuid.UUID{botA: *a.AgentID, botB: *b.AgentID}
	return a, b
}

// Slack sends a thread's message to every app in it. The message is stored
// once; the second bot's delivery asks its own agent, starting its run with
// the stored message; a repeat through either bot after that is the retry
// it is.
func TestASecondBotsDeliveryAsksItsOwnAgent(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	msg := delivery("m-1", "both of you, the invoices")
	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through a: %v", err)
	}
	if len(store.created) != 1 {
		t.Fatalf("%d runs after the first delivery, want 1", len(store.created))
	}
	// The run is a's agent's: b's agent has none at work.
	store.named[store.created[0].ID] = true

	if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.stored) != 1 || len(store.created) != 2 {
		t.Fatalf("%d messages, %d runs; want the message once and a run for each bot", len(store.stored), len(store.created))
	}
	if len(store.steers) != 0 {
		t.Errorf("a's run at work was steered %d times; b's delivery is b's agent's", len(store.steers))
	}
	second := store.created[1]
	message := store.ids[a.ID.String()+"/m-1"]
	if second.BotID == nil || *second.BotID != *b.BotID || second.MessageID == nil || *second.MessageID != message {
		t.Errorf("second run %+v, want b's, for the stored message", second)
	}
	if last := store.consumed[len(store.consumed)-1]; last.RunID != second.ID || last.Only == nil || *last.Only != message {
		t.Errorf("the second run took %+v, want the stored message", last)
	}

	asked, steered := len(store.asked), len(store.steers)
	for _, ch := range []Channel{a, b} {
		if err := inbox.Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver again: %v", err)
		}
	}
	if len(store.created) != 2 || len(store.asked) != asked || len(store.steers) != steered {
		t.Errorf("repeats made %d runs, %d asks, %d steers; want nothing new", len(store.created), len(store.asked)-asked, len(store.steers)-steered)
	}
}

// A repeat of what was an answer (a typed code, a tap) is never asked again
// of another agent: it acted once.
func TestARepeatOfAnAnswerIsDropped(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	msg := delivery("m-1", "yes 7K2F")
	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	key := a.ID.String() + "/m-1"
	stored := store.stored[key]
	stored.Answer = true
	store.stored[key] = stored
	runs, asked, steered := len(store.created), len(store.asked), len(store.steers)

	if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.created) != runs || len(store.asked) != asked || len(store.steers) != steered {
		t.Errorf("a repeat of an answer was asked of an agent again")
	}
}

// The files of a repeat are already kept on the first; fetched again, they
// are tombstoned, never attached twice.
func TestARepeatsFilesAreTombstoned(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	inbox := inboxFor(store)
	first := delivery("m-1", "the invoice")
	first.Files = []Stored{{ObjectKey: "k-first", MediaType: "application/pdf", SizeBytes: 3, Filename: "inv.pdf"}}
	if err := inbox.Deliver(t.Context(), a, []Delivery{first}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	store.named[store.created[0].ID] = true
	again := first
	again.Files = []Stored{{ObjectKey: "k-again", MediaType: "application/pdf", SizeBytes: 3, Filename: "inv.pdf"}}
	if err := inbox.Deliver(t.Context(), b, []Delivery{again}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.attachments) != 1 {
		t.Errorf("%d attachments, want the first delivery's only", len(store.attachments))
	}
	var tombstoned bool
	for _, r := range store.reserved {
		for _, k := range r.ObjectKeys {
			tombstoned = tombstoned || k == "k-again" && r.HoldSeconds == 0
		}
	}
	if !tombstoned {
		t.Errorf("reserved %+v, want the repeat's file tombstoned", store.reserved)
	}
}

// A channel with no bots (custom, the dashboard) has one way in: a repeat is
// always a retry.
func TestARepeatOnAChannelWithNoBotsIsARetry(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}
	msg := delivery("m-1", "hi")
	inbox := inboxFor(store)
	for range 2 {
		if err := inbox.Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
		store.named = map[uuid.UUID]bool{}
		for _, r := range store.created {
			store.named[r.ID] = true
		}
	}
	if len(store.created) != 1 {
		t.Errorf("%d runs, want 1", len(store.created))
	}
}

// Whoever answers a repeat decides whether it was asked already: in a
// conversation started with an agent, that agent answers through either
// bot, so a repeat through the other bot is the retry it is.
func TestARepeatInAConversationOfOneAgentIsARetry(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	msg := delivery("m-1", "the invoices")
	msg.Session.Agent = a.AgentID
	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	store.named[store.created[0].ID] = true
	asked := len(store.asked)
	if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.created) != 1 || len(store.asked) != asked {
		t.Errorf("%d runs, %d new asks; want the conversation's agent asked once", len(store.created), len(store.asked)-asked)
	}
}

// A repeat that no one here would answer (a bot with no agent), or that
// comes from another chat, is dropped.
func TestARepeatNoOneAnswersOrFromAnotherChatIsDropped(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(b *Channel, m *Delivery){
		"no agent":     func(b *Channel, _ *Delivery) { b.AgentID = nil },
		"another chat": func(_ *Channel, m *Delivery) { m.Session.Ref = "c-2" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newInboxStore()
			a, b := botsOf(store)
			msg := delivery("m-1", "hello")
			inbox := inboxFor(store)
			if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
				t.Fatalf("Deliver: %v", err)
			}
			store.named[store.created[0].ID] = true
			again := msg
			change(&b, &again)
			asked := len(store.asked)
			if err := inbox.Deliver(t.Context(), b, []Delivery{again}); err != nil {
				t.Fatalf("Deliver through b: %v", err)
			}
			if len(store.created) != 1 || len(store.asked) != asked {
				t.Errorf("%d runs, %d new asks; want the repeat dropped", len(store.created), len(store.asked)-asked)
			}
		})
	}
}

// A retry of a message that asked no one (in a group, naming no bot) is
// decided again as the first was, and asks no one again.
func TestARetryOfAMessageThatAskedNoOneAsksNoOne(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, _ := botsOf(store)
	msg := delivery("m-1", "morning all")
	msg.Session = Session{Ref: "g-1", Kind: SessionGroup}
	inbox := inboxFor(store)
	for range 2 {
		if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	if len(store.stored) != 1 || len(store.created) != 0 || len(store.asked) != 0 {
		t.Errorf("%d messages, %d runs, %d asks; want one message asking no one", len(store.stored), len(store.created), len(store.asked))
	}
}

// A sender who may not start runs is gated on a repeat through a second bot
// as on the first delivery: the message is kept once, and no agent is asked.
func TestARepeatIsGatedAsTheFirstDeliveryWas(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	store.mayNot = true
	a, b := botsOf(store)
	msg := delivery("m-1", "both of you, the invoices")
	inbox := inboxFor(store)
	for _, ch := range []Channel{a, b} {
		if err := inbox.Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	if len(store.stored) != 1 || len(store.created) != 0 || len(store.asked) != 0 {
		t.Errorf("%d messages, %d runs, %d asks; want one message asking no one", len(store.stored), len(store.created), len(store.asked))
	}
}

// A "stop" said aloud with nothing at work asks no one, so its repeat looks as
// one whose first delivery failed. It goes on only for whom was at work when it
// was said: anything else at work by now began since, and says why it stops
// nothing again.
func TestAStopSaidAgainIsForWhatWasAtWorkWhenItWasSaid(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name          string
		atWork        bool
		steers, asked int
		why           string
	}{
		{"nothing then", false, 0, 0, nothingToStop},
		{"at work then", true, 1, 1, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			store := newInboxStore()
			a, _ := botsOf(store)
			inbox := inboxFor(store)
			stop := delivery("m-1", "Coder, stop")
			stop.Called = []string{"Coder"}
			if first, err := inbox.DeliverOne(t.Context(), a, stop); err != nil || first.Unanswered != nothingToStop {
				t.Fatalf("first: %+v (%v)", first, err)
			}
			if _, err := inbox.DeliverOne(t.Context(), a, delivery("m-2", "Coder, find the invoices")); err != nil {
				t.Fatal(err)
			}
			steered, asked := len(store.steers), len(store.asked)

			store.atWork = c.atWork
			stop.Files = []Stored{{ObjectKey: "k-again", MediaType: "application/pdf", SizeBytes: 3, Filename: "inv.pdf"}}
			again, err := inbox.DeliverOne(t.Context(), a, stop)
			if err != nil || again.Unanswered != c.why || len(store.steers)-steered != c.steers || len(store.asked)-asked != c.asked || len(store.created) != 1 {
				t.Errorf("again: %+v (%v), %d steers, %d asks, %d runs; want %q, %d, %d, the one run", again, err,
					len(store.steers)-steered, len(store.asked)-asked, len(store.created), c.why, c.steers, c.asked)
			}
			for _, asked := range store.whenSaid {
				if asked.MessageID != store.ids[a.ID.String()+"/m-1"] || *asked.AgentID != *a.AgentID || asked.Builder {
					t.Errorf("asked %+v, want of the first message and this agent", asked)
				}
			}
		})
	}

	store := newInboxStore()
	a, _ := botsOf(store)
	stop := delivery("m-1", "Coder, stop")
	stop.Called = []string{"Coder"}
	if _, err := inboxFor(store).DeliverOne(t.Context(), a, stop); err != nil {
		t.Fatal(err)
	}
	store.whenSaidErr = errors.New("the database went away")
	for _, id := range []string{"m-1", "m-2"} { // said again, and for the first time
		stop.ExternalID = id
		if _, err := inboxFor(store).DeliverOne(t.Context(), a, stop); !errors.Is(err, store.whenSaidErr) {
			t.Errorf("%s, with a store that fails: %v, want it told", id, err)
		}
	}
	store.whenSaidErr = nil
	stop.ExternalID = "m-3"
	store.chains = map[uuid.UUID]db.Chain{store.calls[0].SessionID: {ID: uuid.New()}}
	if _, err := inboxFor(store).DeliverOne(t.Context(), a, stop); err != nil {
		t.Fatal(err)
	}
	store.takenErr = errors.New("the database went away again")
	for _, id := range []string{"m-3", "m-4"} {
		stop.ExternalID = id
		if _, err := inboxFor(store).DeliverOne(t.Context(), a, stop); !errors.Is(err, store.takenErr) {
			t.Errorf("%s, with a store that fails: %v, want it told", id, err)
		}
	}
}

// A "stop" that did not get through is sent again. It is for the chain it was
// taken for, though another agent has begun a newer one since, and for none
// once that one is over. Another bot that gets the same typed message has a
// stop of its own.
func TestAStopSentAgainIsForTheChainItWasTakenFor(t *testing.T) {
	t.Parallel()

	first, newer := uuid.New(), uuid.New()
	for name, called := range map[string][]string{"said to one": {"Coder"}, "typed": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store, st := newInboxStore(), &stopper{err: errors.New("the brain ended")}
			a, b := botsOf(store)
			inbox := inboxFor(store).StoppingChains(st)
			told := func(bot Channel, want ...uuid.UUID) {
				t.Helper()
				stop := delivery("m-2", "stop")
				stop.Called = called
				if err := inbox.Deliver(t.Context(), bot, []Delivery{stop}); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(st.ids, want) {
					t.Errorf("it stopped %v, want %v", st.ids, want)
				}
			}
			if err := inbox.Deliver(t.Context(), a, []Delivery{delivery("m-1", "find the unpaid invoices")}); err != nil {
				t.Fatal(err)
			}
			session := store.created[0].SessionID
			store.chains = map[uuid.UUID]db.Chain{session: {ID: first, SessionID: session}}
			store.atWork, store.theirs = called != nil, &first
			told(a, first)

			store.chains[session], store.older = db.Chain{ID: newer, SessionID: session}, []uuid.UUID{first}
			told(a, first, first)
			store.older, store.atWork = nil, false
			told(a, first, first)
			if called == nil {
				told(b, first, first, newer)
			}
		})
	}
}

// A typed one is a message like any where nothing is at work, so its repeat is
// what any is: here from someone who may not start runs, and is told so again.
func TestATypedStopSaidAgainIsDecidedAsAnyMessage(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	store.mayNot = true
	a, _ := botsOf(store)
	for range 2 {
		got, err := inboxFor(store).DeliverOne(t.Context(), a, delivery("m-1", "stop"))
		if err != nil || got.Unanswered != mayNotStart {
			t.Errorf("%+v (%v), want why it is not answered", got, err)
		}
	}
	if len(store.whenSaid) != 0 {
		t.Error("asked what was at work for a stop nobody said aloud")
	}
}

// A bot named by its word in a group, where it answers only direct chats,
// keeps the message asking no one, however often it is delivered.
func TestABotNamedWhereItDoesNotAnswerAsksNoOne(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	_, b := botsOf(store)
	b.AnswersIn, b.TriggerWord = AnswersInDirect, "@ledger"
	msg := delivery("m-1", "@ledger the totals?")
	msg.Session = Session{Ref: "g-1", Kind: SessionGroup}
	inbox := inboxFor(store)
	for range 2 {
		if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	if len(store.stored) != 1 || len(store.created) != 0 || len(store.asked) != 0 {
		t.Errorf("%d messages, %d runs, %d asks; want one message asking no one", len(store.stored), len(store.created), len(store.asked))
	}
}

// A repeat in a conversation no one answers is not claimed: nothing is
// asked of the store, and its files are left to the hold that reserved
// them rather than tombstoned for an answer that will not come.
func TestARepeatNoOneAnswersIsNotClaimed(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, _ := botsOf(store)
	delete(store.botAgent, *a.BotID)
	a.AgentID = nil
	inbox := inboxFor(store)
	msg := delivery("m-1", "the invoice")
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	again := msg
	again.Files = []Stored{{ObjectKey: "k-again", MediaType: "application/pdf", SizeBytes: 3, Filename: "inv.pdf"}}
	if err := inbox.Deliver(t.Context(), a, []Delivery{again}); err != nil {
		t.Fatalf("Deliver again: %v", err)
	}
	for _, r := range store.reserved {
		for _, k := range r.ObjectKeys {
			if k == "k-again" && r.HoldSeconds == 0 {
				t.Errorf("the repeat's file was tombstoned: %+v", r)
			}
		}
	}
	if len(store.created) != 0 {
		t.Errorf("%d runs, want none", len(store.created))
	}
}

// A message from before message_asks that a run took, delivered again
// through a second bot after the deploy, is the retry it is: no second run.
func TestARepeatOfAMessageFromBeforeIsARetry(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	msg := delivery("m-1", "both of you, the invoices")
	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through a: %v", err)
	}
	// a's run is a's agent's: b's has none at work to steer.
	store.named[store.created[0].ID] = true
	message := store.ids[a.ID.String()+"/m-1"]
	delete(store.askedBots, message)
	store.fromBefore = map[uuid.UUID]bool{message: true}
	if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.created) != 1 || len(store.steers) != 0 {
		t.Errorf("%d runs, %d steers; want the first delivery's run only", len(store.created), len(store.steers))
	}
}

// A message with no ask row that is not from before, delivered through a
// second bot, asks that bot's agent: its own run.
func TestARepeatOfAMessageAskingNoOneByRowAsksTheSecondBot(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf(store)
	msg := delivery("m-1", "both of you, the invoices")
	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), a, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through a: %v", err)
	}
	store.named[store.created[0].ID] = true
	delete(store.askedBots, store.ids[a.ID.String()+"/m-1"])
	if err := inbox.Deliver(t.Context(), b, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver through b: %v", err)
	}
	if len(store.created) != 2 || store.created[1].BotID == nil || *store.created[1].BotID != *b.BotID {
		t.Errorf("runs %+v; want a second, b's", store.created)
	}
}
