package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// decider is a HandoverDecider that answers each call with decision and err.
type decider struct {
	decision gateway.HandoverDecision
	err      error
	calls    int

	takers    gateway.Takers
	takerIDs  []uuid.UUID
	takersErr error
	// asked is each run whose takers were read, and most the most of them.
	asked []uuid.UUID
	most  int32

	// here is who each name in the chat is, channel and chat which it is.
	here    map[string]gateway.Someone
	channel uuid.UUID
	chat    string
	chatErr error
}

func (d *decider) WhoIs(_ context.Context, _ uuid.UUID, name string) (gateway.Someone, string, error) {
	if who, ok := d.here[name]; ok {
		return who, "", d.err
	}
	return gateway.Someone{}, "no one known to be in this chat is called " + name, d.err
}

func (d *decider) ChatOf(context.Context, uuid.UUID) (uuid.UUID, string, error) {
	return d.channel, d.chat, d.chatErr
}

func (d *decider) Takers(_ context.Context, run uuid.UUID, most, _ int32) (gateway.Takers, error) {
	d.asked, d.most = append(d.asked, run), most
	t := d.takers
	if most == 0 {
		// Total is read off the rows, so none of either.
		t.Agents, t.Total = nil, 0
	}
	return t, d.takersErr
}

func (d *decider) TakerIDs(_ context.Context, run uuid.UUID) ([]uuid.UUID, error) {
	d.asked = append(d.asked, run)
	return d.takerIDs, d.takersErr
}

func (d *decider) DecideHandovers(_ context.Context, _ uuid.UUID, _ int32, text string, _ []string) (gateway.HandoverDecision, error) {
	d.calls++
	if d.decision.Text == "" {
		d.decision.Text = text
	}
	return d.decision, d.err
}

func handingFixture(d *decider) *replyFixture {
	f := newReplyFixture(toChannel)
	f.builder.WithHandovers(d, nil)
	f.builder.kickHandovers = func(_ uuid.UUID, seq int32) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.kicked = append(f.kicked, -seq)
	}
	return f
}

// A reply is said before its hand-overs are decided, so deciding them
// failing still sends it, and the agent is told what failed beside "Sent.",
// never that nothing went out.
func TestAHandoverThatFailsStillSendsThePost(t *testing.T) {
	t.Parallel()
	f := handingFixture(&decider{err: errors.New("deadlock detected")})

	got, err := f.reply(t, `{"text":"@ledger send the reminders","hand_to":["ledger"]}`)
	if err != nil {
		t.Fatalf("reply = %v, want it sent and the failure told", err)
	}
	// The model is told in the brain's own words; the error's text (SQL,
	// ids) is logged, never shown to it.
	if !strings.HasPrefix(got, "Sent.") || !strings.Contains(got, "nothing was handed over") || strings.Contains(got, "deadlock") {
		t.Errorf("told %q, want Sent. and a fixed note, without the error", got)
	}
	if len(f.store.replies) != 1 || f.store.replies[0].Text != "@ledger send the reminders" {
		t.Errorf("replies = %+v, want the post as written", f.store.replies)
	}
}

// Hand-overs written but not on the conversation's record: the post goes
// out with its mentions, the run it handed to is kicked, and the agent is
// told both what was handed over and what was not recorded.
func TestAHandoverNotRecordedIsStillDelivered(t *testing.T) {
	t.Parallel()
	d := &decider{decision: gateway.HandoverDecision{
		Text:     "<@U0LEDGER> send the reminders",
		Outcomes: []gateway.HandoverOutcome{{To: "ledger", State: gateway.OutcomePending, Hop: 1, Limit: 5}},
	}}
	f := handingFixture(d)
	// The said event is written; the handed one fails.
	f.builder.noteSeq = func(_ context.Context, _ uuid.UUID, _, kind string, p any) (int32, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.notes = append(f.notes, sentNote{kind, p})
		if kind == "handed" {
			return 0, errors.New("the conversation is gone")
		}
		return int32(6 + len(f.notes)), nil
	}

	got, err := f.reply(t, `{"text":"@ledger send the reminders","hand_to":["ledger"]}`)
	if err != nil {
		t.Fatalf("reply = %v", err)
	}
	if !strings.Contains(got, "Handed to ledger (hand-over 1 of 5); it answers in this chat. Leave its part to it.") || !strings.Contains(got, "not on the conversation's record") {
		t.Errorf("told %q, want the hand-over and that it is not recorded", got)
	}
	if len(f.store.replies) != 1 || f.store.replies[0].Text != "<@U0LEDGER> send the reminders" {
		t.Errorf("replies = %+v, want the post with its mention written", f.store.replies)
	}
	if !containsSeq(f.kicked, -7) {
		t.Errorf("kicked %v, want the hand-overs kicked", f.kicked)
	}
}

