package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type outcome struct {
	run        uuid.UUID // a run started for this message, to hand to the workers
	steered    uuid.UUID // the run already working, which this message was sent to
	answers    bool      // whether that run asked, and this is its answer
	unanswered string    // why a message that asked for an answer gets none
	// requeued are the runs queued again because the message gave up, answered or
	// stopped what they waited for.
	requeued []db.RequeueAnsweredRow
	// decided is the run whose request the message decided.
	decided uuid.UUID
	// notice is the message the brain queued a notice about, to send now.
	notice uuid.UUID
	// stopChain is the chain a person's "stop" stops, once the message
	// commits; who is how the chat is told who stopped it.
	stopChain *uuid.UUID
	stopBy    uuid.UUID
	stopWho   string
	// over is the run that stands for a yes to a schedule or a watcher, which the brain
	// took itself, begun are the runs that the yes began, and saved is what it left to do.
	over  uuid.UUID
	begun []uuid.UUID
	saved func(context.Context)
}

// answer is what a stored message does: answers a request its sender was
// asked, starts a run, or steers the one already working. from is where it was
// written, as a request it gives up records it.
//
// An answer comes first: a tap on the brain's own prompt asks it whatever the
// channel's word or where it answers, as does a typed code, and a typed
// answer is read before steering,
// so a yes is never a steer, never the next run's input, and never gives up
// the very request it answers. A message that answered is not marked as
// asking, so no run ever takes it.
func answer(ctx context.Context, q Queries, ch Channel, s db.Session, m Delivery, t tap, messageID uuid.UUID, from via) (outcome, error) {
	c := chat{q: q, ch: ch, s: s, m: m, message: messageID}
	if m.Answer != nil {
		return answerTap(ctx, c, t)
	}
	if !asksUs(ch, s, m) {
		// "yes 7K2F" answers where its person writes it, a group thread
		// without a mention too, but only where the channel answers at all.
		if !answersHere(ch.answering(), SessionKind(s.Kind), m.Inbound) {
			return outcome{}, nil
		}
		out, handled, err := typedAnswer(ctx, c, false)
		if handled || err != nil {
			return out, err
		}
		// So does "yes 4821" to what this bot proposed on a schedule or a watcher:
		// its words ask for just that, and name nobody else.
		if namesSomebody(m) {
			return outcome{}, nil
		}
		out, _, err = c.takeYes(ctx, from)
		return out, err
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Files) == 0 && len(m.Missed) == 0 {
		return outcome{unanswered: "the message has no text"}, nil
	}
	stop := false
	// A tap's words are what was chosen, never a typed yes; and
	// acceptChoice asked a tap whether it may start before it was stored.
	if m.Choice == nil {
		if !m.Notice {
			if out, handled, err := typedAnswer(ctx, c, true); handled || err != nil {
				return out, err
			}
			if out, handled, err := c.takeYes(ctx, from); handled || err != nil {
				return out, err
			}
		}
		if why, err := mayStart(ctx, q, ch.TeamID, m.UserID); err != nil || why != "" {
			return outcome{unanswered: why}, err
		}
		// "stop" to a bot of a chat whose chain is at work stops the chain,
		// from someone who may start runs; with no chain it is a message.
		if stop = saysStop(ch, m); stop {
			switch chain, err := toStop(ctx, c); {
			case err != nil && !errors.Is(err, pgx.ErrNoRows):
				return outcome{}, err
			case chain != nil:
				if err := stopTaken(ctx, q, ch, s, messageID, *chain); err != nil {
					return outcome{}, err
				}
				// What its agent has at work outside the chain is not the chain's to stop.
				_, requeued, err := stopAll(ctx, c, nil, chain, from)
				if err != nil {
					return outcome{}, err
				}
				return outcome{
					requeued:  requeued,
					stopChain: chain, stopBy: m.UserID, stopWho: names.CleanName(m.Author.DisplayName),
					unanswered: "it asked the chain at work in this chat to stop",
				}, nil
			}
		}
	}

	// The run at work for the agent this message is for: another agent's in
	// the conversation is not this message's to answer, steer or start.
	var root *uuid.UUID
	switch active, err := activeRun(ctx, q, ch, s, m.UserID); {
	case err == nil:
		root = &active
	case !errors.Is(err, pgx.ErrNoRows):
		return outcome{}, fmt.Errorf("active run in session %s: %w", s.ID, err)
	}

	// "Stop" is anyone's, so it goes to all of the agent's work here, before
	// anything it may be to the writer's own.
	var others []uuid.UUID
	var requeued []db.RequeueAnsweredRow
	if stop {
		var err error
		if others, requeued, err = stopAll(ctx, c, root, nil, from); err != nil {
			return outcome{}, err
		}
	}

	// A run that asked its person something is waiting on this: the
	// message is their answer, never a steer that would give it up. A "stop"
	// answers nothing: it has ended what it was asked.
	if !m.Notice && !stop {
		if out, answered, err := answerQuestion(ctx, q, ch, s, m, messageID, root); answered || err != nil {
			return out, err
		}
	}

	if root != nil {
		active := *root
		if err := q.MarkMessageAsks(ctx, db.MarkMessageAsksParams{MessageID: messageID, RunID: active}); err != nil {
			return outcome{}, fmt.Errorf("mark message %s as asking: %w", messageID, err)
		}
		who, err := q.MessageSpeaker(ctx, messageID)
		if err != nil {
			return outcome{}, fmt.Errorf("who wrote message %s: %w", messageID, err)
		}
		screen, err := aboutScreen(ctx, q, active, m)
		if err != nil {
			return outcome{}, err
		}
		if err := steerTree(ctx, q, active, steer(who, m)+screen, &m.UserID, m.OnlyAtWork); err != nil {
			return outcome{}, err
		}
		if m.Notice {
			return outcome{steered: active}, nil
		}
		var again *db.RequeueAnsweredRow
		if stop {
			again, err = stopRun(ctx, q, active, m.UserID, from.name)
		} else {
			again, err = Supersede(ctx, q, active, m.UserID, from.name)
		}
		if err != nil {
			return outcome{}, err
		}
		if again != nil {
			requeued = append(requeued, *again)
		}
		return outcome{steered: active, requeued: requeued}, nil
	}

	// A stop with only others' work to stop has done all it is for.
	if len(others) > 0 {
		if err := taken(ctx, q, ch, s, messageID, others[0]); err != nil {
			return outcome{}, err
		}
		return outcome{steered: others[0], requeued: requeued}, nil
	}

	if m.OnlyAtWork {
		return outcome{unanswered: nothingAtWork}, nil
	}

	// Said aloud to an agent with nothing at work it begins nothing: of two that
	// were told to stop, the first may have been all there was to stop.
	if stop && len(m.Called) > 0 {
		return outcome{unanswered: nothingToStop}, nil
	}

	if why, err := cannotRun(ctx, q, ch.TeamID, answererOf(ch, s)); err != nil || why != "" {
		return outcome{unanswered: why}, err
	}

	id := uuid.New()
	var works *uuid.UUID // the computer it may work
	if m.Computer != nil {
		works = m.Device
	}
	_, err := q.CreateChannelRun(ctx, db.CreateChannelRunParams{
		ID: id, TeamID: ch.TeamID, SessionID: s.ID, UserID: &m.UserID,
		Input: inputOf(m), MessageID: &messageID, BotID: ch.BotID, DeviceID: works,
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// The pick inserted nothing: something it needs went since the hook
		// read it (the bot named, the agent that answers, or the message).
		// A retry would find the same.
		return outcome{unanswered: "no run could start for it: its bot or the agent that answers it was removed since it arrived"}, nil
	case err != nil:
		return outcome{}, fmt.Errorf("start a run for %q: %w", m.ExternalID, err)
	}
	if works != nil && m.Computer.Screen != "" {
		if err := q.ShowComputer(ctx, db.ShowComputerParams{RunID: id, Screen: m.Computer.Screen, Picture: m.Computer.Picture}); err != nil {
			return outcome{}, fmt.Errorf("keep the window run %s was shown: %w", id, err)
		}
	}
	if err := q.MarkMessageAsks(ctx, db.MarkMessageAsksParams{MessageID: messageID, RunID: id}); err != nil {
		return outcome{}, fmt.Errorf("mark message %s as asking: %w", messageID, err)
	}
	if _, err := q.ConsumeMessages(ctx, db.ConsumeMessagesParams{RunID: id, Only: &messageID}); err != nil {
		return outcome{}, fmt.Errorf("hand run %s the message it answers: %w", id, err)
	}
	return outcome{run: id}, nil
}

// takeYes takes a plain yes to what this bot proposed on a schedule or a watcher, and
// tells the chat what came of it. A run at work is no part of it: the yes may come while
// one works for somebody else. It is not handled where nothing waits on its code here.
//
// What came of it is kept as a run that is over, by the agent that asked. So a chat that is
// read live shows it as any answer, and that agent reads it in its next catch-up, and
// does not ask for the yes again. Elsewhere it is posted.
func (c chat) takeYes(ctx context.Context, from via) (outcome, bool, error) {
	code, ok := YesCode(c.m.Text, c.ch.answering().Trigger)
	if !ok || from.yeses == nil || c.m.Choice != nil || c.m.Notice {
		return outcome{}, false, nil
	}
	if len(c.m.Files) > 0 || len(c.m.Missed) > 0 { // somebody has to read what came with it
		return outcome{}, false, nil
	}
	got, err := from.yeses.TakeYes(ctx, c.q, Yes{
		Team: c.ch.TeamID, User: c.m.UserID, Session: c.s.ID, Message: c.message, Bot: c.ch.BotID, Code: code,
	})
	if err != nil || got.Run == uuid.Nil {
		return outcome{}, false, err
	}
	run, err := c.keepTaken(ctx, got)
	if err != nil {
		return outcome{}, true, err
	}
	var out outcome
	if !from.live {
		if out, err = c.tell(ctx, run, got.Says, ReplyNotice{}); err != nil {
			return outcome{}, true, err
		}
	}
	out.over, out.begun, out.saved = run, got.Begun, got.Saved
	return out, true, nil
}

// keepTaken makes the run that stands for a yes which the brain took, over at once: its
// start and its end, its answer in the conversation, and the message as taken by it. Who
// reads a chat live shows nothing of a run that was never told to start.
func (c chat) keepTaken(ctx context.Context, got Taken) (uuid.UUID, error) {
	id := uuid.New()
	name, err := c.q.CreateTakenRun(ctx, db.CreateTakenRunParams{ID: id, AskedBy: got.Run, MessageID: c.message, Output: got.Says})
	if err != nil {
		return uuid.Nil, fmt.Errorf("keep what came of a yes: %w", err)
	}
	began, err := json.Marshal(map[string]string{"agent": name})
	if err != nil {
		return uuid.Nil, fmt.Errorf("name the agent that run %s of a yes is by: %w", id, err)
	}
	if _, err := c.q.AppendBrainRunEvent(ctx, db.AppendBrainRunEventParams{RunID: id, Kind: "started", Payload: began}); err != nil {
		return uuid.Nil, fmt.Errorf("start run %s of a yes: %w", id, err)
	}
	seq, err := c.q.AppendBrainRunEvent(ctx, db.AppendBrainRunEventParams{RunID: id, Kind: "finished", Payload: []byte(`{"status":"succeeded"}`)})
	if err != nil {
		return uuid.Nil, fmt.Errorf("finish run %s of a yes: %w", id, err)
	}
	n, err := c.q.InsertPost(ctx, db.InsertPostParams{RunID: id, EventSeq: seq, Kind: db.PostAnswer, Text: got.Says})
	if err != nil {
		return uuid.Nil, fmt.Errorf("post what came of a yes, run %s: %w", id, err)
	}
	if n == 0 {
		return uuid.Nil, fmt.Errorf("what came of a yes, run %s, was not posted", id)
	}
	return id, taken(ctx, c.q, c.ch, c.s, c.message, id)
}

// namesSomebody is whether a message that does not ask the bot names somebody else,
// whom it is for then. It may name this bot: one that is called by a word of its own is
// not asked by its name. Where the platform tells of no mentions, an @ may be anybody's.
func namesSomebody(m Delivery) bool {
	if len(m.Mentions) > 0 {
		return slices.ContainsFunc(m.Mentions, func(x Mention) bool { return !x.IsUs })
	}
	return strings.Contains(m.Text, "@")
}

// taken notes that a message went to a run for what it is, an answer or a
// stop, and not as its input (store query RecordTaken): the same message
// delivered again does nothing again, and a stream of what comes of it can
// follow that run. A conversation nobody answers has no one to note.
func taken(ctx context.Context, q Queries, ch Channel, s db.Session, messageID, run uuid.UUID) error {
	a := answererOf(ch, s)
	if a.nobody() {
		return nil
	}
	if err := q.RecordTaken(ctx, db.RecordTakenParams{
		MessageID: messageID, SessionID: s.ID, AgentID: a.agent, Builder: a.builder, RunID: run,
	}); err != nil {
		return fmt.Errorf("note that run %s has message %s: %w", run, messageID, err)
	}
	return nil
}

// toStop is the chain a "stop" stops: nil is none, and its answerer's run, if
// one is at work, reads the word. Sent again it is for the chain it was taken
// for. Said aloud it is for what whoever it goes to is at work on, as another
// agent's chain may be at work beside them; with nothing of theirs, and typed,
// it is for the chain at work in the chat.
func toStop(ctx context.Context, c chat) (*uuid.UUID, error) {
	if chain, err := chainAtWork(ctx, c, &c.message); !errors.Is(err, pgx.ErrNoRows) {
		return chain, err
	}
	if len(c.m.Called) > 0 {
		if chain, err := atWorkWhenSaid(ctx, c, c.message); !errors.Is(err, pgx.ErrNoRows) {
			return chain, err
		}
	}
	return chainAtWork(ctx, c, nil)
}

// chainAtWork is the chain a chat has at work (store query ActiveSessionChain),
// and of a "stop" that was taken only the one it was taken for, by whoever
// answers it here. pgx.ErrNoRows is none.
func chainAtWork(ctx context.Context, c chat, taken *uuid.UUID) (*uuid.UUID, error) {
	a := answererOf(c.ch, c.s)
	chain, err := c.q.ActiveSessionChain(ctx, db.ActiveSessionChainParams{
		SessionID: c.s.ID, Taken: taken, AgentID: a.agent, Builder: a.builder,
	})
	if err != nil {
		return nil, fmt.Errorf("the chain at work in session %s: %w", c.s.ID, err)
	}
	return &chain.ID, nil
}

// atWorkWhenSaid is what a chat's answerer was at work on when a message was
// said (store query AtWorkWhenSaid): a chain, nil for a run with none, or
// pgx.ErrNoRows for nothing.
func atWorkWhenSaid(ctx context.Context, c chat, message uuid.UUID) (*uuid.UUID, error) {
	a := answererOf(c.ch, c.s)
	chain, err := c.q.AtWorkWhenSaid(ctx, db.AtWorkWhenSaidParams{MessageID: message, AgentID: a.agent, Builder: a.builder})
	if err != nil {
		return nil, fmt.Errorf("what was at work when message %s was said: %w", message, err)
	}
	return chain, nil
}

// stopTaken notes a "stop" as taken, by the run its chain is at. Sent again
// once the chain has stopped, it would else be read as something to work on.
func stopTaken(ctx context.Context, q Queries, ch Channel, s db.Session, messageID, chain uuid.UUID) error {
	run, err := q.ChainLastRun(ctx, chain)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the run chain %s is at: %w", chain, err)
	}
	return taken(ctx, q, ch, s, messageID, run)
}

