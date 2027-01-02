package triggers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A trigger is what the rules shared by schedules and watchers read of
// either: whose it is, what it runs and where it answers. One set of rules
// for both, so "may this maker still post here" cannot drift between them.
type trigger struct {
	id, team uuid.UUID
	maker    *uuid.UUID
	agent    *uuid.UUID
	target   string
	// device is the one it runs on, for TargetDevice.
	device *uuid.UUID
	status string
	// noun is what it is, as a person reads it: "schedule" or "watcher".
	noun string
}

func scheduleOf(row *db.Schedule) trigger {
	return trigger{
		id: row.ID, team: row.TeamID, maker: row.CreatedBy, agent: row.AgentID, target: row.Target,
		device: row.DeviceID, status: row.Status, noun: "schedule",
	}
}

func watcherOf(row *db.Watcher) trigger {
	return trigger{
		id: row.ID, team: row.TeamID, maker: row.CreatedBy, agent: row.AgentID, target: row.Target,
		device: row.DeviceID, status: row.Status, noun: "watcher",
	}
}

// hasAgent refuses to start one with no agent to run (NoAgent).
func hasAgent(t trigger) error {
	if t.agent == nil {
		return noAgent(t.noun)
	}
	return nil
}

func noAgent(noun string) error {
	return refuse(Conflict, "this %s has no agent to run it; choose one first", noun)
}

// session is the trigger's own conversation.
func (t trigger) session(ctx context.Context, q *db.Queries) (db.Session, error) {
	if t.noun == "watcher" {
		return q.GetTriggerSessionOfWatcher(ctx, &t.id)
	}
	return q.GetTriggerSessionOfSchedule(ctx, &t.id)
}

// postsInGroup is whether a trigger's answers reach a group (postsToGroup),
// reading its conversation when that depends on it. One whose conversation
// is gone is refused: it can answer nowhere.
func postsInGroup(ctx context.Context, q *db.Queries, t trigger) (bool, error) {
	switch t.target {
	case TargetChannel:
		return true, nil
	case TargetChat:
		ss, err := t.session(ctx, q)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, refuse(Conflict, "this %s's conversation is gone; delete it and make another", t.noun)
		}
		if err != nil {
			return false, fmt.Errorf("read the %s's conversation: %w", t.noun, err)
		}
		return postsToGroup(t.target, ss.Kind), nil
	}
	return false, nil
}

// makerMayPost is whether a trigger's maker may still post where it answers:
// anywhere, unless a group reads it, which takes channel:write.
func makerMayPost(ctx context.Context, q *db.Queries, t trigger) (bool, error) {
	group, err := postsInGroup(ctx, q, t)
	if err != nil || !group {
		return !group, err
	}
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: t.team, UserID: *t.maker, Action: channelWrite})
	if err != nil {
		return false, fmt.Errorf("check the maker may post in the channel: %w", err)
	}
	return may, nil
}

// mayResume refuses to start a paused trigger again unless its maker may still
// run it and post where it answers, and it has an agent. The refusal says what
// is left to do, which for one that answers its maker alone is not to have it
// taken over.
func mayResume(ctx context.Context, q *db.Queries, t trigger) error {
	group, err := postsInGroup(ctx, q, t)
	if err != nil {
		return err
	}
	left := "an admin can take it over first"
	if !handsOn(t, group) {
		left = "it answers them alone, so nobody else can take it over"
	}
	who := "the person who made this " + t.noun
	if t.maker == nil {
		return refuse(Conflict, "%s has left; %s", who, left)
	}
	if err := mayRun(ctx, q, t.team, *t.maker, Conflict,
		who+" may no longer start runs in this team; "+left); err != nil {
		return err
	}
	if may, err := makerMayPost(ctx, q, t); err != nil {
		return err
	} else if !may {
		return refuse(Conflict, "%s may no longer post where a group reads it (channel:write); %s", who, left)
	}
	if err := deviceLinked(ctx, q, t); err != nil {
		return err
	}
	return hasAgent(t)
}

