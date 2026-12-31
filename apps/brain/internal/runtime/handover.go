package runtime

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// HandoverDecider is how a reply hands work to other agents of the team in its
// conversation (gateway.DecideHandovers): each name in its hand_to decided, the
// hand-overs written for the gateway's job, and its mentions written as its
// channel writes them. It also says who can be called on from a run where it
// answers, by the same rules (takers.go), and who in its chat a name is
// (remembertool.go).
type HandoverDecider interface {
	DecideHandovers(ctx context.Context, runID uuid.UUID, seq int32, text string, names []string) (gateway.HandoverDecision, error)
	Takers(ctx context.Context, runID uuid.UUID, agents, people int32) (gateway.Takers, error)
	TakerIDs(ctx context.Context, runID uuid.UUID) ([]uuid.UUID, error)
	WhoIs(ctx context.Context, runID uuid.UUID, name string) (gateway.Someone, string, error)
	ChatOf(ctx context.Context, runID uuid.UUID) (channel uuid.UUID, chat string, err error)
}

// WithHandovers has a reply's hand_to handed over through h. Without it a
// reply's names are only words, and its @Names are sent as written.
func (b *Builder) WithHandovers(h HandoverDecider, logger *slog.Logger) *Builder {
	b.handovers, b.handoverLog = h, logger
	return b
}

// handoverEvent is the handed event: what became of each name in a reply's
// hand_to, for the conversation to draw under the post that handed over.
type handoverEvent struct {
	// Said is the post's said event, and Call the reply that made it, which
	// a client knows the post by.
	Said   int32                     `json:"said_seq"`
	Call   string                    `json:"tool_call_id"`
	Handed []gateway.HandoverOutcome `json:"handed"`
}

// decideHandovers decides the reply's hand_to and its mentions, and records
// what became of each name. With no hand-overs to decide by, the text is
// sent as written. The reply is said by then and goes out whatever happens
// here: note is what the agent is told beside "Sent." when something here
// failed, in words of the brain's own (the error itself is logged, never
// shown to the model), with the decision as far as it got.
func (r *replying) decideHandovers(ctx context.Context, seq int32, call, text string, names []string) (d gateway.HandoverDecision, note string) {
	plain := gateway.HandoverDecision{Text: text}
	if r.hand == nil {
		if len(names) > 0 {
			plain.Outcomes = mentionedAll(names, "nothing is handed over from here")
		}
		return plain, ""
	}
	h, err := r.hand.DecideHandovers(ctx, r.run.ID, seq, text, names)
	if err != nil {
		r.log().ErrorContext(ctx, "hand-overs not decided; the reply went as written", "run", r.run.ID, "err", err)
		return plain, noteNotHanded
	}
	if len(h.Outcomes) > 0 {
		if _, err := r.note(ctx, "handed", handoverEvent{Said: seq, Call: call, Handed: h.Outcomes}); err != nil {
			r.log().ErrorContext(ctx, "hand-overs not recorded on the conversation", "run", r.run.ID, "err", err)
			return h, noteNotRecorded
		}
	}
	return h, ""
}

// log is the run's logger for what the agent is not told.
func (r *replying) log() *slog.Logger { return cmp.Or(r.logger, slog.Default()) }

// What the agent is told when deciding its reply's hand-overs failed.
const (
	noteNotHanded   = "nothing was handed over, so mention them in your answer instead"
	noteNotRecorded = "the hand-overs went, but are not on the conversation's record"
)

// handoverLines is what the tagging agent is told of each name, after "Sent.".
func handoverLines(handed []gateway.HandoverOutcome) string {
	var b strings.Builder
	for _, h := range handed {
		b.WriteString(" ")
		switch {
		case h.State == gateway.OutcomeNotified && h.Reason == "":
			fmt.Fprintf(&b, "%s is notified. Do not wait: an answer comes here as a message.", h.To)
		case h.State == gateway.OutcomeNotified:
			fmt.Fprintf(&b, "%s is notified, but %s. Do not wait for an answer.", h.To, h.Reason)
		case h.Person:
			fmt.Fprintf(&b, "%s was mentioned, but %s.", h.To, h.Reason)
		case h.State == gateway.OutcomePending:
			fmt.Fprintf(&b, "Handed to %s (hand-over %d of %d); it answers in this chat. Leave its part to it.", h.To, h.Hop, h.Limit)
		default:
			fmt.Fprintf(&b, "%s was mentioned, not handed over: %s.", h.To, h.Reason)
		}
	}
	return b.String()
}

// mentionedAll is every name as a mention, for why.
func mentionedAll(names []string, why string) []gateway.HandoverOutcome {
	out := make([]gateway.HandoverOutcome, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, gateway.HandoverOutcome{To: n, State: gateway.OutcomeMentioned, Reason: why})
		}
	}
	return out
}

// anyHandedOver is whether any name was handed over, not only mentioned.
func anyHandedOver(handed []gateway.HandoverOutcome) bool {
	for _, h := range handed {
		if h.State == gateway.OutcomePending {
			return true
		}
	}
	return false
}
