package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type Messages interface {
	InsertMessage(ctx context.Context, arg db.InsertMessageParams) (uuid.UUID, error)
	Choices
}

type Sessions interface {
	EnsureSession(ctx context.Context, arg db.EnsureSessionParams) (db.Session, error)
	// SeeSessionBot records that a message of the conversation came in
	// through a bot: the bot is in the chat, so it can be handed work there.
	SeeSessionBot(ctx context.Context, arg db.SeeSessionBotParams) error
}

type AttachmentRows interface {
	CreateAttachment(ctx context.Context, arg db.CreateAttachmentParams) (db.Attachment, error)
}

// Teams is what a delivery needs of the channel's team: that it is still
// live, held until the message is written, and somewhere to record the
// objects fetched for a team that is not.
type Teams interface {
	LockLiveTeam(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	ReserveObjects(ctx context.Context, arg db.ReserveObjectsParams) error
}

// Runs is what answering a message needs: whether its sender may, the run
// already answering the conversation, and starting one.
type Runs interface {
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
	ActiveSessionRun(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, error)
	AgentRunsAtWork(ctx context.Context, arg db.AgentRunsAtWorkParams) ([]uuid.UUID, error)
	ActiveAgentRun(ctx context.Context, arg db.ActiveAgentRunParams) (uuid.UUID, error)
	SteerTree(ctx context.Context, arg db.SteerTreeParams) (string, error)
	CreateChannelRun(ctx context.Context, arg db.CreateChannelRunParams) (db.Run, error)
	ShowComputer(ctx context.Context, arg db.ShowComputerParams) error
	RunComputer(ctx context.Context, id uuid.UUID) (*uuid.UUID, error)
	BuilderCanRun(ctx context.Context, teamID uuid.UUID) (bool, error)
	MarkMessageAsks(ctx context.Context, arg db.MarkMessageAsksParams) error
	// MessageSpeaker is who wrote a stored message, as a run is told it.
	MessageSpeaker(ctx context.Context, messageID uuid.UUID) (db.MessageSpeakerRow, error)
	GetStoredMessage(ctx context.Context, arg db.GetStoredMessageParams) (db.GetStoredMessageRow, error)
	MessageAsksAnswerer(ctx context.Context, arg db.MessageAsksAnswererParams) (bool, error)
	MarkMessageAnswer(ctx context.Context, id uuid.UUID) error
	RecordTaken(ctx context.Context, arg db.RecordTakenParams) error
	ConsumeMessages(ctx context.Context, arg db.ConsumeMessagesParams) (int64, error)
	ActiveSessionChain(ctx context.Context, arg db.ActiveSessionChainParams) (db.Chain, error)
	ChainLastRun(ctx context.Context, chainID uuid.UUID) (uuid.UUID, error)
	AtWorkWhenSaid(ctx context.Context, arg db.AtWorkWhenSaidParams) (*uuid.UUID, error)
	// These keep what came of a yes that the brain took itself (keepTaken).
	CreateTakenRun(ctx context.Context, arg db.CreateTakenRunParams) (string, error)
	AppendBrainRunEvent(ctx context.Context, arg db.AppendBrainRunEventParams) (int32, error)
	InsertPost(ctx context.Context, arg db.InsertPostParams) (int64, error)
	Superseding
	Approvals
	Questions
}

// Holds is what a delivery takes before any row that names its sender, in
// the order every path takes them (store/members.go): the channel, then
// (after its team) the sender's user. A bind moving the sender holds the
// user while it rewrites their conversation; a delivery that held that
// conversation first and then wanted the user would wait for the bind as the
// bind waits for it.
type Holds interface {
	ShareChannel(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
	KeyShareUser(ctx context.Context, id uuid.UUID) (uuid.UUID, error)
}

type Queries interface {
	Holds
	Sessions
	Messages
	AttachmentRows
	Teams
	Runs
}

// Enqueuer hands a run to the workers. A run it fails to hand over is still
// queued in Postgres, and the sweep starts it within a minute.
type Enqueuer interface {
	Enqueue(ctx context.Context, runID uuid.UUID) error
	// Resume hands over a run that waited, as its next attempt.
	Resume(ctx context.Context, runID uuid.UUID, attempt int32) error
}

// ErrTeamDeleted is a delivery refused because the channel's team was
// deleted after the channel was read. The handler answers it as it answers a
// deleted channel.
var ErrTeamDeleted = errors.New("the channel's team is deleted")

// ErrSenderGone is a delivery whose user was deleted after its sender was
// resolved: a bind moved the sender's last binding to someone else. Nothing
// is written; resolving the sender again finds who they speak as now, so a
// channel's message is worth trying again.
var ErrSenderGone = errors.New("the sender's user is gone; resolve the sender again")

type InboxStore interface {
	InTx(ctx context.Context, fn func(Queries) error) error
}

type Inbox struct {
	store  InboxStore
	runs   Enqueuer
	logger *slog.Logger
	// notices sends a notice queued about a message now; nil leaves it to
	// the reply sweep, a minute at most.
	notices func(ctx context.Context, messageID uuid.UUID) error
	// chains stops a chain a person's "stop" names; nil leaves it running.
	chains ChainStopper
	// yeses takes a plain yes to a schedule or a watcher; nil leaves it to the agent.
	yeses Yeses
}

// savedWithin is how long what a yes left to do may take, as its delivery waits for it.
const savedWithin = 10 * time.Second

// Yeses takes a plain yes to what a bot proposed on a schedule or a watcher as its message
// is stored, and in that transaction (triggers.TakeMessage).
type Yeses interface {
	TakeYes(ctx context.Context, q Queries, y Yes) (Taken, error)
}

// Yes is a message that is a yes with a code, and nothing else.
type Yes struct {
	Team, User, Session, Message uuid.UUID
	// Bot is the one that it was said to, nil on a channel that has none.
	Bot  *uuid.UUID
	Code string
}

// Taken is what came of a yes: the run that asked for it, uuid.Nil where nothing waits on
// its code there, what the chat is told, and the runs that it began. Saved, where there is
// one, does what is left to do once all of it is saved, and never where it is not.
type Taken struct {
	Run   uuid.UUID
	Says  string
	Begun []uuid.UUID
	Saved func(ctx context.Context)
}

// TakingYeses has a plain yes taken through y as it comes, whatever is at work.
func (i *Inbox) TakingYeses(y Yeses) *Inbox {
	i.yeses = y
	return i
}

// ChainStopper stops a chain and cancels its runs at work, telling the chat
// who stopped it (store.StopChainRuns).
type ChainStopper interface {
	StopChainRuns(ctx context.Context, id uuid.UUID, by *uuid.UUID, who string) (db.ChainStop, error)
}

// StoppingChains has a person's "stop" in a chat stop the chain at work
// there, through c.
func (i *Inbox) StoppingChains(c ChainStopper) *Inbox {
	i.chains = c
	return i
}

func NewInbox(s InboxStore, runs Enqueuer, logger *slog.Logger) *Inbox {
	return &Inbox{store: s, runs: runs, logger: logger}
}

// KickingNotices has each notice the inbox queues sent at once, rather than
// at the next reply sweep.
func (i *Inbox) KickingNotices(kick func(ctx context.Context, messageID uuid.UUID) error) *Inbox {
	i.notices = kick
	return i
}

// Delivered is what became of one message: the conversation it is in, and
// the run it started or was sent to, whose question it may be the answer to
// (Answers), or why it got no answer. Message is
// uuid.Nil when nothing was stored: a message already stored under the same
// ExternalID, dropped as the retry it is, or an answer or a choice refused
// before it was stored (Unanswered says why). Only a channel's message
// carries an answer; the dashboard's may carry a choice.
type Delivered struct {
	Session    uuid.UUID
	Message    uuid.UUID
	Run        uuid.UUID
	Steered    uuid.UUID
	Answers    bool
	Unanswered string
}

// DeliverOne writes one message as Deliver does, and says what became of it,
// for a caller whose chat is read live: the dashboard, or the team's app.
func (i *Inbox) DeliverOne(ctx context.Context, ch Channel, m Delivery) (Delivered, error) {
	var out outcome
	var d Delivered
	refused := false
	if err := i.inTx(ctx, m, func(q Queries) error {
		refused = false
		live, err := holdForDelivery(ctx, q, ch, m.UserID)
		if err != nil {
			return err
		}
		if !live {
			refused = true
			return tombstone(ctx, q, ch.TeamID, []Delivery{m})
		}
		from := via{name: "dashboard", live: true, yeses: i.yeses}
		if m.Device != nil { // the team's app: a channel whose chats are read live
			from.name = "channel"
		}
		d, out, err = deliverOne(ctx, q, ch, m, from)
		return err
	}); err != nil {
		return Delivered{}, err
	}
	if refused {
		return Delivered{}, ErrTeamDeleted
	}
	i.follow(ctx, ch, m, out)
	return d, nil
}

// Deliver writes each message in a transaction of its own, which starts by
// holding the channel, locking its team and holding the sender's user. A
// team deleted since the channel was read refuses the message and every one
// after it, and the objects already fetched for them are tombstoned in that
// same transaction: their bytes are in the bucket, and no row will ever name
// them. A sender whose user is gone is ErrSenderGone, and the rest wait for
// the retry that resolves them again.
func (i *Inbox) Deliver(ctx context.Context, ch Channel, msgs []Delivery) error {
	for n, m := range msgs {
		refused := false
		var out outcome
		if err := i.inTx(ctx, m, func(q Queries) error {
			refused = false
			live, err := holdForDelivery(ctx, q, ch, m.UserID)
			if err != nil {
				return err
			}
			if !live {
				refused = true
				return tombstone(ctx, q, ch.TeamID, msgs[n:])
			}
			_, out, err = deliverOne(ctx, q, ch, m, i.viaChannel())
			return err
		}); err != nil {
			return err
		}
		if refused {
			return ErrTeamDeleted
		}
		i.follow(ctx, ch, m, out)
	}
	return nil
}

// inTx delivers m in a transaction. A tap that raced another to answer the
// same surface, and lost, fails on messages_one_choice_per_surface and rolls
// back; delivered again, once, the winner is committed and it is told what
// was chosen, rather than the platform being told to retry.
func (i *Inbox) inTx(ctx context.Context, m Delivery, fn func(Queries) error) error {
	err := i.store.InTx(ctx, fn)
	if lostTap(m, err) {
		err = i.store.InTx(ctx, fn)
	}
	return err
}

// lostTap is whether err is a tap losing the race for its surface.
func lostTap(m Delivery, err error) bool {
	var pg *pgconn.PgError
	return m.Choice != nil && errors.As(err, &pg) &&
		pg.Code == "23505" && pg.ConstraintName == "messages_one_choice_per_surface"
}

// follow acts on what a stored message started, once it is committed: a run
// goes to the workers, a run it queued again goes back to them, and a message
// that asked and got no answer says why.
// Handing a run over before its row commits would let a worker claim a run it
// cannot find.
func (i *Inbox) follow(ctx context.Context, ch Channel, m Delivery, out outcome) {
	if out.notice != uuid.Nil && i.notices != nil {
		if err := i.notices(ctx, out.notice); err != nil {
			i.logger.WarnContext(ctx, "notice not kicked; the sweep will send it", "message", out.notice, "err", err)
		}
	}
	if out.stopChain != nil && i.chains != nil {
		by := out.stopBy
		// After the message commits: the stop holds the stopper and the
		// conversation, which the delivery held. A stop tells the chat in
		// its own line, a part-way one too (a run it could not ask), which
		// a stop sent again finishes. A chain found idle meanwhile (its last
		// run ended between the message and the stop) had nothing to stop,
		// and is told nothing. A stop that failed before its line, or whose
		// line failed, is logged as an error: part-way, a stop sent again
		// finishes it; only its line failing, the chain is stopped and the
		// chat was not told, which a stop sent again cannot tell it.
		switch _, err := i.chains.StopChainRuns(ctx, *out.stopChain, &by, out.stopWho); {
		case err == nil, errors.Is(err, db.ErrChainIdle):
			// Stopped and told; or nothing to stop, nothing to say.
		case errors.Is(err, db.ErrStopPartWay):
			// Untold too, maybe: the stop sent again writes the line.
			i.logger.ErrorContext(ctx, "chain stop incomplete; a stop sent again finishes it", "chain", *out.stopChain, "err", err)
		case errors.Is(err, db.ErrStopUntold):
			i.logger.ErrorContext(ctx, "chain stopped, chat not told", "chain", *out.stopChain, "err", err)
		default:
			i.logger.ErrorContext(ctx, "chain not stopped; a stop sent again tries again", "chain", *out.stopChain, "err", err)
		}
	}
	if out.saved != nil { // nobody does it later, so whoever sent the yes may be gone
		ctx, done := context.WithTimeout(context.WithoutCancel(ctx), savedWithin)
		out.saved(ctx)
		done()
	}
	for _, run := range out.begun {
		if err := i.runs.Enqueue(ctx, run); err != nil {
			i.logger.WarnContext(ctx, "run that a yes began not enqueued; the sweep will start it", "run", run, "err", err)
		}
	}
	for _, run := range out.woken {
		if err := i.runs.Resume(ctx, run.ID, run.Attempt); err != nil {
			i.logger.WarnContext(ctx, "run told to stop not resumed; the sweep will start it", "run", run.ID, "err", err)
		}
	}
	switch {
	case out.run != uuid.Nil:
		if err := i.runs.Enqueue(ctx, out.run); err != nil {
			i.logger.WarnContext(ctx, "run not enqueued; the sweep will start it",
				"run", out.run, "err", err)
		}
	case out.resumed != nil:
		if err := i.runs.Resume(ctx, out.resumed.ID, out.resumed.Attempt); err != nil {
			i.logger.WarnContext(ctx, "run not resumed; the sweep will start it",
				"run", out.resumed.ID, "err", err)
		}
	case out.unanswered != "":
		i.logger.InfoContext(ctx, "message not answered",
			"channel", ch.ID, "message", m.ExternalID, "why", out.unanswered)
	}
}

// holdForDelivery takes what a delivery holds before it writes, in the order
// of store/members.go: the channel, its team (false when the team is
// deleted), and the sender's user (ErrSenderGone when they were deleted since
// they were resolved).
func holdForDelivery(ctx context.Context, q Queries, ch Channel, userID uuid.UUID) (bool, error) {
	if _, err := q.ShareChannel(ctx, ch.ID); err != nil {
		return false, fmt.Errorf("hold channel %s: %w", ch.ID, err)
	}
	if _, err := q.LockLiveTeam(ctx, ch.TeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("lock team %s: %w", ch.TeamID, err)
	}
	if _, err := q.KeyShareUser(ctx, userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrSenderGone
		}
		return false, fmt.Errorf("hold user %s: %w", userID, err)
	}
	return true, nil
}

func tombstone(ctx context.Context, q Queries, teamID uuid.UUID, msgs []Delivery) error {
	var keys []string
	for _, m := range msgs {
		for _, f := range m.Files {
			keys = append(keys, f.ObjectKey)
		}
	}
	if len(keys) == 0 {
		return nil
	}

	// No hold: nothing is about to name these keys, so the reaper may take
	// them on its next sweep.
	if err := q.ReserveObjects(ctx, db.ReserveObjectsParams{
		ObjectKeys: keys, TeamID: teamID, HoldSeconds: 0,
	}); err != nil {
		return fmt.Errorf("tombstone %d objects: %w", len(keys), err)
	}
	return nil
}

// via is where a message came in, as a request it answers or gives up
// records it, and whether its chat is read there as it is written, so that
// nothing is posted to it.
type via struct {
	name string
	live bool
	// yeses takes a plain yes there, nil for nobody.
	yeses Yeses
}

// viaChannel is a platform, where an answer is posted.
func (i *Inbox) viaChannel() via { return via{name: "channel", yeses: i.yeses} }

func deliverOne(ctx context.Context, q Queries, ch Channel, m Delivery, from via) (Delivered, outcome, error) {
	session, err := q.EnsureSession(ctx, db.EnsureSessionParams{
		TeamID:      ch.TeamID,
		ChannelID:   ch.ID,
		ProviderRef: m.Session.Ref,
		Kind:        string(m.Session.Kind),
		UserID:      participant(m),
		Builder:     m.Session.Builder,
		AgentID:     m.Session.Agent,
	})
	if err != nil {
		return Delivered{}, outcome{}, fmt.Errorf("resolve session %q: %w", m.Session.Ref, err)
	}
	d := Delivered{Session: session.ID}
	// Every delivery, a repeat too: the second bot in a thread is seen by
	// the copy it was sent.
	if ch.BotID != nil {
		if err := q.SeeSessionBot(ctx, db.SeeSessionBotParams{SessionID: session.ID, BotID: *ch.BotID}); err != nil {
			return Delivered{}, outcome{}, fmt.Errorf("note bot %s in session %s: %w", *ch.BotID, session.ID, err)
		}
	}

	// An answer given with a control is matched before it is stored: one
	// naming nothing it may act on (a poll vote changed after it decided) is
	// refused here, so it never reaches the conversation, the next run's
	// input or the session's reads. One that acts is kept as the record of
	// the action, marked so those reads leave it out too.
	var t tap
	if m.Answer != nil {
		if t, err = matchTap(ctx, q, ch.TeamID, session, m); err != nil {
			return Delivered{}, outcome{}, err
		}
		if !t.acts() {
			out := outcome{unanswered: "an answer to a request that is no longer waiting"}
			d.Unanswered = out.unanswered
			return d, out, nil
		}
	}

	// A tap on a surface becomes the words of what was chosen, as if typed,
	// or is refused before it is stored (acceptChoice), so the surface stays
	// open for someone whose tap can be answered.
	var p picked
	if m.Choice != nil {
		var why string
		if p, why, err = acceptChoice(ctx, q, ch, session, m, from.live); err != nil {
			return Delivered{}, outcome{}, err
		}
		if why != "" {
			d.Unanswered = why
			return d, outcome{unanswered: why}, nil
		}
		m.Text = p.text
	}

	var sentAt *time.Time
	if !m.SentAt.IsZero() {
		at := m.SentAt
		sentAt = &at
	}

	messageID, err := q.InsertMessage(ctx, db.InsertMessageParams{
		ChannelID:  ch.ID,
		SessionID:  session.ID,
		UserID:     m.UserID,
		ExternalID: m.ExternalID,
		Text:       m.Text,
		SentAt:     sentAt,
		SenderName: names.CleanName(m.Author.DisplayName),
		// A later tap on an answered surface is kept as the record of it,
		// out of the conversation's reads, as a spent approval tap is.
		Answer:   m.Answer != nil || p.taken != "",
		Mentions: mention.Encode(kept(m)),
		Choice:   choiceRecord(m, p),
		DeviceID: m.Device,
		Unasked:  m.Unasked,
		Notice:   m.Notice,
	})
	c := chat{q: q, ch: ch, s: session, m: m}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Stored already: a repeat, answered only when claimRepeat says so,
		// as the stored message. Its files were kept on the first delivery.
		if messageID, d.Unanswered, err = claimRepeat(ctx, c); err != nil || messageID == uuid.Nil {
			return d, outcome{}, err
		}
	case err != nil:
		return Delivered{}, outcome{}, fmt.Errorf("store message %q: %w", m.ExternalID, err)
	default:
		if err := keepFiles(ctx, q, ch.TeamID, session.ID, m, messageID); err != nil {
			return Delivered{}, outcome{}, err
		}
	}

	d.Message = messageID
	c.message = messageID
	if p.taken != "" {
		// A tap in a chat read live is told by what it answers and by the
		// stream, which shows the surface settled; nothing is posted there.
		var out outcome
		if !from.live {
			if out, err = settle(ctx, c, p); err != nil {
				return Delivered{}, outcome{}, err
			}
		}
		d.Unanswered = "a choice on a surface already answered"
		out.unanswered = d.Unanswered
		return d, out, nil
	}
	out, err := answer(ctx, q, ch, session, m, t, messageID, from)
	if err != nil {
		return Delivered{}, outcome{}, err
	}
	if m.Choice != nil {
		told, err := settle(ctx, c, p)
		if err != nil {
			return Delivered{}, outcome{}, err
		}
		out.notice = told.notice
	}
	d.Run, d.Steered, d.Answers, d.Unanswered = out.run, out.steered, out.answers, out.unanswered
	if out.over != uuid.Nil {
		d.Run = out.over
	}
	return d, out, nil
}