// makerStuck is a paused trigger its maker cannot resume: they left, or may no
// longer run or post where it answers. It is read from who its maker is now,
// never from why it paused, which may be about the maker before them or have
// passed since.
func makerStuck(ctx context.Context, q *db.Queries, t trigger) (bool, error) {
	if t.status != Paused {
		return false, nil
	}
	if t.maker == nil {
		return true, nil
	}
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: t.team, UserID: *t.maker, Action: runWrite})
	if err != nil {
		return false, fmt.Errorf("check the maker may start runs: %w", err)
	}
	if !may {
		return true, nil
	}
	posts, err := makerMayPost(ctx, q, t)
	return !posts, err
}

// handsOn is whether one can be given to someone else, group being whether a
// group reads its answers: not one whose answers would still reach the person
// who made it, in their own direct messages or their own thread.
func handsOn(t trigger, group bool) bool {
	return t.target != TargetDirect && t.target != TargetDevice && (t.target != TargetChat || group)
}

// takeOver refuses unless who may take a trigger over, and holds them: its
// maker cannot resume it, it can be handed on, and who, as whom it runs from
// then, may run it and post where a group reads it.
func takeOver(ctx context.Context, q *db.Queries, who Who, t trigger) error {
	stuck, err := makerStuck(ctx, q, t)
	if err != nil {
		return err
	}
	if !stuck {
		return refuse(Conflict, "only a paused %s whose maker left, or may no longer run or post where it "+
			"answers, can be taken over", t.noun)
	}
	group, err := postsInGroup(ctx, q, t)
	if err != nil {
		return err
	}
	if !handsOn(t, group) {
		return refuse(Conflict, "this %s answers in its maker's direct messages or their own thread, "+
			"so it cannot be handed on; delete it and make another", t.noun)
	}
	if err := holdTaker(ctx, q, who.User); err != nil {
		return err
	}
	if err := mayRun(ctx, q, t.team, who.User, Forbidden,
		"you may not start runs in this team, so a "+t.noun+" taken over by you could not run"); err != nil {
		return err
	}
	if group && !who.ChannelWrite {
		return refuse(Forbidden, "this %s posts where a group reads it, which takes channel:write", t.noun)
	}
	return nil
}

// takenReason is why one taken over is paused, now that a reason about the
// maker before is not about its maker: it waits for the new one to resume it,
// or to choose its agent.
func takenReason(was *string, agent *uuid.UUID) *string {
	switch {
	case was == nil || (*was != MakerGone && *was != MakerCannotRun):
		return was
	case agent == nil:
		return ptr(NoAgent)
	}
	return ptr(ByPerson)
}

// A hold is what keeps a paused trigger from being started again.
type hold struct {
	// MakerCannotResume is that its maker left, or may no longer run it or
	// post where it answers.
	MakerCannotResume bool
	// CanTakeOver is that an admin may take it over then: its answers do not
	// go to its maker alone.
	CanTakeOver bool
}

// holdOf reads what holds a paused trigger, whoever asks. One whose
// conversation is gone can be run by nobody, whoever its maker is, so nothing
// is said of them.
func (s *Service) holdOf(ctx context.Context, t trigger) (h hold, err error) {
	if t.status != Paused {
		return hold{}, nil
	}
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		group, err := postsInGroup(ctx, q, t)
		if err != nil {
			return err
		}
		stuck, err := makerStuck(ctx, q, t)
		h = hold{MakerCannotResume: stuck, CanTakeOver: stuck && handsOn(t, group)}
		return err
	})
	if KindOf(err) == Conflict {
		return hold{}, nil
	}
	return h, err
}

// A gate is what a trigger's run is stopped by before it starts, or nothing
// when it may start, with the conversation it starts in.
type gate struct {
	outcome, pause string
	// busy is its agent still at work where it runs, or the chat it answers
	// in held: a schedule waits within its grace and then skips the time, a
	// watcher holds the change.
	busy bool
	// makerBusy is its maker's user held by a bind moving their sender,
	// which waits for this trigger's row: a schedule's fire tries again
	// shortly, a watcher holds the change as it does for a busy run.
	makerBusy bool
	session   db.Session
	// own is the trigger's own conversation, which CreateTriggeredRun is
	// given so it starts a run there or in its chat and nowhere else.
	own uuid.UUID
	// inChat is a session that is the chat's own, shared with the people in
	// it, rather than the trigger's own, which only it writes in.
	inChat bool
}

