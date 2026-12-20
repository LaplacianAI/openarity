package gateway

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// MaxHandTo is the most agents one post hands to.
const MaxHandTo = 3

// HandingQueries are what deciding a post's hand-overs reads and writes, in
// the transaction that writes the post.
type HandingQueries interface {
	HandOverContext(ctx context.Context, runID uuid.UUID) (db.HandOverContextRow, error)
	HandOverAgent(ctx context.Context, arg db.HandOverAgentParams) (db.HandOverAgentRow, error)
	HandOverBot(ctx context.Context, arg db.HandOverBotParams) (db.HandOverBotRow, error)
	PeopleNamed(ctx context.Context, arg db.PeopleNamedParams) ([]db.PeopleNamedRow, error)
	LockRunRow(ctx context.Context, id uuid.UUID) error
	StartChain(ctx context.Context, arg db.StartChainParams) (*uuid.UUID, error)
	ChainHandovers(ctx context.Context, chainID uuid.UUID) (int32, error)
	ChainSpent(ctx context.Context, chainID uuid.UUID) (int64, error)
	InsertHandover(ctx context.Context, arg db.InsertHandoverParams) (int64, error)
	InsertChainLine(ctx context.Context, arg db.InsertChainLineParams) (int64, error)
}

// Handed is what became of one name in a post's hand_to, as the tagging
// agent is told and its conversation's stream shows it.
type Handed struct {
	// To is the agent's name as the team knows it, or as written when it
	// names none.
	To string `json:"to"`
	// State is pending (handed over, its run not yet started) or
	// mentioned (not handed over, Reason saying why).
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Hop is the hand-over's place in its chain, 1 to its limit; 0 for a
	// mention.
	Hop int32 `json:"hop,omitempty"`
	// Limit is the chain's most hand-overs.
	Limit int32 `json:"limit,omitempty"`
	// ID is the hand-over's, for a run to be found by.
	ID uuid.UUID `json:"handover_id,omitzero"`
}

// HandedPending and HandedMentioned are a Handed's states as written.
const (
	HandedPending   = "pending"
	HandedMentioned = "mentioned"
)

// Handing is a post's hand-overs decided: each name's fate, and the text as
// the channel writes its mentions.
type Handing struct {
	Handed []Handed
	// Text is the post's words with each @Name that names an agent or a
	// person here written as the channel's mention of them.
	Text string
	// Stopped is the chain line the post's channel is sent when a name was
	// refused for the chain's limit, said once; empty otherwise.
	Stopped string
}

// HandOff decides a post's hand_to and writes it: for each name, a pending
// hand-over the gateway's job delivers, or a mention with why; and the text
// with its mentions written as the channel writes them. runID is the run
// that posts, seq its said event, text its words, names its hand_to. The
// caller writes the post in the same transaction.
func HandOff(
	ctx context.Context, q HandingQueries, reg Registry, runID uuid.UUID, seq int32, text string, names []string,
) (Handing, error) {
	c, err := q.HandOverContext(ctx, runID)
	if err != nil {
		return Handing{}, fmt.Errorf("read the run's conversation: %w", err)
	}
	out := Handing{Text: text}
	ho, channel := handOverOf(reg, c)

	mentions := map[string]string{}
	// The agents and people the text names, written as the channel's own
	// mentions, whether or not hand_to names them: a mention starts nothing.
	if channel != uuid.Nil {
		for _, name := range AtNames(text) {
			written, err := mentionOf(ctx, q, ho, c, channel, name)
			if err != nil {
				return Handing{}, err
			}
			if written != "" {
				mentions[strings.ToLower(name)] = written
			}
		}
	}

	var chain *chainState
	for _, name := range uniqueNames(names) {
		h, err := handOne(ctx, q, ho, c, channel, &chain, runID, seq, text, name)
		if err != nil {
			return Handing{}, err
		}
		out.Handed = append(out.Handed, h)
		if h.State == HandedMentioned && h.Reason == limitReason(c, chain) && out.Stopped == "" {
			out.Stopped = stoppedLine(c, chain, h.To)
		}
	}
	if out.Stopped != "" {
		if _, err := q.InsertChainLine(ctx, db.InsertChainLineParams{RunID: c.RootID, Text: out.Stopped}); err != nil {
			return Handing{}, fmt.Errorf("say the chain stopped: %w", err)
		}
	}
	out.Text = WriteMentions(text, mentions)
	return out, nil
}