// Steering is what steering a tree needs.
type Steering interface {
	SteerTree(ctx context.Context, arg db.SteerTreeParams) (string, error)
}

// SteerTree leaves a person's message for the run of root's tree doing the
// work now (store query SteerTree): a delegate at work reads it at its next
// step, rather than its root after the delegate returns. person wrote it, nil
// for nobody. The caller holds the session's lock, and found root at work for
// that person's access (ActiveAgentRun).
func SteerTree(ctx context.Context, q Steering, root uuid.UUID, text string, person *uuid.UUID) error {
	return steerTree(ctx, q, root, text, person, false)
}

// steerTree is SteerTree, and passing that it is for a run at work alone.
func steerTree(ctx context.Context, q Steering, root uuid.UUID, text string, person *uuid.UUID, passing bool) error {
	if _, err := q.SteerTree(ctx, db.SteerTreeParams{RootID: root, Text: text, Passing: passing, Person: person}); err != nil {
		return fmt.Errorf("steer the tree of run %s: %w", root, err)
	}
	return nil
}

// Why a message is stored unanswered, as the dashboard reads them: it tells
// the person each in words of its own by matching the phrase each holds
// ("may not start runs", "no agent answers", "no model"), which
// TestTheUnansweredReasonsKeepTheWordsTheDashboardReads pins.
const (
	mayNotStart    = "the sender's member may not start runs"
	noAgentAnswers = "no agent answers this conversation: start one with an agent"
	noBuilderModel = "the team has no model set, so its builder cannot run"
	nothingToStop  = "it has nothing at work to stop"
	nothingAtWork  = "it has nothing at work that this is for"
)