// gateOf runs the checks every run a trigger starts passes, in order, as a
// schedule's fire and a watcher's change both do: the maker may still start
// runs (D9) and post where a group reads it, its agent is still there (and
// is held until the run names it), the team is under its hourly cap (D7),
// and its agent is not at work where it runs (D5): the chat it answers in
// (chatOrOpen, whose conversation it takes without waiting), or its own
// conversation. It takes the team's trigger lock for the cap, and holds it,
// with the trigger's row, for the busy check after (busyInChat, busyInOwn).
func gateOf(ctx context.Context, q *db.Queries, t trigger, l Limits, now time.Time) (gate, error) {
	if t.maker == nil {
		return gate{outcome: skippedMaker, pause: MakerGone}, nil
	}
	// The maker's user is held before any row naming them is written, as
	// every path takes users before their rows (store/members.go). A bind
	// moving the maker's sender holds them and waits for this trigger's row,
	// which this transaction holds, so this one does not wait for it.
	held, err := tryHoldUser(ctx, q, *t.maker)
	if err != nil {
		return gate{}, fmt.Errorf("hold the %s's maker: %w", t.noun, err)
	}
	if !held {
		return gate{makerBusy: true}, nil
	}
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: t.team, UserID: *t.maker, Action: runWrite})
	if err != nil {
		return gate{}, fmt.Errorf("check the maker may start runs: %w", err)
	}
	if !may {
		return gate{outcome: skippedMaker, pause: MakerCannotRun}, nil
	}
	session, err := t.session(ctx, q)
	if err != nil {
		return gate{}, fmt.Errorf("read the %s's conversation: %w", t.noun, err)
	}
	if postsToGroup(t.target, session.Kind) {
		may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: t.team, UserID: *t.maker, Action: channelWrite})
		if err != nil {
			return gate{}, fmt.Errorf("check the maker may post in the channel: %w", err)
		}
		if !may {
			return gate{outcome: skippedMaker, pause: MakerCannotRun}, nil
		}
	}
	// An agent deleted leaves none; one still there is held until the run
	// names it.
	if t.agent == nil {
		return gate{outcome: skippedTarget, pause: NoAgent}, nil
	}
	if _, err := q.HoldAgent(ctx, db.HoldAgentParams{ID: *t.agent, TeamID: t.team}); errors.Is(err, pgx.ErrNoRows) {
		return gate{outcome: skippedTarget, pause: NoAgent}, nil
	} else if err != nil {
		return gate{}, fmt.Errorf("hold the %s's agent: %w", t.noun, err)
	}
	if err := q.LockTeamTriggers(ctx, t.team); err != nil {
		return gate{}, fmt.Errorf("take the team's trigger lock: %w", err)
	}
	ran, err := q.CountTriggerRunsInHour(ctx, db.CountTriggerRunsInHourParams{TeamID: t.team, Now: now})
	if err != nil {
		return gate{}, fmt.Errorf("count the team's runs this hour: %w", err)
	}
	if int(ran) >= l.FiresPerHour {
		return gate{outcome: skippedCap}, nil
	}
	chat, found, err := chatOrOpen(ctx, q, t, session)
	if err != nil {
		return gate{}, err
	}
	if !found {
		return busyInOwn(ctx, q, t, session)
	}
	return busyInChat(ctx, q, t, session.ID, chat)
}

// busyInOwn is the gate for a trigger that runs in its own conversation.
// ActiveSessionRun is read under the session's lock elsewhere; here the
// trigger's row and the team's trigger lock are held instead, and they are
// enough. Nobody writes in a trigger's own conversation, and a run finishing
// there ends and makes its follow-up in one commit, so while one works this
// always sees a working run: the old one or its follow-up. runs_one_writer
// then never refuses the run this starts.
func busyInOwn(ctx context.Context, q *db.Queries, t trigger, own db.Session) (gate, error) {
	g := gate{session: own, own: own.ID}
	if _, err := q.ActiveSessionRun(ctx, own.ID); err == nil {
		g.busy = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return gate{}, fmt.Errorf("check the %s's last run: %w", t.noun, err)
	}
	return g, nil
}

