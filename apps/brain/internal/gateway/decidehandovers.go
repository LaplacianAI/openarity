package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	budgets "github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// MaxHandTo is the most agents and people one post calls on.
const MaxHandTo = 3

// MaxMentionNames is the most names of one post looked up: its hand_to's
// first, wherever they come in the text, then the text's own @Names. Past it a
// name in hand_to is refused, and one in the text stays as written.
const MaxMentionNames = 20

// HandoverReads are who a post's names are and how its chain stands, read in
// a transaction or not.
type HandoverReads interface {
	HandoverContext(ctx context.Context, arg db.HandoverContextParams) (db.HandoverContextRow, error)
	HandoverAgent(ctx context.Context, arg db.HandoverAgentParams) (db.HandoverAgentRow, error)
	HandoverAgentNames(ctx context.Context, teamID uuid.UUID) ([]db.HandoverAgentNamesRow, error)
	HandoverAgentBot(ctx context.Context, arg db.HandoverAgentBotParams) (db.HandoverAgentBotRow, error)
	ChainHandovers(ctx context.Context, chainID uuid.UUID) (db.ChainHandoversRow, error)
	ChainSpent(ctx context.Context, chainID uuid.UUID) (int64, error)
	// ChatPeople is who is in the conversation's chat, ChatReadAll whether
	// that is known to be everyone, and PeopleNamed those with an account
	// on the channel by a name.
	ChatPeople(ctx context.Context, arg db.ChatPeopleParams) ([]db.ChatPeopleRow, error)
	ChatReadAll(ctx context.Context, arg db.ChatReadAllParams) (bool, error)
	PeopleNamed(ctx context.Context, arg db.PeopleNamedParams) ([]db.PeopleNamedRow, error)
}