// mayStart is why the sender may not start runs, or "" when they may: the
// one check for a typed message and a tap alike.
func mayStart(ctx context.Context, q Queries, teamID, userID uuid.UUID) (string, error) {
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: teamID, UserID: userID, Action: "run:write"})
	if err != nil {
		return "", fmt.Errorf("may %s start runs: %w", userID, err)
	}
	if !may {
		return mayNotStart, nil
	}
	return "", nil
}

// answerer is who answers a conversation: its builder; else its agent, the
// one the conversation was started with, else the agent of the bot the
// message was sent to (on a custom channel, the channel's default). Every
// channel names one; the hub answers none. CreateChannelRun's pick reads the
// same, in the same order.
//
// Made only by answererOf, so it is one of three: {builder: true} (no agent:
// the builder is none of the team's agents), {agent: a}, or {} nobody: a
// conversation whose agent was deleted since it began (sessions.agent_id is
// SET NULL), or a dashboard one started before its pick was required on a
// team with no agent to give it (a schedule's or a watcher's session is its
// trigger's, and given none). The sender is told so.
type answerer struct {
	builder bool
	agent   *uuid.UUID
}

// answererOf is who answers a message in s on ch, as answerer says.
func answererOf(ch Channel, s db.Session) answerer {
	switch {
	case s.Builder:
		return answerer{builder: true}
	case s.AgentID != nil:
		return answerer{agent: s.AgentID}
	}
	return answerer{agent: ch.AgentID}
}