// The handed event names the reply that made it by its call, as the said
// event does, so a client marks the post and not another of the same run.
func TestAHandedEventNamesItsReply(t *testing.T) {
	t.Parallel()
	f := handingFixture(&decider{decision: gateway.HandoverDecision{
		Outcomes: []gateway.HandoverOutcome{{To: "ledger", State: gateway.OutcomePending, Hop: 1, Limit: 5}},
	}})
	if _, err := f.reply(t, `{"text":"@ledger send the reminders","hand_to":["ledger"]}`); err != nil {
		t.Fatal(err)
	}
	var said, handed string
	for _, n := range f.notes {
		switch p := n.payload.(type) {
		case stream.Said:
			said = p.ToolCallID
		case handoverEvent:
			handed = p.Call
		}
	}
	if said == "" || handed != said {
		t.Errorf("handed names the call %q, want the said event's %q", handed, said)
	}
}

// A reply naming nobody decides nothing and says only "Sent.".
func TestAReplyWithNoHandToSaysOnlySent(t *testing.T) {
	t.Parallel()
	d := &decider{}
	f := handingFixture(d)
	got, err := f.reply(t, `{"text":"done"}`)
	if err != nil || !strings.HasPrefix(got, "Sent. Carry on") {
		t.Errorf("reply = %q, %v; want Sent. alone", got, err)
	}
	if containsSeq(f.kicked, -7) {
		t.Errorf("kicked hand-overs %v for a reply that handed nothing", f.kicked)
	}
}

func containsSeq(seqs []int32, want int32) bool {
	for _, s := range seqs {
		if s == want {
			return true
		}
	}
	return false
}

// hand_to says to hand work over before delegating it, also when it is needed
// back, and how it comes back: without that an agent that leads others
// delegates every time (DECISIONS.md).
func TestReplysHandToComesBeforeDelegate(t *testing.T) {
	t.Parallel()
	schema := string(tool(t, handingFixture(&decider{}).build(t), ReplyToolName).Schema)
	for _, want := range []string{
		"before delegate if you have it, unless the work is private, or a small check you need before you can go on",
		"Do so also when you lead the work and need what it finds",
		"if you need it back, to hand it back to you",
		"Once you are told it was handed over, end your turn: being handed it back starts you again",
		"If it was not, delegate it or do it yourself",
	} {
		if !strings.Contains(schema, want) {
			t.Errorf("hand_to does not say %q:\n%s", want, schema)
		}
	}
}

// reply's hand_to takes as many names as one post hands to, and no more.
func TestReplysHandToTakesAsManyAsAPostHandsTo(t *testing.T) {
	t.Parallel()
	f := handingFixture(&decider{})
	var schema struct {
		Properties struct {
			HandTo struct {
				MaxItems int `json:"maxItems"`
			} `json:"hand_to"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool(t, f.build(t), ReplyToolName).Schema, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Properties.HandTo.MaxItems != gateway.MaxHandTo {
		t.Errorf("hand_to takes %d, want %d", schema.Properties.HandTo.MaxItems, gateway.MaxHandTo)
	}
}

// A person called on is told of as notified, with what may keep an answer from
// coming, and never as one the work was handed to.
func TestAPersonCalledOnIsNotifiedNotHandedOver(t *testing.T) {
	t.Parallel()
	got := handoverLines([]gateway.HandoverOutcome{
		{To: "Raj", State: gateway.OutcomeNotified, Person: true},
		{To: "Tom", State: gateway.OutcomeNotified, Person: true, Reason: "an admin must let them in first"},
		{To: "Sam", State: gateway.OutcomeMentioned, Person: true, Reason: "two people are called \"Sam\", so neither was told"},
	})
	want := " Raj is notified. Do not wait: an answer comes here as a message." +
		" Tom is notified, but an admin must let them in first. Do not wait for an answer." +
		" Sam was mentioned, but two people are called \"Sam\", so neither was told."
	if got != want {
		t.Errorf("told %q\nwant %q", got, want)
	}
}