// DecideQueries are what deciding a post's hand-overs reads and writes, in a
// transaction of its own.
type DecideQueries interface {
	HandoverReads
	// HoldRunsUsers takes the people the runs name, before the
	// conversation, in the order of store/members.go (holds.RunsUsers).
	HoldRunsUsers(ctx context.Context, runIDs ...uuid.UUID) error
	LockRunSession(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	AskPerson(ctx context.Context, arg db.AskPersonParams) error
	StartChain(ctx context.Context, arg db.StartChainParams) (*uuid.UUID, error)
	InsertHandover(ctx context.Context, arg db.InsertHandoverParams) (int64, error)
	HandoverOfPost(ctx context.Context, arg db.HandoverOfPostParams) (db.HandoverOfPostRow, error)
	MarkLimitSaid(ctx context.Context, id uuid.UUID) (int64, error)
	InsertChainLine(ctx context.Context, arg db.InsertChainLineParams) (int64, error)
}

// HandoverOutcome is what became of one name in a post's hand_to, as the
// tagging agent is told and its conversation's stream shows it.
type HandoverOutcome struct {
	// To is the agent's name as the team knows it, or as written when it
	// names none.
	To string `json:"to"`
	// State is pending (handed over, its run not yet started), notified (a
	// person or another company's bot, whom the platform tells), or
	// mentioned (neither).
	State string `json:"state"`
	// Reason is why a name was only mentioned, or what may keep an answer of
	// one notified from coming, empty for nothing.
	Reason string `json:"reason,omitempty"`
	// Person is a name that was called on as a person or a bot in the chat,
	// and not as an agent.
	Person bool `json:"person,omitempty"`
	// Hop is the hand-over's place in its chain, 1 to its limit; 0 for a
	// mention.
	Hop int32 `json:"hop,omitempty"`
	// Limit is the chain's most hand-overs.
	Limit int32 `json:"limit,omitempty"`
	// ID is the hand-over's, for a run to be found by.
	ID uuid.UUID `json:"handover_id,omitzero"`

	// limited is a mention for the chain's limit, which the chat is told.
	limited bool
	// mention is a person's as the channel writes it, which the post must
	// carry; "" where there is none to write.
	mention string
}

// OutcomePending, OutcomeNotified and OutcomeMentioned are a
// HandoverOutcome's states as written.
const (
	OutcomePending   = "pending"
	OutcomeNotified  = "notified"
	OutcomeMentioned = "mentioned"
)

// HandoverDecision is a post's hand-overs decided: each name's fate, and the
// text as the channel writes its mentions.
type HandoverDecision struct {
	Outcomes []HandoverOutcome
	// Text is the post's words with each @Name that names an agent or a
	// person here written as the channel's mention of them.
	Text string
	// Stopped is the chain line this post sent its chat, the chain having
	// reached its limit: once a chain, so empty on every later post.
	Stopped string
}

// HandoverDecideStore is where a post's hand-overs are decided: read outside a
// transaction to ask a platform, then decided in one of its own.
type HandoverDecideStore interface {
	HandoverReads
	// HandoverCandidates and HandoverCandidateIDs are who can take work in a
	// conversation (Takers).
	HandoverCandidates(ctx context.Context, arg db.HandoverCandidatesParams) ([]db.HandoverCandidatesRow, error)
	HandoverCandidateIDs(ctx context.Context, arg db.HandoverCandidateIDsParams) ([]uuid.UUID, error)
	// KnownOfPeople is what agents learned of those in a chat (Takers).
	KnownOfPeople(ctx context.Context, people []uuid.UUID) ([]db.KnownOfPeopleRow, error)
	// WantChatRead has who is in a chat read in the background, when due.
	WantChatRead(ctx context.Context, arg db.WantChatReadParams) error
	InDecideTx(ctx context.Context, fn func(DecideQueries) error) error
}

// HandoverDecider decides the hand-overs of agents' posts, and says who can
// take one.
type HandoverDecider struct {
	logger *slog.Logger
	store  HandoverDecideStore
	reg    Registry
	ask    InChatAsker
}

func NewHandoverDecider(logger *slog.Logger, s HandoverDecideStore, reg Registry, ask InChatAsker) *HandoverDecider {
	return &HandoverDecider{logger: logger, store: s, reg: reg, ask: ask}
}

// DecideHandovers asks the platform about the bots it must, and then, in a
// transaction that waits on none, decides the post's hand-overs
// (decideHandovers).
func (h *HandoverDecider) DecideHandovers(
	ctx context.Context, runID uuid.UUID, seq int32, text string, names []string,
) (HandoverDecision, error) {
	presence, err := askPresence(ctx, h.logger, h.store, h.ask, h.reg, runID, names)
	if err != nil {
		return HandoverDecision{}, err
	}
	var out HandoverDecision
	err = h.store.InDecideTx(ctx, func(q DecideQueries) error {
		var err error
		out, err = decideHandovers(ctx, q, h.reg, runID, seq, text, names, presence)
		return err
	})
	return out, err
}

// decideHandovers decides a post's hand_to and writes it: for each name, a
// pending hand-over the gateway's job delivers, or a mention with why; and
// the text with its mentions written as the channel writes them. runID is
// the run that posts, seq its said event, text its words, names its hand_to,
// and presence what the platform said of their bots before (askPresence).
//
// The post's said event is written before, in a transaction of its own, so
// a post and its hand-overs are not one write: a failure here leaves the
// post said and nothing handed over, which the caller tells the agent. The
// names are looked up first, holding nothing; then the run's person and its
// conversation are held, as a delivery and a stop hold them, so two runs of
// one chain never both take its last hand-over, and the chain is read again
// as it is under the lock.
func decideHandovers(
	ctx context.Context, q DecideQueries, reg Registry, runID uuid.UUID, seq int32, text string, names []string, presence Presence,
) (HandoverDecision, error) {
	// Who the names are, and how the channel writes them, before anything is
	// held: none of it changes with the chain, and the conversation is held
	// for no longer than the chain's own reads and writes.
	c, err := handoverContext(ctx, q, runID)
	if err != nil {
		return HandoverDecision{}, err
	}
	ho, channel := handoverOf(reg, c)
	d := &decider{
		q: q, ho: ho, c: c, channel: channel,
		runID: runID, seq: seq, text: text,
		presence: presence,
		names:    newNameReader(q, reg, c, channel),
		unnamed:  reg.AnswersUnnamed(deref(c.Provider)),
	}
	hand, past, empty, err := d.names.handTo(ctx, names)
	if err != nil {
		return HandoverDecision{}, err
	}
	mentions, err := d.writtenAs(ctx, hand)
	if err != nil {
		return HandoverDecision{}, err
	}

	// Then the run's person, then its conversation (store/members.go): a
	// chain begun here writes the root run, which a bind of that person
	// rewrites. The chain is read again under the lock.
	if err := q.HoldRunsUsers(ctx, runID); err != nil {
		return HandoverDecision{}, fmt.Errorf("hold the person of run %s: %w", runID, err)
	}
	if _, err := q.LockRunSession(ctx, runID); err != nil {
		return HandoverDecision{}, fmt.Errorf("hold the conversation of run %s: %w", runID, err)
	}
	if d.c, err = handoverContext(ctx, q, runID); err != nil {
		return HandoverDecision{}, err
	}

	out := HandoverDecision{Text: WriteMentions(text, mentions)}
	var unwritten []string
	for _, t := range hand {
		h, err := d.decide(ctx, t)
		if err != nil {
			return HandoverDecision{}, err
		}
		out.Outcomes = append(out.Outcomes, h)
		if h.mention != "" && !strings.Contains(out.Text, h.mention) {
			unwritten = append(unwritten, h.mention)
		}
		if h.limited && out.Stopped == "" {
			if out.Stopped, err = d.sayLimit(ctx, h.To); err != nil {
				return HandoverDecision{}, err
			}
		}
	}
	if len(unwritten) > 0 {
		// The mention is what notifies them: one the agent named and did
		// not write is written for it.
		out.Text = strings.Join(unwritten, " ") + "\n\n" + out.Text
	}
	for _, t := range past {
		why := fmt.Sprintf("a post calls on %d at most", MaxHandTo)
		if t.who.kind == unread {
			why = unreadReason
		}
		h := mentioned(t.name, why)
		h.Person = t.who.kind == onePerson || t.who.kind == manyPeople
		out.Outcomes = append(out.Outcomes, h)
	}
	if empty > 0 {
		out.Outcomes = append(out.Outcomes, mentioned("(no name)", "a name in hand_to was empty, so it named no one"))
	}
	return out, nil
}

// handoverContext is the run's conversation, channel, team rules and chain.
func handoverContext(ctx context.Context, q HandoverReads, runID uuid.UUID) (db.HandoverContextRow, error) {
	c, err := q.HandoverContext(ctx, db.HandoverContextParams{
		RunID: runID, DefaultMax: db.DefaultMaxHandovers, DefaultBudget: budgets.DefaultTokenBudget,
	})
	if err != nil {
		return c, fmt.Errorf("read the run's conversation: %w", err)
	}
	return c, nil
}

// decider is one post's hand-overs being decided: its run and conversation,
// the channel's rules, each name looked up once, and its chain, read the
// first time a name needs it.
type decider struct {
	q       DecideQueries
	ho      Handover
	c       db.HandoverContextRow
	channel uuid.UUID
	runID   uuid.UUID
	seq     int32
	text    string
	// presence is what the platform said of bots not on record here.
	presence Presence
	names    *nameReader
	// unnamed is a channel where someone asked in a thread answers without
	// naming the agent.
	unnamed bool
	chain   *chainState
}

// chainState is the chain a post hands over in, read once and counted as
// the post's names are decided.
type chainState struct {
	id    uuid.UUID
	limit int32
	made  int32
	// next is the hop the next hand-over takes: the lowest no hand-over
	// taken up holds.
	next   int32
	budget int64
	spent  int64
}

// earlierOutcome is a hand-over the post made before, as it is now: handed
// over, at the hop it took, or a mention saying why it was not taken up.
// limit is its chain's, or the team's when the chain reads none.
func earlierOutcome(to string, was db.HandoverOfPostRow, limit int32) HandoverOutcome {
	if was.State == string(HandoverRefused) {
		return mentioned(to, "handed over before and not taken up: "+deref(was.Reason))
	}
	return pendingOutcome(to, was.Hop, limit, was.ID)
}

// pendingOutcome is a hand-over made and waiting to be delivered: hop is its
// place in the chain, limit the chain's most hand-overs.
func pendingOutcome(to string, hop, limit int32, id uuid.UUID) HandoverOutcome {
	return HandoverOutcome{To: to, State: OutcomePending, Hop: hop, Limit: limit, ID: id}
}

func mentioned(to, why string) HandoverOutcome {
	return HandoverOutcome{To: to, State: OutcomeMentioned, Reason: why}
}

// unreadReason is why a name past MaxMentionNames was not called on, whoever's
// it is.
var unreadReason = fmt.Sprintf("a post has %d names looked up at most, and this one came after them: call on it in a post of its own", MaxMentionNames)

// decide is one name of hand_to: handed over, or a mention and why.
func (d *decider) decide(ctx context.Context, t target) (HandoverOutcome, error) {
	name, n := t.name, t.who
	if n.kind == unread {
		return mentioned(name, unreadReason), nil
	}
	if t.mark != "" || n.kind == onePerson || n.kind == manyPeople {
		return d.call(ctx, t)
	}
	if !d.c.Handovers {
		return mentioned(name, "hand-overs are off for this team"), nil
	}
	if n.kind == manyAgents {
		return mentioned(name, fmt.Sprintf("more than one agent of this team is shown as %q, so it names none of them until one is renamed", name)), nil
	}
	if n.kind != oneAgent {
		return mentioned(name, d.nobody(name)), nil
	}
	to := n.agent.Name
	if h, ok, err := d.earlier(ctx, n); err != nil || ok {
		return h, err
	}
	// Whether its bot is in the chat was not asked where the chain hands
	// nothing more over (askPresence), so there the chain's reason is told.
	why := d.refusal(n)
	if why != "" && (d.c.ChainID == nil || !presenceDecides(d.ho, d.c, n)) {
		return mentioned(to, why), nil
	}
	ch, err := d.chainOf(ctx)
	if err != nil {
		return HandoverOutcome{}, err
	}
	if ended, limited := chainRefusal(d.c, ch); ended != "" {
		h := mentioned(to, ended)
		h.limited = limited
		return h, nil
	}
	if why != "" {
		return mentioned(to, why), nil
	}
	return d.insert(ctx, n, ch)
}

// nobody is why a name that is no one's was not called on.
func (d *decider) nobody(name string) string {
	why := fmt.Sprintf("%q is not an agent of this team", name)
	if d.names.chat != "" {
		why += ", nor someone known to be in this chat"
	}
	return why
}

// call is one name of hand_to that is a person's, or another company's bot's:
// mentioned, so the platform notifies them. It starts no run, so it is no
// step in a chain, and needs no hand-overs.
func (d *decider) call(ctx context.Context, t target) (HandoverOutcome, error) {
	h := HandoverOutcome{To: t.name, State: OutcomeMentioned, Person: true}
	p := t.who.person
	switch {
	case t.who.kind == manyPeople:
		h.Reason = fmt.Sprintf("two people are called %q, so neither was told", t.name)
		return h, nil
	case p == nil:
		h.Reason = fmt.Sprintf("no one known to be in this chat is called %q", t.name)
		return h, nil
	case p.here == hereNo:
		h.Reason = "they are not in this chat"
		return h, nil
	}
	written := d.mention(t)
	if written == p.mention(t.name).Plain() {
		h.Reason = "only their name is written, as this chat cannot be told how to notify them"
		return h, nil
	}
	h.mention = written
	// Only in a thread of such a channel is an answer heard that does not
	// call the agent.
	heard := d.unnamed && d.c.BotID != nil && SessionKind(d.c.SessionKind) == SessionThread
	switch {
	case p.bot:
		h.State, h.Reason = OutcomeNotified, "a bot's answer is not read yet"
		return h, nil
	case p.here == hereUnknown:
		h.Reason = "they are not known to be in this chat, so they may not be notified"
		if why := mayNotAnswer(d.c.AgentName, p.letIn, heard); why != "" {
			h.Reason += ", and " + why
		}
	default:
		h.State, h.Reason = OutcomeNotified, mayNotAnswer(d.c.AgentName, p.letIn, heard)
	}
	if !heard {
		return h, nil
	}
	if err := d.q.AskPerson(ctx, db.AskPersonParams{
		SessionID: d.c.SessionID, BotID: *d.c.BotID, SenderRef: p.ref, RunID: d.runID, EventSeq: d.seq,
	}); err != nil {
		return HandoverOutcome{}, fmt.Errorf("keep whom %s asked: %w", d.c.AgentName, err)
	}
	return h, nil
}

// mayNotAnswer is what may keep the answer of someone notified from agent, ""
// for nothing, in words for the agent and for a person reading the
// conversation: letIn is whether they are let in on the channel, and heard
// whether their next message is taken as the answer.
func mayNotAnswer(agent string, letIn, heard bool) string {
	var why []string
	if !letIn {
		why = append(why, "an admin must let them in first")
	}
	if !heard {
		why = append(why, fmt.Sprintf("%s hears only a reply to it, its @mention or its word", agent))
	}
	return strings.Join(why, ", and ")
}

// chainRefusal is why nothing more is handed over in the chain, or "" when
// more can be; limited when that is its limit, which the chat is told.
func chainRefusal(c db.HandoverContextRow, ch *chainState) (why string, limited bool) {
	switch {
	case c.ChainStoppedAt != nil:
		return "this chain was stopped, so nothing more is handed over in it", false
	case ch.made >= ch.limit:
		return "this chain has had its " + handoversCounted(ch.limit), true
	case ch.spent >= ch.budget:
		return "the chain's budget is spent, so nothing more is handed over in it", false
	}
	return "", false
}

// earlier is what became of the hand-over this post made to the agent
// before, if it made one (a reply written again): told before the chain's
// stop or limit, which that hand-over may since have met. It is one read
// on every name decided, a new hand-over's too, which finds no row.
func (d *decider) earlier(ctx context.Context, n *named) (HandoverOutcome, bool, error) {
	to := n.agent.Name
	was, err := d.q.HandoverOfPost(ctx, db.HandoverOfPostParams{FromRunID: d.runID, EventSeq: d.seq, ToAgentID: n.agent.ID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return HandoverOutcome{}, false, nil
	case err != nil:
		return HandoverOutcome{}, false, fmt.Errorf("read the hand-over to %s made before: %w", to, err)
	}
	return earlierOutcome(to, was, d.limit()), true, nil
}

// limit is the most hand-overs the post's chain takes: the chain's own once
// it has begun (ChainMax comes with the root's chain), the team's before.
func (d *decider) limit() int32 { return chainLimit(d.c) }

func chainLimit(c db.HandoverContextRow) int32 {
	if c.ChainMax != nil {
		return *c.ChainMax
	}
	return c.MaxHandovers
}

// refusal is why the agent cannot take work handed over from this run here,
// or "" when it can.
func (d *decider) refusal(n *named) string {
	var said BotPresence
	if n.bot != nil {
		said = d.presence[n.bot.ID]
	}
	return refusal(d.ho, d.c, n, said)
}

// refusal is decider.refusal with the agent's bot in the chat as said says:
// one rule, for deciding and for whether a platform's word would change it.
func refusal(ho Handover, c db.HandoverContextRow, n *named, said BotPresence) string {
	switch {
	case c.AgentID == nil:
		return n.agent.Name + " could not hand it back, as you are no agent of this team: delegate to it instead"
	case n.agent.ID == *c.AgentID:
		return "you are " + n.agent.Name + ": an agent does not hand work to itself"
	case !c.TopLevel:
		return "only the agent answering the chat hands work over; delegate to it instead"
	case ho == nil:
		return "this conversation is in no channel that hands work over"
	}
	var bot *HandoverBot
	if n.bot != nil {
		bot = &HandoverBot{Ref: deref(n.bot.BotRef), Trigger: deref(n.bot.TriggerWord), InChat: n.bot.InChat || said == BotPresent}
	}
	// A refusal always says why: providertest holds every channel to it.
	if ok, why := ho.CanHandTo(SessionKind(c.SessionKind), bot); !ok {
		if said == BotUnknown {
			why = "could not check that its bot is in this chat"
		}
		return n.agent.Name + ": " + why
	}
	return ""
}

// insert writes the hand-over, pending, one hop on in the chain.
func (d *decider) insert(ctx context.Context, n *named, ch *chainState) (HandoverOutcome, error) {
	var botID *uuid.UUID
	if n.bot != nil {
		botID = &n.bot.ID
	}
	hop, id := ch.next, uuid.New()
	rows, err := d.q.InsertHandover(ctx, db.InsertHandoverParams{
		ID: id, ChainID: ch.id, TeamID: d.c.TeamID, SessionID: d.c.SessionID, FromRunID: d.runID, EventSeq: d.seq,
		FromAgent: d.c.AgentName, ToAgentID: n.agent.ID, ToBotID: botID, Hop: hop, Text: d.text,
	})
	if err != nil {
		return HandoverOutcome{}, fmt.Errorf("hand over to %s: %w", n.agent.Name, err)
	}
	if rows == 0 {
		// decide read no hand-over of this post to the agent, with the
		// conversation held: none can have been written since.
		return HandoverOutcome{}, fmt.Errorf("hand over to %s: the post's hand-over appeared while held", n.agent.Name)
	}
	// The next free hop is read again: the ones above this may be taken.
	if err := ch.count(ctx, d.q); err != nil {
		return HandoverOutcome{}, err
	}
	return pendingOutcome(n.agent.Name, hop, ch.limit, id), nil
}

// chainOf is the chain the run's tree hands over in: its root's, or one
// begun now with the team's limit and the root's budget.
func (d *decider) chainOf(ctx context.Context) (*chainState, error) {
	if d.chain != nil {
		return d.chain, nil
	}
	c := d.c
	var id uuid.UUID
	if c.ChainID != nil {
		id = *c.ChainID
	} else {
		made, err := d.q.StartChain(ctx, db.StartChainParams{
			ID: uuid.New(), TeamID: c.TeamID, SessionID: c.SessionID, RootID: c.RootID,
			MaxHandovers: c.MaxHandovers, TokenBudget: chainBudget(c.ChainBudget),
		})
		if err != nil || made == nil {
			// The conversation is held, so no other post began the root's
			// chain since it was read: no row (pgx.ErrNoRows) is a root
			// that is gone. A row naming no chain cannot come back, the
			// update setting it; nil is refused, not followed.
			return nil, fmt.Errorf("begin a chain for run %s: %w", c.RootID, errors.Join(err, errNoChainBegun))
		}
		id = *made
	}
	st, err := readChain(ctx, d.q, c, id)
	if err != nil {
		return nil, err
	}
	d.chain = st
	return st, nil
}

// readChain is chain id of the run's tree as it stands.
func readChain(ctx context.Context, q HandoverReads, c db.HandoverContextRow, id uuid.UUID) (*chainState, error) {
	st := &chainState{id: id, limit: chainLimit(c), budget: c.ChainBudget}
	if err := st.count(ctx, q); err != nil {
		return nil, err
	}
	var err error
	if st.spent, err = q.ChainSpent(ctx, id); err != nil {
		return nil, fmt.Errorf("add up the chain's spending: %w", err)
	}
	return st, nil
}

// count reads how many hand-overs the chain has taken up, and the hop the
// next one takes.
func (ch *chainState) count(ctx context.Context, q HandoverReads) error {
	counted, err := q.ChainHandovers(ctx, ch.id)
	if err != nil {
		return fmt.Errorf("count the chain's hand-overs: %w", err)
	}
	ch.made, ch.next = counted.Made, counted.NextHop
	return nil
}

// sayLimit tells the chat its chain reached its limit, once a chain whoever
// is refused: the line, or "" when it was said before.
func (d *decider) sayLimit(ctx context.Context, to string) (string, error) {
	n, err := d.q.MarkLimitSaid(ctx, d.chain.id)
	if err != nil || n == 0 {
		if err != nil {
			err = fmt.Errorf("mark the chain's limit said: %w", err)
		}
		return "", err
	}
	line := fmt.Sprintf("Stopped after %s, so %s was not asked. Reply here to carry on.", handoversCounted(d.chain.limit), to)
	if _, err := d.q.InsertChainLine(ctx, db.InsertChainLineParams{RunID: d.c.RootID, Text: line}); err != nil {
		return "", fmt.Errorf("say the chain stopped: %w", err)
	}
	return line, nil
}

// errNoChainBegun is a chain begun for a root that came back naming none.
var errNoChainBegun = errors.New("no chain was begun")

// handoverOf is the channel's hand-over rules and its id: none for a
// conversation in no channel (an API run's own), whose agents only mention.
func handoverOf(reg Registry, c db.HandoverContextRow) (Handover, uuid.UUID) {
	if c.ChannelID == nil || c.Provider == nil {
		return nil, uuid.Nil
	}
	ho, ok := reg.Handover(*c.Provider)
	if !ok {
		return nil, uuid.Nil
	}
	return ho, *c.ChannelID
}

// chainBudget is a budget as the chain's int32 column holds it: one past it
// is taken as the most, as no chain could spend it.
func chainBudget(budget int64) int32 {
	if budget >= math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(budget) //nolint:gosec // bounded just above
}

// handoversCounted is n hand-overs, in words.
func handoversCounted(n int32) string {
	if n == 1 {
		return "1 hand-over"
	}
	return fmt.Sprintf("%d hand-overs", n)
}