func (a answerer) nobody() bool { return !a.builder && a.agent == nil }

// someoneSaidStop is what work for other access is told of a "stop". Never the
// writer's own words: work with an admin's tools would read a guest's.
const someoneSaidStop = "Someone in this chat: stop"

// stopAll has a "stop" reach all that it is for here beside own: the agent's
// work (stopOthers), and what the writer's automations ask them (stopAsking).
func stopAll(ctx context.Context, c chat, own, chain *uuid.UUID, from via) ([]uuid.UUID, []db.RequeueAnsweredRow, error) {
	told, requeued, err := stopOthers(ctx, c, own, chain, from)
	if err != nil {
		return nil, nil, err
	}
	asked, again, err := stopAsking(ctx, c, from)
	return append(told, asked...), append(requeued, again...), err
}

// stopOthers has a "stop" reach all that the agent it is for has at work here
// beside own, the writer's: what it does for people who may use more or less
// than them, and not what is in chain, which is stopped as one. It begins
// nothing where it comes too late. What waits for an answer, for its delegates
// or for room in the sandbox is queued again to read it, and returned with the runs told; a
// request waits for the person it was made for, as with any message of another's.
func stopOthers(ctx context.Context, c chat, own, chain *uuid.UUID, from via) ([]uuid.UUID, []db.RequeueAnsweredRow, error) {
	a := answererOf(c.ch, c.s)
	if a.agent == nil {
		return nil, nil, nil
	}
	runs, err := c.q.AgentRunsAtWork(ctx, db.AgentRunsAtWorkParams{SessionID: c.s.ID, AgentID: *a.agent, Chain: chain})
	if err != nil {
		return nil, nil, fmt.Errorf("what agent %s has at work in session %s: %w", *a.agent, c.s.ID, err)
	}
	var told []uuid.UUID
	var woken []db.RequeueAnsweredRow
	for _, run := range runs {
		if own != nil && run == *own {
			continue
		}
		if err := steerTree(ctx, c.q, run, someoneSaidStop, nil, true); err != nil {
			return nil, nil, err
		}
		again, err := stopRun(ctx, c.q, run, c.m.UserID, from.name)
		if err != nil {
			return nil, nil, err
		}
		if again != nil {
			woken = append(woken, *again)
		}
		told = append(told, run)
	}
	return told, woken, nil
}

