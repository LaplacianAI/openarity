package gateway

import (
	"slices"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
)

// mentioning is a group message that mentions Dharshini by LID and
// Dheekshitha by number, as the WhatsApp holder hands it over.
func mentioning(externalID string) Delivery {
	d := delivery(externalID, "ask @55293492875486 and @919876543210 about the walk")
	d.Session = Session{Ref: "room-1", Kind: SessionDirect}
	d.Mentions = []Mention{
		{SenderRef: "55293492875486@lid", DisplayName: "Dharshini", Token: "@55293492875486", Handle: "@55293492875486"},
		{SenderRef: "919876543210@s.whatsapp.net", DisplayName: "Dheekshitha", Token: "@919876543210", Handle: "@180204043514073"},
	}
	return d
}

const shownMentioning = "ask Dharshini (@55293492875486) and Dheekshitha (@180204043514073) about the walk"

// A run reads who a message mentions, never the number written for one; the
// message is kept as it was sent, with how its mentions are shown beside it.
func TestARunReadsWhoAMessageMentions(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, mentioning("m-1")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.created[0].Input; got != shownMentioning {
		t.Errorf("the run reads %q; want %q", got, shownMentioning)
	}
	stored := a.store.stored[a.ch.ID.String()+"/m-1"]
	if !strings.Contains(stored.Text, "@919876543210") {
		t.Errorf("stored text %q; want it as it was sent", stored.Text)
	}
	if got := mention.Render(stored.Text, stored.Mentions); got != shownMentioning {
		t.Errorf("the kept mentions show %q; want %q", got, shownMentioning)
	}
}

// A steer shows the mentions by name too.
func TestASteerReadsWhoItMentions(t *testing.T) {
	t.Parallel()

	a := newAnswering()
	if err := a.deliver(t, delivery("m-1", "first")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	d := mentioning("m-2")
	d.Session = Session{Ref: "c-1", Kind: SessionDirect}
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.steers[a.store.created[0].ID]; len(got) != 1 || got[0] != "Asha: "+shownMentioning {
		t.Errorf("steers = %q; want the mentions by name", got)
	}
}

// What is kept of a message's mentions is each name cleaned as a sender's
// is, under mention.Kept's rules.
func TestAMessagesMentionsAreKeptWithTheirNamesCleaned(t *testing.T) {
	t.Parallel()

	d := delivery("m-1", "ask @1000 and @1001")
	d.Mentions = []Mention{
		{SenderRef: "a", DisplayName: "Ravi\u202e\n", Token: "@1000"},
		{SenderRef: "b", DisplayName: "Asha", Token: "@1001", Handle: "not a handle"},
	}
	want := []mention.Named{{Token: "@1000", Name: "Ravi"}, {Token: "@1001", Name: "Asha"}}
	if got := kept(d); !slices.Equal(got, want) {
		t.Errorf("kept %+v; want %+v", got, want)
	}
}

// A mention that breaks the rules (its token not in the text, or too long)
// is dropped, never the message: the message is delivered and read as sent.
func TestABadMentionIsDroppedNotTheMessage(t *testing.T) {
	t.Parallel()

	d := delivery("m-1", "hello there")
	d.Mentions = []Mention{
		{SenderRef: "x", DisplayName: "Ravi", Token: "@777"},
		{SenderRef: "y", DisplayName: "Asha", Token: "@" + strings.Repeat("9", mention.TokenMax)},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate: %v; want a bad mention to be no reason to refuse the message", err)
	}
	a := newAnswering()
	if err := a.deliver(t, d); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if got := a.store.created[0].Input; got != "hello there" {
		t.Errorf("the run reads %q; want the message as sent", got)
	}
	if got := a.store.stored[a.ch.ID.String()+"/m-1"].Mentions; got != nil {
		t.Errorf("kept %s; want nothing", got)
	}
}

// The account's own mention is shown as "you", whatever name it carries, and
// nobody else's name may be "you".
func TestTheAccountIsShownAsYou(t *testing.T) {
	t.Parallel()

	d := delivery("m-1", "@111111 ask @222222222 now")
	d.Mentions = []Mention{
		{SenderRef: "us", DisplayName: "Shrijeeth", IsUs: true, Token: "@111111"},
		{SenderRef: "them", DisplayName: "you", Token: "@222222222"},
	}
	if got := mention.Show(d.Text, kept(d)); got != "you ask someone now" {
		t.Errorf("shown %q; want the account as you, and nobody else", got)
	}
}
