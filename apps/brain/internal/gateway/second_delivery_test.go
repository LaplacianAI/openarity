package gateway

import (
	"testing"

	"github.com/google/uuid"
)

// botsOf is one channel seen through two of its bots, each speaking for an
// agent of its own.
func botsOf() (a, b Channel) {
	ch, team := uuid.New(), uuid.New()
	botA, botB := uuid.New(), uuid.New()
	a = Channel{ID: ch, TeamID: team, BotID: &botA, AgentID: anAgent()}
	b = Channel{ID: ch, TeamID: team, BotID: &botB, AgentID: anAgent()}
	return a, b
}

// Slack sends a thread's message to every app in it. The message is stored
// once; the second bot's delivery asks its own agent, starting its run with
// the stored message; a repeat through either bot after that is the retry
// it is.
func TestASecondBotsDeliveryAsksItsOwnAgent(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	a, b := botsOf()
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
	a, b := botsOf()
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
	a, b := botsOf()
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
