package gateway

import (
	"fmt"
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
	want := []mention.Named{
		{Token: "@55293492875486", Name: "Dharshini", Handle: "@55293492875486"},
		{Token: "@919876543210", Name: "Dheekshitha", Handle: "@180204043514073"},
	}
	if got := mention.Decode(stored.Mentions); !slices.Equal(got, want) {
		t.Errorf("kept mentions %+v; want %+v", got, want)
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

// What is kept of a message's mentions: only those whose showing changes the
// text, each name cleaned as a sender's is, and no more than mentionsKept.
func TestAMessageKeepsOnlyTheMentionsWorthShowing(t *testing.T) {
	t.Parallel()

	var ms []Mention
	for i := range mentionsKept + 5 {
		ms = append(ms, Mention{SenderRef: fmt.Sprint(i), DisplayName: "Ravi\u202e\n", Token: fmt.Sprintf("@%d", 1000+i)})
	}
	ms = append([]Mention{
		{SenderRef: "us", IsUs: true},
		{SenderRef: "lid", Token: "@555", Handle: "@555"},
	}, ms...)

	got := named(ms)
	if len(got) != mentionsKept {
		t.Fatalf("kept %d; want %d", len(got), mentionsKept)
	}
	if got[0].Token != "@1000" || got[0].Name != "Ravi" {
		t.Errorf("first kept %+v; want @1000, named Ravi, cleaned", got[0])
	}
}

// A mention's token must be in the text, and its token and handle are
// bounded, so a model is never shown a sentence in someone's place.
func TestAMentionsTokenIsInTheTextAndBounded(t *testing.T) {
	t.Parallel()

	for name, m := range map[string]Mention{
		"token not in the text": {SenderRef: "x", Token: "@777"},
		"long token":            {SenderRef: "x", Token: "@" + strings.Repeat("9", MentionTokenMax)},
		"long handle":           {SenderRef: "x", Handle: strings.Repeat("h", MentionTokenMax+1)},
	} {
		in := valid()
		in.Text += " @" + strings.Repeat("9", MentionTokenMax)
		in.Mentions = []Mention{m}
		if err := in.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	in := valid()
	in.Text = "ask @123"
	in.Mentions = []Mention{{SenderRef: "x", Token: "@123", Handle: "@123"}}
	if err := in.Validate(); err != nil {
		t.Errorf("a token in the text: %v", err)
	}
}