// keepFiles stores the files of a message the delivery stored.
func keepFiles(ctx context.Context, q Queries, teamID, sessionID uuid.UUID, m Delivery, messageID uuid.UUID) error {
	for _, f := range m.Files {
		if _, err := q.CreateAttachment(ctx, db.CreateAttachmentParams{
			MessageID:  &messageID,
			SessionID:  sessionID,
			ObjectKey:  f.ObjectKey,
			TeamID:     teamID,
			KeyVersion: 1,
			MediaType:  f.MediaType,
			SizeBytes:  f.SizeBytes,
			Filename:   f.Filename,
		}); err != nil {
			return fmt.Errorf("store attachment %q of %q: %w",
				f.ObjectKey, m.ExternalID, err)
		}
	}
	return nil
}

// choiceRecord is messages.choice for the first tap on a surface, which the
// one-per-surface index keeps first; nil for any other message.
func choiceRecord(m Delivery, p picked) []byte {
	if m.Choice == nil || p.taken != "" {
		return nil
	}
	return p.record
}

func participant(m Delivery) *uuid.UUID {
	if m.Session.Kind != SessionDirect {
		return nil
	}
	return &m.UserID
}

// claimRepeat is the stored message a delivery repeats, to be answered, or
// uuid.Nil where it is not, with why where that is worth telling; claiming one
// tombstones the files fetched again with it, kept already on the first
// delivery, as no row will name them. It claims only a bot's delivery of a
// plain message, in the same chat, while whoever answers it here (answererOf:
// the builder, the conversation's agent, else the bot's) is not asked of it
// yet. A retry, an answer or a tap (one bot's own control), a message no one
// here answers, and what its answerer was asked already, are not answered, and
// their files are left to the hold that reserved them. A retry whose first
// delivery asked no one (it addressed no one, or could not run) goes on, and is
// decided again as the first was, asking no one again; so does a "stop" that
// did not get through (stopAgain). One said aloud goes on only for what was at
// work when it was said: it asked no one where there was nothing to stop, and
// would stop now what began since.
func claimRepeat(ctx context.Context, c chat) (message uuid.UUID, why string, err error) {
	q, ch, s, m := c.q, c.ch, c.s, c.m
	a := answererOf(ch, s)
	if ch.BotID == nil || m.Answer != nil || m.Choice != nil || a.nobody() {
		return uuid.Nil, "", nil
	}
	stored, err := q.GetStoredMessage(ctx, db.GetStoredMessageParams{ChannelID: ch.ID, ExternalID: m.ExternalID})
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("read the stored message %q: %w", m.ExternalID, err)
	}
	if stored.Answer || stored.Chose || stored.SessionID != s.ID {
		return uuid.Nil, "", nil
	}
	asked, err := q.MessageAsksAnswerer(ctx, db.MessageAsksAnswererParams{
		MessageID: stored.ID, SessionID: s.ID, AgentID: a.agent, Builder: a.builder,
	})
	if err != nil {
		return uuid.Nil, "", fmt.Errorf("whom message %s asks: %w", stored.ID, err)
	}
	switch {
	case asked:
		if again, err := stopAgain(ctx, c, stored.ID); err != nil || !again {
			return uuid.Nil, "", err
		}
	case len(m.Called) > 0 && saysStop(ch, m):
		switch _, err := atWorkWhenSaid(ctx, c, stored.ID); {
		case errors.Is(err, pgx.ErrNoRows):
			return uuid.Nil, nothingToStop, nil
		case err != nil:
			return uuid.Nil, "", err
		}
	}
	if err := tombstone(ctx, q, ch.TeamID, []Delivery{m}); err != nil {
		return uuid.Nil, "", err
	}
	return stored.ID, "", nil
}

// stopAgain is whether a repeat is a "stop" whose chain, the one it was taken
// for, is at work all the same. It is noted as taken before the chain is asked
// to stop (follow), so a brain that ends between the two leaves it to the
// platform, or the app, that sends it again.
func stopAgain(ctx context.Context, c chat, message uuid.UUID) (bool, error) {
	if !saysStop(c.ch, c.m) {
		return false, nil
	}
	_, err := chainAtWork(ctx, c, &message)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