// chainState is the chain a post hands over in, read once and counted as
// the post's names are decided.
type chainState struct {
	id     uuid.UUID
	max    int32
	made   int32
	budget int64
	spent  int64
}

// handOne decides one name and writes its hand-over when it is one.
func handOne(
	ctx context.Context, q HandingQueries, ho HandOver, c db.HandOverContextRow, channel uuid.UUID,
	chain **chainState, runID uuid.UUID, seq int32, text, name string,
) (Handed, error) {
	mention := func(to, why string) Handed { return Handed{To: to, State: HandedMentioned, Reason: why} }
	if !c.Handovers {
		return mention(name, "hand-overs are off for this team"), nil
	}
	agent, err := q.HandOverAgent(ctx, db.HandOverAgentParams{TeamID: c.TeamID, Name: name})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return mention(name, fmt.Sprintf("%q is not an agent of this team", name)), nil
	case err != nil:
		return Handed{}, fmt.Errorf("find agent %q: %w", name, err)
	}
	if c.AgentID != nil && agent.ID == *c.AgentID {
		return mention(agent.Name, "you are "+agent.Name+": an agent does not hand work to itself"), nil
	}
	if !c.TopLevel {
		return mention(agent.Name, "only the agent answering the chat hands work over; delegate to it instead"), nil
	}
	if ho == nil || channel == uuid.Nil {
		return mention(agent.Name, "this conversation is in no channel that hands work over"), nil
	}
	var bot *HandOverBot
	var botID *uuid.UUID
	switch b, err := q.HandOverBot(ctx, db.HandOverBotParams{SessionID: c.SessionID, ChannelID: channel, AgentID: agent.ID}); {
	case err == nil:
		bot = &HandOverBot{Ref: deref(b.BotRef), Trigger: deref(b.TriggerWord), InChat: b.InChat}
		botID = &b.ID
	case !errors.Is(err, pgx.ErrNoRows):
		return Handed{}, fmt.Errorf("find %s's bot: %w", agent.Name, err)
	}
	if ok, why := ho.CanHandTo(SessionKind(c.SessionKind), bot); !ok {
		return mention(agent.Name, agent.Name+": "+why), nil
	}

	if *chain == nil {
		st, err := chainOf(ctx, q, c)
		if err != nil {
			return Handed{}, err
		}
		*chain = st
	}
	ch := *chain
	switch {
	case c.ChainStoppedAt != nil:
		return mention(agent.Name, "this chain was stopped, so nothing more is handed over in it"), nil
	case ch.made >= ch.max:
		return mention(agent.Name, limitReason(c, ch)), nil
	case ch.spent >= ch.budget:
		return mention(agent.Name, "the chain's budget is spent, so nothing more is handed over in it"), nil
	}

	hop := ch.made + 1
	id := uuid.New()
	n, err := q.InsertHandover(ctx, db.InsertHandoverParams{
		ID: id, ChainID: ch.id, TeamID: c.TeamID, SessionID: c.SessionID, FromRunID: runID, EventSeq: seq,
		FromAgent: c.AgentName, ToAgentID: agent.ID, ToBotID: botID, Hop: hop, Text: text,
	})
	if err != nil {
		return Handed{}, fmt.Errorf("hand over to %s: %w", agent.Name, err)
	}
	if n == 0 {
		// The same post handed to the same agent before (a write retried):
		// it is one hand-over, and already counted.
		return Handed{To: agent.Name, State: HandedPending, Hop: ch.made, Limit: ch.max}, nil
	}
	ch.made = hop
	return Handed{To: agent.Name, State: HandedPending, Hop: hop, Limit: ch.max, ID: id}, nil
}

