package gateway

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Takers are who can be called on from a run where it answers: the agents
// that can take work handed over, and the people and other bots of its chat,
// who can be mentioned.
type Takers struct {
	// Agents are the first of them, those whose bot was seen in the
	// conversation before the rest, then by name.
	Agents []Taker
	// Total is how many there are, those past Agents included.
	Total int64
	// Anyone is a conversation any agent of the team can answer in.
	Anyone bool
	// People are the first of those in the chat who are no agent of the
	// team's: those let in, then those something is known of, then by name;
	// and PeopleTotal how many there are.
	People      []TakerPerson
	PeopleTotal int64
}

// TakerPerson is one person, or another company's bot, in the chat.
type TakerPerson struct {
	Name string
	// Title is their job title, as the platform has it.
	Title string
	// Known is what agents here learned of them, the newest first.
	Known []Known
	Bot   bool
	// Wrote is whether they have written in the chat since it was known.
	Wrote bool
}

// Known is one thing learned of someone; Own is what they said of themselves,
// which no one else stands by.
type Known struct {
	Text string
	Own  bool
}

// Taker is one agent work can be handed to.
type Taker struct {
	Name        string
	Description string
	// Unseen is an agent whose bot is not on record in the conversation, on
	// a channel where it must be: the platform is asked when it is handed to.
	Unseen bool
}

// Takers says who can be called on from the run where it answers: at most
// agents of the team's, none where nothing more is handed over, by the rules
// a hand-over is decided by; and at most people of those in its chat, none
// where it is in none. It asks no platform: it has the chat read in the
// background, when that is due.
func (h *HandoverDecider) Takers(ctx context.Context, runID uuid.UUID, agents, people int32) (Takers, error) {
	c, err := handoverContext(ctx, h.store, runID)
	if err != nil {
		return Takers{}, err
	}
	out, err := h.agentTakers(ctx, c, agents)
	if err != nil {
		return Takers{}, err
	}
	out.People, out.PeopleTotal, err = h.peopleHere(ctx, c, people)
	return out, err
}

// peopleHere is who is in the chat of a top-level run's conversation, and how
// many.
func (h *HandoverDecider) peopleHere(ctx context.Context, c db.HandoverContextRow, most int32) ([]TakerPerson, int64, error) {
	chat := chatOf(h.reg, c)
	if chat == "" || c.ChannelID == nil || !c.TopLevel {
		return nil, 0, nil
	}
	if err := h.store.WantChatRead(ctx, db.WantChatReadParams{
		TeamID: c.TeamID, ChannelID: *c.ChannelID, Chat: chat, BotID: c.BotID,
	}); err != nil {
		h.logger.WarnContext(ctx, "gateway: a chat's people will not be read", "session", c.SessionID, "err", err)
	}
	rows, err := h.store.ChatPeople(ctx, db.ChatPeopleParams{ChannelID: *c.ChannelID, Chat: chat, MaxRows: most})
	if err != nil {
		return nil, 0, fmt.Errorf("read who is in the chat of session %s: %w", c.SessionID, err)
	}
	if len(rows) == 0 {
		return nil, 0, nil
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	facts, err := h.store.KnownOfPeople(ctx, ids)
	if err != nil {
		return nil, 0, fmt.Errorf("read what is known of who is in the chat of session %s: %w", c.SessionID, err)
	}
	known := map[uuid.UUID][]Known{}
	for _, f := range facts {
		known[f.PersonID] = append(known[f.PersonID], Known{Text: f.Text, Own: f.Own})
	}
	var out []TakerPerson
	var total int64
	for _, r := range rows {
		total = r.Total
		out = append(out, TakerPerson{Name: r.Name, Title: r.Title, Known: known[r.ID], Bot: r.IsBot, Wrote: r.Wrote})
	}
	return out, total, nil
}

// Someone is one person or other bot a run's chat has.
type Someone struct {
	// ID is them in that chat (chat_people).
	ID uuid.UUID
	// UserID is the account they were let in as, nil for one who was not.
	UserID *uuid.UUID
}

// WhoIs is who in the run's chat goes by name, by the rule hand_to reads one
// by; or why it is nobody, for the agent to be told.
func (h *HandoverDecider) WhoIs(ctx context.Context, runID uuid.UUID, name string) (Someone, string, error) {
	c, err := handoverContext(ctx, h.store, runID)
	if err != nil {
		return Someone{}, "", err
	}
	if chatOf(h.reg, c) == "" || c.ChannelID == nil || !c.TopLevel {
		return Someone{}, "there is no group chat here", nil
	}
	asked := calledBy(name)
	if asked.name == "" {
		return Someone{}, "it names no one", nil
	}
	who, err := newNameReader(h.store, h.reg, c, *c.ChannelID).lookup(ctx, asked)
	if err != nil {
		return Someone{}, "", err
	}
	switch who.kind {
	case oneAgent, manyAgents:
		return Someone{}, fmt.Sprintf("%q is an agent of this team, whose own description says what it does", asked.name), nil
	case manyPeople:
		return Someone{}, fmt.Sprintf("two people are called %q, so whom it is about is not known", asked.name), nil
	case onePerson:
		if who.person.here == hereYes {
			return Someone{ID: who.person.id, UserID: who.person.userID}, "", nil
		}
	case nobody, unread:
	}
	return Someone{}, fmt.Sprintf("no one known to be in this chat is called %q", asked.name), nil
}

// ChatOf is the chat a run's conversation is in, "" for none, and its channel.
func (h *HandoverDecider) ChatOf(ctx context.Context, runID uuid.UUID) (channel uuid.UUID, chat string, err error) {
	c, err := handoverContext(ctx, h.store, runID)
	if err != nil || c.ChannelID == nil || !c.TopLevel {
		return uuid.Nil, "", err
	}
	return *c.ChannelID, chatOf(h.reg, c), nil
}

func (h *HandoverDecider) agentTakers(ctx context.Context, c db.HandoverContextRow, most int32) (Takers, error) {
	t, err := h.takersOf(ctx, c)
	if err != nil || !t.open {
		return Takers{}, err
	}
	rows, err := h.store.HandoverCandidates(ctx, db.HandoverCandidatesParams{
		TeamID: t.team, SessionID: t.session, ChannelID: t.channel, Asking: t.asking, WithBot: t.withBot, MaxRows: most,
	})
	if err != nil {
		return Takers{}, fmt.Errorf("read who can take work in session %s: %w", c.SessionID, err)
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
	c, err := handoverContext(ctx, h.store, runID)
	if err != nil {
		return nil, err
	}
	t, err := h.takersOf(ctx, c)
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
	// asking is the run's own agent, left out.
	team, session, channel, asking uuid.UUID
}

// takersOf asks the channel's own rule (CanHandTo) about an agent with no bot
// on it, one with a bot, and one whose bot is not on record: which bot it is
// never changes the answer, as Handover says. A custom channel
// is left out: what it is sent is mostly an automation's, which wants one
// finished answer, so its agents hand over only when they name one
// themselves. A run with no agent, the built-in orchestrator's, hands to none
// (refusal).
func (h *HandoverDecider) takersOf(ctx context.Context, c db.HandoverContextRow) (takerScope, error) {
	if !c.TopLevel || c.AgentID == nil {
		return takerScope{}, nil
	}
	if ok, err := handsOver(ctx, h.store, c); err != nil || !ok {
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
		team: c.TeamID, session: c.SessionID, channel: channel, asking: *c.AgentID,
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
