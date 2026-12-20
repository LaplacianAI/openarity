package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// HandOvers is how a reply hands work to other agents of the team in its
// conversation (gateway.HandOff): each name in its hand_to decided, the
// hand-overs written for the gateway's job, and its mentions written as its
// channel writes them.
type HandOvers interface {
	HandOff(ctx context.Context, runID uuid.UUID, seq int32, text string, names []string) (gateway.Handing, error)
}

// WithHandOvers has a reply's hand_to handed over through h. Without it a
// reply's names are only words, and its @Names are sent as written.
func (b *Builder) WithHandOvers(h HandOvers) *Builder {
	b.handovers = h
	return b
}

// handedPayload is the handed event: what became of each name in a reply's
// hand_to, at the said event it rode on, for the conversation to draw.
type handedPayload struct {
	Said   int32            `json:"said_seq"`
	Handed []gateway.Handed `json:"handed"`
}

// handOff decides the reply's hand_to and its mentions, and records what
// became of each name. With no hand-overs to decide by, the text is sent as
// written. A reply's words are already said by then, so a failure here is
// told as the post going out unhanded, not as nothing sent.
func (r *replying) handOff(ctx context.Context, seq int32, text string, names []string) (gateway.Handing, error) {
	plain := gateway.Handing{Text: text}
	if r.hand == nil {
		if len(names) > 0 {
			plain.Handed = mentionedAll(names, "nothing is handed over from here")
		}
		return plain, nil
	}
	h, err := r.hand.HandOff(ctx, r.run.ID, seq, text, names)
	if err != nil {
		return plain, fmt.Errorf("it was said, but nothing was handed over; mention them in your answer: %w", err)
	}
	if len(h.Handed) > 0 {
		if _, err := r.note(ctx, "handed", handedPayload{Said: seq, Handed: h.Handed}); err != nil {
			return plain, fmt.Errorf("it was said and handed over, but not recorded: %w", err)
		}
	}
	return h, nil
}

// handedLines is what the tagging agent is told of each name, after "Sent.".
func handedLines(handed []gateway.Handed) string {
	var b strings.Builder
	for _, h := range handed {
		b.WriteString(" ")
		switch h.State {
		case gateway.HandedPending:
			fmt.Fprintf(&b, "Handed to %s (hand-over %d of %d); it answers in this chat.", h.To, h.Hop, h.Limit)
		default:
			fmt.Fprintf(&b, "%s was mentioned, not handed over: %s.", h.To, h.Reason)
		}
	}
	return b.String()
}

// mentionedAll is every name as a mention, for why.
func mentionedAll(names []string, why string) []gateway.Handed {
	out := make([]gateway.Handed, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, gateway.Handed{To: n, State: gateway.HandedMentioned, Reason: why})
		}
	}
	return out
}

// handedAny is whether any name was handed over, not only mentioned.
func handedAny(handed []gateway.Handed) bool {
	for _, h := range handed {
		if h.State == gateway.HandedPending {
			return true
		}
	}
	return false
}