// activeRun is the top-level run at work that a message in s is for: the
// builder's in a builder's conversation, which has no other; else its
// agent's own, one writer to its transcript, never another agent's (a
// sibling bot's in the same chat), and never its work for people who may use
// more or less than person, whose words would steer tools that are not
// theirs. pgx.ErrNoRows is none, as it always is for nobody. Read under the
// session's lock, as ActiveSessionRun says.
func activeRun(ctx context.Context, q Queries, ch Channel, s db.Session, person uuid.UUID) (uuid.UUID, error) {
	switch a := answererOf(ch, s); {
	case a.builder:
		return q.ActiveSessionRun(ctx, s.ID)
	case a.nobody():
		return uuid.Nil, pgx.ErrNoRows
	default:
		return q.ActiveAgentRun(ctx, db.ActiveAgentRunParams{SessionID: s.ID, AgentID: a.agent, TeamID: ch.TeamID, Person: &person})
	}
}

// cannotRun is why whoever answers this conversation cannot run, or "" when
// they can: the builder needs the team's model; an agent nothing (its row is
// held by the conversation's, the bot's or the channel's key); and nobody is
// why it gets no answer.
func cannotRun(ctx context.Context, q Queries, teamID uuid.UUID, a answerer) (string, error) {
	switch {
	case a.nobody():
		return noAgentAnswers, nil
	case a.builder:
		can, err := q.BuilderCanRun(ctx, teamID)
		if err != nil {
			return "", fmt.Errorf("can the builder of %s run: %w", teamID, err)
		}
		if !can {
			return noBuilderModel, nil
		}
		return "", nil
	}
	// An agent: its row is held by the key that names it.
	return "", nil
}