// chainOf is the chain the run's tree hands over in: its root's, or one
// begun now with the team's limit and the root's budget. The root's row is
// locked first, so a tree handing over twice at once makes one chain.
func chainOf(ctx context.Context, q HandingQueries, c db.HandOverContextRow) (*chainState, error) {
	if err := q.LockRunRow(ctx, c.RootID); err != nil {
		return nil, fmt.Errorf("hold run %s: %w", c.RootID, err)
	}
	st := &chainState{max: c.MaxHandovers, budget: c.ChainBudget}
	if c.ChainID != nil {
		st.id = *c.ChainID
		if c.ChainMax != nil {
			st.max = *c.ChainMax
		}
	} else {
		// A budget is at most what an int32 column holds: one past it
		// is taken as the most, as no chain could spend it.
		budget := int32(math.MaxInt32)
		if c.ChainBudget < math.MaxInt32 {
			budget = int32(c.ChainBudget) //nolint:gosec // bounded just above
		}
		made, err := q.StartChain(ctx, db.StartChainParams{
			ID: uuid.New(), TeamID: c.TeamID, SessionID: c.SessionID, RootID: c.RootID,
			MaxHandovers: c.MaxHandovers, TokenBudget: budget,
		})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Another post of the tree made the chain between the read and
			// the lock: read it again, now that the row is held.
			again, err := q.HandOverContext(ctx, c.RootID)
			if err != nil || again.ChainID == nil {
				return nil, fmt.Errorf("read the chain run %s is in: %w", c.RootID, err)
			}
			return chainOf(ctx, q, again)
		case err != nil:
			return nil, fmt.Errorf("begin a chain for run %s: %w", c.RootID, err)
		}
		st.id = *made
	}
	var err error
	if st.made, err = q.ChainHandovers(ctx, st.id); err != nil {
		return nil, fmt.Errorf("count the chain's hand-overs: %w", err)
	}
	if st.spent, err = q.ChainSpent(ctx, st.id); err != nil {
		return nil, fmt.Errorf("add up the chain's spending: %w", err)
	}
	return st, nil
}

// handOverOf is the channel's hand-over rules and its id: none for a
// conversation in no channel (an API run's own), whose agents only mention.
func handOverOf(reg Registry, c db.HandOverContextRow) (HandOver, uuid.UUID) {
	if c.ChannelID == nil || c.Provider == nil {
		return nil, uuid.Nil
	}
	ho, ok := reg.HandOver(*c.Provider)
	if !ok {
		return nil, uuid.Nil
	}
	return ho, *c.ChannelID
}

// mentionOf is how name is written in a post on this channel when it names
// one of the team's agents (through its bot here) or exactly one person with
// an account here; "" leaves it as written.
func mentionOf(
	ctx context.Context, q HandingQueries, ho HandOver, c db.HandOverContextRow, channel uuid.UUID, name string,
) (string, error) {
	switch agent, err := q.HandOverAgent(ctx, db.HandOverAgentParams{TeamID: c.TeamID, Name: name}); {
	case err == nil:
		b, err := q.HandOverBot(ctx, db.HandOverBotParams{SessionID: c.SessionID, ChannelID: channel, AgentID: agent.ID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ho.Mention(OutMention{Kind: MentionBot, Name: agent.Name}), nil
		case err != nil:
			return "", fmt.Errorf("find %s's bot: %w", agent.Name, err)
		}
		return ho.Mention(OutMention{Kind: MentionBot, Ref: deref(b.BotRef), Trigger: deref(b.TriggerWord), Name: agent.Name}), nil
	case !errors.Is(err, pgx.ErrNoRows):
		return "", fmt.Errorf("find agent %q: %w", name, err)
	}
	people, err := q.PeopleNamed(ctx, db.PeopleNamedParams{ChannelID: channel, Name: name})
	if err != nil {
		return "", fmt.Errorf("find who %q is: %w", name, err)
	}
	if len(people) != 1 {
		// Nobody here, or two by the name: which one is a guess, so neither.
		return "", nil
	}
	return ho.Mention(OutMention{Kind: MentionPerson, Ref: people[0].SenderRef, Name: name}), nil
}

// limitReason is why a name past the chain's limit is a mention.
func limitReason(c db.HandOverContextRow, ch *chainState) string {
	max := c.MaxHandovers
	if ch != nil {
		max = ch.max
	}
	return fmt.Sprintf("this chain has had its %d hand-overs", max)
}

// stoppedLine is what the chat is told when a chain reaches its limit.
func stoppedLine(c db.HandOverContextRow, ch *chainState, to string) string {
	max := c.MaxHandovers
	if ch != nil {
		max = ch.max
	}
	return fmt.Sprintf("Stopped after %d hand-overs, so %s was not asked. Reply here to carry on.", max, to)
}

// uniqueNames is names trimmed, once each in any case, at most MaxHandTo.
func uniqueNames(names []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "@"))
		k := strings.ToLower(n)
		if n == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
		if len(out) == MaxHandTo {
			break
		}
	}
	return out
}