// busyInChat is the gate for a trigger that runs in the chat it answers in.
// The chat's conversation is taken without waiting: the trigger's row is
// held, and a delivery or a run finishing there may wait on it (a fired
// run's end counts on its schedule). One held is busy. Taken, its agent's
// run there is read under its lock, as the gateway reads it; only its own
// agent's counts, as each agent has a transcript of its own.
func busyInChat(ctx context.Context, q *db.Queries, t trigger, own uuid.UUID, chat db.Session) (gate, error) {
	g := gate{session: chat, own: own, inChat: true}
	if _, err := q.TryLockSession(ctx, chat.ID); errors.Is(err, pgx.ErrNoRows) {
		g.busy = true
		return g, nil
	} else if err != nil {
		return gate{}, fmt.Errorf("take the chat the %s answers in: %w", t.noun, err)
	}
	if _, err := q.ActiveAgentRun(ctx, db.ActiveAgentRunParams{SessionID: chat.ID, AgentID: t.agent, TeamID: t.team, Person: t.maker}); err == nil {
		g.busy = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return gate{}, fmt.Errorf("check the %s's agent in its chat: %w", t.noun, err)
	}
	return g, nil
}

// chatOrOpen is the open conversation of the chat a trigger answers in,
// where its runs start, so a person's reply to what it posts is in the
// conversation that posted it: found by its own conversation's channel and
// ref, or opened as a message there would open it. A direct conversation or
// a chat is opened when none is; a channel's top level only joins one
// already there (a Telegram or WhatsApp group's), as on Slack each post
// starts a thread of its own and the top level has no conversation. false is
// its own, on the dashboard or a Slack channel's top level. The targets that
// join a chat are trigger_chat's too (migration 20270101090200): change the
// two together.
//
// The open is the gate's one wait: ON CONFLICT waits for a message's
// EnsureSession opening the same chat at that moment, which holds no
// trigger's row, so it ends. One opened and then found busy, or skipped, is
// kept: it is the chat's, as a message would have opened it.
func chatOrOpen(ctx context.Context, q *db.Queries, t trigger, own db.Session) (db.Session, bool, error) {
	chat, err := q.GetTriggerChat(ctx, db.GetTriggerChatParams{Own: own.ID, Target: t.target})
	if err == nil {
		return chat, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.Session{}, false, fmt.Errorf("find the chat the %s answers in: %w", t.noun, err)
	}
	if (t.target != TargetChat && t.target != TargetDirect && t.target != TargetDevice) || own.ChannelID == nil || own.ProviderRef == nil {
		return db.Session{}, false, nil
	}
	chat, err = q.OpenChat(ctx, db.OpenChatParams{
		TeamID: own.TeamID, ChannelID: *own.ChannelID, ProviderRef: *own.ProviderRef, Kind: own.Kind, UserID: own.UserID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Opened meanwhile by a message: that one is the chat's.
		chat, err = q.GetTriggerChat(ctx, db.GetTriggerChatParams{Own: own.ID, Target: t.target})
	}
	if err != nil {
		return db.Session{}, false, fmt.Errorf("open the chat the %s answers in: %w", t.noun, err)
	}
	return chat, true, nil
}

// tryHoldUser takes a key share on a user without waiting, for a path that
// already holds a trigger's row a bind may wait on. False is a user a bind
// holds, or one deleted.
func tryHoldUser(ctx context.Context, q *db.Queries, user uuid.UUID) (bool, error) {
	_, err := q.TryKeyShareUser(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// holdTaker holds the person taking a schedule or watcher over, before its
// rows are rewritten to name them (the order in store/members.go). The
// trigger's row is already held, so a bind holding them is not waited for:
// the take-over is refused, to be tried again. SKIP LOCKED finds no row for
// a deleted user either; that one is told so, as trying again cannot help.
func holdTaker(ctx context.Context, q *db.Queries, user uuid.UUID) error {
	held, err := tryHoldUser(ctx, q, user)
	if err != nil {
		return fmt.Errorf("hold the person taking over: %w", err)
	}
	if held {
		return nil
	}
	_, err = q.GetUser(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(Forbidden, "your account no longer exists; sign in again")
	}
	if err != nil {
		return fmt.Errorf("read the person taking over: %w", err)
	}
	return refuse(Conflict, "your account is being changed right now; try again in a moment")
}