// asksUs is whether a stored message asks the bot. A tap on a surface the
// bot showed asks it wherever the channel answers, as a tap on its prompt
// does, with no mention and no word.
func asksUs(ch Channel, s db.Session, m Delivery) bool {
	if m.Choice != nil {
		return answersHere(ch.answering(), SessionKind(s.Kind), m.Inbound)
	}
	return addressed(ch.answering(), SessionKind(s.Kind), m.Inbound)
}

// addressed is whether a message asks the bot. Never from a bot or from
// before the bot was there; the owner writing to the account itself always,
// or, when the channel has a trigger word, when it holds the word; never
// outside where the channel answers. Inside it, a channel with a
// trigger word is asked by a message holding the word, in a direct chat or a
// group alike; one without is asked by every direct message and a group
// message that mentions us, or answers what our agent asked its author. The
// one rule for starting a run, steering one, queueing a stranger and telling
// them so.
func addressed(a Answering, kind SessionKind, in Inbound) bool {
	if !answersHere(a, kind, in) {
		return false
	}
	if in.Asked {
		return true
	}
	if in.ToSelf {
		// A word, once set, applies, so notes to self stay notes.
		return a.Trigger == "" || HasWord(in.Text, a.Trigger)
	}
	if a.Trigger != "" {
		return HasWord(in.Text, a.Trigger)
	}
	return kind == SessionDirect || slices.ContainsFunc(in.Mentions, func(x Mention) bool { return x.IsUs })
}

// answersHere is whether the channel reads a message here at all: never a
// bot's or one from before the bot was there, and never outside where the
// channel answers. The owner writing to the account itself is read wherever
// it answers: nobody else is in that conversation.
func answersHere(a Answering, kind SessionKind, in Inbound) bool {
	if in.Author.IsBot || in.Historical {
		return false
	}
	if in.ToSelf {
		return true
	}
	if kind == SessionDirect {
		return a.Where != AnswersInGroups
	}
	return a.Where != AnswersInDirect
}

