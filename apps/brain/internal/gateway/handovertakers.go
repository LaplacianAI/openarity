package gateway

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Takers are the agents that can take work handed over from a run where it
// answers.
type Takers struct {
	// Agents are the first of them, those whose bot was seen in the
	// conversation before the rest, then by name.
	Agents []Taker
	// Total is how many there are, those past Agents included.
	Total int64
	// Anyone is a conversation any agent of the team can answer in.
	Anyone bool
}

// Taker is one agent work can be handed to.
type Taker struct {
	Name        string
	Description string
	// Unseen is an agent whose bot is not on record in the conversation, on
	// a channel where it must be: the platform is asked when it is handed to.
	Unseen bool
}

// Takers says who can take work from the run where it answers, at most most
// of them: none where nothing more is handed over. It goes by the rules a
// hand-over is decided by, and asks no platform.
func (h *HandoverDecider) Takers(ctx context.Context, runID uuid.UUID, most int32) (Takers, error) {
	t, err := h.takersOf(ctx, runID)
	if err != nil || !t.open {
		return Takers{}, err
	}
	rows, err := h.store.HandoverCandidates(ctx, db.HandoverCandidatesParams{
		TeamID: t.team, SessionID: t.session, ChannelID: t.channel, Asking: t.asking, WithBot: t.withBot, MaxRows: most,
	})
	if err != nil {
		return Takers{}, fmt.Errorf("read who can take work from run %s: %w", runID, err)
	}
	out := Takers{Anyone: !t.withBot}
	for _, r := range rows {
		out.Total = r.Total
		out.Agents = append(out.Agents, Taker{Name: r.Name, Description: r.Description, Unseen: t.mustBeSeen && !r.Seen})
	}
	return out, nil
}

// TakerIDs is every agent that Takers counts, by id.
func (h *HandoverDecider) TakerIDs(ctx context.Context, runID uuid.UUID) ([]uuid.UUID, error) {
	t, err := h.takersOf(ctx, runID)
	if err != nil || !t.open {
		return nil, err
	}
	ids, err := h.store.HandoverCandidateIDs(ctx, db.HandoverCandidateIDsParams{
		TeamID: t.team, ChannelID: t.channel, Asking: t.asking, WithBot: t.withBot,
	})
	if err != nil {
		return nil, fmt.Errorf("read which agents can take work from run %s: %w", runID, err)
	}
	return ids, nil
}

// takerScope is which agents can take work from a run: open is any at all,
// and then whether only those with a bot on its channel, and one that must
// be on record in the conversation.
type takerScope struct {
	open, withBot, mustBeSeen bool
	team, session, channel    uuid.UUID
	asking                    *uuid.UUID
}

// takersOf asks the channel's own rule (CanHandTo) about an agent with no bot
// on it, one with a bot, and one whose bot is not on record: which bot it is
// never changes the answer, as Handover says. A custom channel
// is left out: what it is sent is mostly an automation's, which wants one
// finished answer, so its agents hand over only when they name one
// themselves.
func (h *HandoverDecider) takersOf(ctx context.Context, runID uuid.UUID) (takerScope, error) {
	c, err := handoverContext(ctx, h.store, runID)
	if err != nil {
		return takerScope{}, err
	}
	if !c.TopLevel {
		return takerScope{}, nil
	}
	if more, err := handsOver(ctx, h.store, c); err != nil || !more {
		return takerScope{}, err
	}
	ho, channel := handoverOf(h.reg, c)
	if ho == nil {
		return takerScope{}, nil
	}
	kind := SessionKind(c.SessionKind)
	anyone, _ := ho.CanHandTo(kind, nil)
	withBot, _ := ho.CanHandTo(kind, &HandoverBot{InChat: true})
	unseen, _ := ho.CanHandTo(kind, &HandoverBot{})
	if !anyone && !withBot || anyone && deref(c.Provider) != DashboardProvider {
		return takerScope{}, nil
	}
	return takerScope{
		open: true, withBot: !anyone, mustBeSeen: !unseen,
		team: c.TeamID, session: c.SessionID, channel: channel, asking: c.AgentID,
	}, nil
}

// handsOver is whether anything more can be handed over from where c is: the
// team has hand-overs on, and its chain, if one was begun, takes more.
func handsOver(ctx context.Context, q HandoverReads, c db.HandoverContextRow) (bool, error) {
	if !c.Handovers {
		return false, nil
	}
	if c.ChainID == nil {
		return true, nil
	}
	ch, err := readChain(ctx, q, c, *c.ChainID)
	if err != nil {
		return false, err
	}
	why, _ := chainRefusal(c, ch)
	return why == "", nil
}
