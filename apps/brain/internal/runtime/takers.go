package runtime

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// An agent hands work to another by name, so it is told who can take it: at
// the start of its input, who that is and what each does, and in what graph
// finds. Which to do, hand over, delegate or neither, is its own to choose.

const (
	// takersShown is how many agents the input names; graph finds the rest.
	takersShown = 10
	// takerText is how much of an agent's description is shown, in
	// characters.
	takerText = 200
)

// takerSource is who can take work from one run. The zero value is a run
// that hands nothing over.
type takerSource struct {
	hand HandoverDecider
	run  uuid.UUID
	// graph is whether the run can search for those not named.
	graph bool
}

// takersFor is who can take work from a run: only one that can hand it over,
// a top-level run with a reply of its own.
func (b *Builder) takersFor(run db.Run, saying *replying) takerSource {
	if saying == nil || saying.hand == nil || !isTopLevel(run) {
		return takerSource{}
	}
	return takerSource{hand: saying.hand, run: run.ID, graph: b.graph != nil}
}

// text is the list a run's input opens with, "" when nobody can take work.
func (s takerSource) text(ctx context.Context) (string, error) {
	if s.hand == nil {
		return "", nil
	}
	t, err := s.hand.Takers(ctx, s.run, takersShown)
	if err != nil {
		return "", err
	}
	return takersText(t, s.graph), nil
}

// ids is every agent that can take work from the run.
func (s takerSource) ids(ctx context.Context) ([]uuid.UUID, error) {
	if s.hand == nil {
		return nil, nil
	}
	return s.hand.TakerIDs(ctx, s.run)
}

// takersText names who can take work, an agent a line. Only a line the brain
// writes starts with "- ": a name and a description are each kept on one line
// (db.AgentName, db.Shown), so neither passes for another agent.
func takersText(t gateway.Takers, graph bool) string {
	if len(t.Agents) == 0 {
		return ""
	}
	more := t.Total - int64(len(t.Agents))
	if t.Anyone && more > 0 && graph {
		return "[Any agent of your team can take work in this chat, by name in reply's hand_to: find who with graph.]\n"
	}
	var b strings.Builder
	b.WriteString("[Who can take work in this chat, by name in reply's hand_to:\n")
	for _, a := range t.Agents {
		does := cutAt(db.Shown(a.Description), takerText)
		if does == "" {
			does = "no description"
		}
		b.WriteString("- " + db.AgentName(a.Name) + ": " + does)
		if a.Unseen {
			b.WriteString(" (not seen in this chat yet; checked when you hand to it)")
		}
		b.WriteString("\n")
	}
	if more > 0 {
		b.WriteString("- and " + strconv.FormatInt(more, 10) + " more")
		if graph {
			b.WriteString(": find them with graph")
		}
		b.WriteString("\n")
	}
	b.WriteString("]\n")
	return b.String()
}