// steer is a message as the run it steers reads it, with who sent it: by the
// name a run it began would be told, or as someone in the chat, never by
// their address, which on some platforms is their phone number. A notice says
// itself that nobody did.
func steer(from db.MessageSpeakerRow, m Delivery) string {
	if m.Notice {
		return m.Text
	}
	who := "Someone in the chat"
	if from.Name != "" {
		who = from.Speaker()
	}
	said := who + ": " + inputOf(m)
	if len(m.Files) == 0 {
		return said
	}
	// A run reads a steer's text alone; the files it names are in the
	// conversation for attachments() to list.
	names := make([]string, len(m.Files))
	for i, f := range m.Files {
		names[i] = f.Filename
		if names[i] == "" {
			names[i] = "a file with no name"
		}
	}
	return said + "\n[sent with " + strings.Join(names, ", ") + "]"
}

// aboutScreen is what words said to a run at work are told with, where it works a
// computer: the run keeps the one its first words were said on. A window that
// came with these was never shown to it, those said on another computer are
// about a screen it cannot see, and with no leave given it does no more there.
// That last is the app's to hold to, which does the steps.
func aboutScreen(ctx context.Context, q Queries, run uuid.UUID, m Delivery) (string, error) {
	if m.Device == nil {
		return "", nil
	}
	works, err := q.RunComputer(ctx, run)
	switch {
	case err != nil:
		return "", fmt.Errorf("the computer that run %s works: %w", run, err)
	case works == nil:
		return "", nil
	case *works != *m.Device:
		return "\n[Said on another computer than the one you work. You cannot see that one: say so if this is about its screen.]", nil
	case m.Computer == nil:
		return "\n[They do not let agents work this computer any more: write no more steps, and say what is not done.]", nil
	case m.Computer.Screen != "":
		return "\n[This may be about what is in front of them now: look before you go on.]", nil
	}
	return "", nil
}

// inputOf is what a message asks a run. A run's first message names the files
// sent with it, so a message of files alone asks that they be looked at.
//
// A file sent and not kept is said after it, so the run can tell the person
// what it never saw rather than answer as if it had.
func inputOf(m Delivery) string {
	said := mention.Show(m.Text, kept(m))
	if strings.TrimSpace(m.Text) == "" && len(m.Files) > 0 {
		said = "The message is the files sent with it."
	}
	if len(m.Missed) == 0 {
		return said
	}
	missed := "[Not received: " + strings.Join(m.Missed, "; ") + ".]"
	if strings.TrimSpace(said) == "" {
		return missed
	}
	return said + "\n" + missed
}

// Superseding is what giving up a request needs: the requests, their events,
// and the run queued again.
type Superseding interface {
	SupersedeApprovals(ctx context.Context, arg db.SupersedeApprovalsParams) ([]db.Approval, error)
	EndTreeRoomWaits(ctx context.Context, arg db.EndTreeRoomWaitsParams) (int64, error)
	AppendDecidedEvents(ctx context.Context, ids []uuid.UUID) error
	RequeueAnswered(ctx context.Context, id uuid.UUID) (db.RequeueAnsweredRow, error)
	WakeParked(ctx context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error)
}

// Supersede is a person writing to a run that waits on them: writing again
// before answering is moving on from what they were asked, so every request
// in the run's tree made for them ends, answered by them, and the run is
// queued again, once nothing else waits, to read what they wrote. Without
// this, their words would be read only after the call they were asked about
// was made. Other people's requests stand. What the tree waits for in the
// sandbox ends too, whoever wrote: the run reads what they wrote now rather
// than once there is room. The caller holds the session, and hands the run
// returned to the workers once it commits.
func Supersede(ctx context.Context, q Superseding, runID, userID uuid.UUID, via string) (*db.RequeueAnsweredRow, error) {
	ended, err := q.SupersedeApprovals(ctx, db.SupersedeApprovalsParams{RootRunID: runID, UserID: userID, Via: via})
	if err != nil {
		return nil, fmt.Errorf("give up what run %s asked %s: %w", runID, userID, err)
	}
	waits, err := q.EndTreeRoomWaits(ctx, db.EndTreeRoomWaitsParams{RootRunID: runID, Ended: db.RoomWaitSuperseded})
	if err != nil {
		return nil, fmt.Errorf("give up what run %s waits for in the sandbox: %w", runID, err)
	}
	if len(ended) == 0 && waits == 0 {
		return wakeParkedForDelegates(ctx, q, runID)
	}
	if len(ended) > 0 {
		ids := make([]uuid.UUID, len(ended))
		for i, a := range ended {
			ids[i] = a.ID
		}
		if err := q.AppendDecidedEvents(ctx, ids); err != nil {
			return nil, fmt.Errorf("record what run %s no longer asks: %w", runID, err)
		}
	}
	row, err := q.RequeueAnswered(ctx, runID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Still running, parking or waiting on someone else: its park, or
		// the last answer, queues it.
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("queue run %s again: %w", runID, err)
	}
	return &row, nil
}

// wakeParkedForDelegates queues runID again if it parked to wait for its
// delegates in the background, so the message is read now rather than at
// their next report. Its row is locked first, as every wake of such a run
// locks it (Queries.WakeParked). Nil when it is not parked so.
func wakeParkedForDelegates(ctx context.Context, q Superseding, runID uuid.UUID) (*db.RequeueAnsweredRow, error) {
	woke, ok, err := q.WakeParked(ctx, runID)
	if err != nil {
		return nil, fmt.Errorf("queue run %s again: %w", runID, err)
	}
	if !ok {
		return nil, nil
	}
	return &db.RequeueAnsweredRow{ID: woke.ID, Attempt: woke.Attempt}, nil
}

// typedAnswer reads a typed message as an answer, as answerTyped does, and
// marks one it was as an answer: whatever it did (decided a request, was told
// its request is over, was asked which code it meant), it is the person
// acting on a request, not something said, and leaves the conversation as a
// tap does. Kept, not dropped, since its notice answers it. Marked after it is
// stored, unlike a tap: a typed message is known to be an answer only by
// reading it against the requests, which needs its row for the notice. The
// same transaction holds the session, so no reader sees it unmarked.
//
// A bare yes or no, told the code, is marked too: while a request waits its
// run is parked on that very request, so a bare yes is about it, and shown to
// the model it would read as an approval when nothing was decided.
func typedAnswer(ctx context.Context, c chat, addressed bool) (outcome, bool, error) {
	out, handled, err := answerTyped(ctx, c, addressed)
	if err != nil || !handled {
		return out, handled, err
	}
	if err := c.q.MarkMessageAnswer(ctx, c.message); err != nil {
		return outcome{}, true, fmt.Errorf("mark message %s as an answer: %w", c.message, err)
	}
	if out.decided != uuid.Nil {
		if err := taken(ctx, c.q, c.ch, c.s, c.message, out.decided); err != nil {
			return outcome{}, true, err
		}
	}
	return out, true, nil
}

// mentionWord is a word that is mentions and nothing else, in any form a
// channel writes them: <@U0LEDGER>, <@!42>, <@U0|ledger>, @ledger.
var mentionWord = regexp.MustCompile(`^(?:(?:<[@!][^<>]*>)+|@[^@<>,]+)[.,!?;:]*$`)

// saysStop is whether somebody says "stop" with a message. A notice is nobody's
// words.
func saysStop(ch Channel, m Delivery) bool {
	return !m.Notice && isStop(m.Text, ch.TriggerWord, m.Called)
}

// isStop is whether a message says "stop" and nothing else, past the mentions
// and the trigger word that address it, in any case: the same rule on every
// channel, whatever form its mentions take. Said aloud a name has no mark on
// it, so there the names it goes to are given (spokenStop).
//
// Only a whole mention is passed over: a word that merely holds an @ or a < is
// something else that they said.
func isStop(text, trigger string, called []string) bool {
	if len(called) > 0 {
		return spokenStop(text, called)
	}
	var left []string
	for _, w := range strings.Fields(text) {
		if mentionWord.MatchString(w) || (trigger != "" && strings.EqualFold(w, trigger)) {
			continue
		}
		left = append(left, strings.ToLower(strings.Trim(w, ".!,;:")))
	}
	return len(left) == 1 && left[0] == "stop"
}
