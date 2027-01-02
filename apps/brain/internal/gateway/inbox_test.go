package gateway

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// inboxStore is the two tables as the Inbox sees them, including the two
// behaviours it depends on and cannot check: the unique index on
// (channel_id, external_id) absorbing a replay, and EnsureSession returning
// the session that already exists for a ref.
type inboxStore struct {
	// windows is each window kept for a run, with windowErr in place of keeping it.
	windows   []db.ShowComputerParams
	windowErr error
	// asking is what the active run waits for people to approve; requeued is
	// what queuing it again returns once nothing is left pending, nil for a
	// run that is not waiting.
	asking   []db.Approval
	requeued *db.RequeueAnsweredRow
	// prompts is each prompt as stored, by promptKey: where it was posted,
	// its run and a request it asked. promptAsks counts the lookups.
	prompts    map[db.GetApprovalPromptParams]db.GetApprovalPromptRow
	promptAsks int
	// roomWaits is how many waits for sandbox room the active run's tree
	// has open; roomEnded, each EndTreeRoomWaits asked.
	roomWaits  int64
	roomEnded  []db.EndTreeRoomWaitsParams
	superseded []db.SupersedeApprovalsParams
	decided    []uuid.UUID
	// requests is every request by id, as DecideApproval decides one still
	// pending and ListApprovalsByIDs reads them, within a team.
	requests map[uuid.UUID]db.Approval

	// Questions waiting: one in the message's own conversation, and one an
	// automation of its sender's asks in the same chat. answered is each
	// answer written, and answeredEvents each event; questionGone answers
	// none, as a question ended since it was read.
	sessionQuestion    *db.Question
	sessionAsked       []db.PendingSessionQuestionParams
	openQuestion       *db.Question
	asksOthers         map[uuid.UUID]bool // the runs at work that ask somebody else
	stopped            []uuid.UUID        // of those, the ones a stop ended
	automationQuestion *db.Question
	automationAsked    []db.PendingAutomationQuestionParams
	answered           []db.AnswerQuestionParams
	answeredEvents     []uuid.UUID
	questionGone       bool
	lockedRuns         []uuid.UUID

	// shown is each surface a run showed, by "<run>:<seq>/<session>";
	// notices, each notice queued.
	shown map[string]db.GetShownReplyRow

	// agentActive is the run at work for an agent in a conversation, beside
	// the conversation's own in active; agentAsked, each lookup.
	agentActive  map[agentRun]uuid.UUID
	agentAsked   []db.ActiveAgentRunParams
	allAtWork    []uuid.UUID
	allAtWorkErr error
	outside      []*uuid.UUID       // the chain that each look at all of it left out
	parked       map[uuid.UUID]bool // for delegates, until woken
	// steeredBy is who wrote each steer.
	steeredBy []*uuid.UUID
	// named are runs in active of another agent than the one asked for,
	// which ActiveAgentRun passes over.
	named map[uuid.UUID]bool
	// events are the surfaces runs showed by their ui event alone, as a
	// conversation read on its stream has them: ref/session to spec.
	events  map[string][]byte
	notices []db.InsertNoticeParams
	// pending is the requests waiting in every conversation.
	pending []db.Approval
	// over are the runs that stand for a yes the brain took, with their events and posts.
	over     []db.CreateTakenRunParams
	overSaid []db.AppendBrainRunEventParams
	overPost []db.InsertPostParams
	noPosts  bool // the event of a post is not there
	// rival is a tap on the same surface that another transaction commits
	// while this one runs: the next choice inserted loses to it, and it is
	// there once that transaction rolls back.
	rival     *db.InsertMessageParams
	committed []db.InsertMessageParams
	// rivals is how many choice inserts in a row lose the race outright.
	rivals int

	stored map[string]db.InsertMessageParams
	ids    map[string]uuid.UUID
	// agents is the team's agents' names.
	agents   []string
	sessions map[string]db.Session

	attachments   []db.CreateAttachmentParams
	attachmentErr error

	err        error
	sessionErr error

	// The team is live for the first liveFor locks and deleted after; zero
	// means live for good. lockErr is a lock that failed outright.
	liveFor  int
	deleted  bool
	lockErr  error
	locks    []uuid.UUID
	reserved []db.ReserveObjectsParams

	calls        []db.InsertMessageParams
	sessionCalls []db.EnsureSessionParams

	// userGone is the sender's user deleted since they were resolved; trail
	// is each hold and the session, in the order a delivery took them.
	userGone bool
	trail    []string

	// atWork is that whoever a stop is to was at work when it was said, and
	// theirs the chain they were in; whenSaid, each time it is asked.
	atWork      bool
	theirs      *uuid.UUID
	whenSaid    []db.AtWorkWhenSaidParams
	whenSaidErr error

	// Runs, as answering a message sees them. active is the channel run
	// answering each session; steers are what was added to a run; created is
	// every run started. mayNot makes the sender unable to start one, and
	// noModel the team's builder; runErr fails starting it.
	active map[uuid.UUID]uuid.UUID
	// working is the run of each root's tree at work, when not the root.
	working map[uuid.UUID]uuid.UUID
	steers  map[uuid.UUID][]string
	passing []bool // of each steer, whether it is for a run at work alone
	// asked is every message marked as asking; consumed every run taking
	// messages, as the store was asked.
	asked    []uuid.UUID
	consumed []db.ConsumeMessagesParams
	// runBot is the bot each run started through; askedBots the bots whose
	// agents each message asks.
	runBot    map[uuid.UUID]uuid.UUID
	askedBots map[uuid.UUID]map[uuid.UUID]bool
	taken     []db.RecordTakenParams
	// fromBefore are the messages asked before message_asks: no ask rows,
	// asking whoever answers them, as the query's legacy-asks branch says.
	fromBefore map[uuid.UUID]bool
	// botAgent is the agent each bot speaks for, as a test set it.
	botAgent map[uuid.UUID]uuid.UUID
	created  []db.CreateChannelRunParams
	mayNot   bool
	noModel  bool
	runErr   error
	inTx     bool
	seenBots []db.SeeSessionBotParams
	chains   map[uuid.UUID]db.Chain
	older    []uuid.UUID // chains at work beside the newest
	takenErr error       // of reading what a message was taken for
}

func newInboxStore() *inboxStore {
	return &inboxStore{
		stored:   map[string]db.InsertMessageParams{},
		named:    map[uuid.UUID]bool{},
		ids:      map[string]uuid.UUID{},
		sessions: map[string]db.Session{},
		active:   map[uuid.UUID]uuid.UUID{},
		steers:   map[uuid.UUID][]string{},
	}
}

// InTx models the one thing Deliver relies on: nothing the function wrote
// survives if it returns an error. A fake that just called fn would make every
// partial-write test pass while the real store rolled back and the fake did
// not.
func (f *inboxStore) InTx(_ context.Context, fn func(Queries) error) error {
	stored := maps.Clone(f.stored)
	ids := maps.Clone(f.ids)
	sessions := maps.Clone(f.sessions)
	attachments := slices.Clone(f.attachments)
	reserved := slices.Clone(f.reserved)
	active := maps.Clone(f.active)
	steers := maps.Clone(f.steers)
	created := slices.Clone(f.created)

	f.inTx = true
	defer func() { f.inTx = false }()
	if err := fn(f); err != nil {
		f.stored, f.ids, f.sessions, f.attachments = stored, ids, sessions, attachments
		for _, m := range f.committed {
			f.stored[m.ChannelID.String()+"/"+m.ExternalID] = m
		}
		f.reserved = reserved
		f.active, f.steers, f.created = active, steers, created
		return err
	}
	return nil
}

func (f *inboxStore) MemberMay(context.Context, db.MemberMayParams) (bool, error) {
	return !f.mayNot, nil
}

func (f *inboxStore) ActiveSessionRun(_ context.Context, sessionID uuid.UUID) (uuid.UUID, error) {
	if id, ok := f.active[sessionID]; ok {
		return id, nil
	}
	return uuid.Nil, pgx.ErrNoRows
}

// agentRun is a conversation and an agent in it; uuid.Nil is the hub.
type agentRun struct{ session, agent uuid.UUID }

// ActiveAgentRun is the run at work for one agent: one set in agentActive,
// else the conversation's in active unless named marks it another agent's.
// Each lookup is kept in agentAsked.
func (f *inboxStore) ActiveAgentRun(_ context.Context, arg db.ActiveAgentRunParams) (uuid.UUID, error) {
	f.agentAsked = append(f.agentAsked, arg)
	agent := uuid.Nil
	if arg.AgentID != nil {
		agent = *arg.AgentID
	}
	if id, ok := f.agentActive[agentRun{arg.SessionID, agent}]; ok {
		return id, nil
	}
	if id, ok := f.active[arg.SessionID]; ok && !f.named[id] {
		return id, nil
	}
	return uuid.Nil, pgx.ErrNoRows
}

// AgentRunsAtWork is what allAtWork says, whoever it is for.
func (f *inboxStore) AgentRunsAtWork(_ context.Context, arg db.AgentRunsAtWorkParams) ([]uuid.UUID, error) {
	f.outside = append(f.outside, arg.Chain)
	return slices.Clone(f.allAtWork), f.allAtWorkErr
}

// SteerTree steers the run of the root's tree at work, as the query does:
// the one in working, else the root.
func (f *inboxStore) SteerTree(_ context.Context, arg db.SteerTreeParams) (string, error) {
	run := arg.RootID
	if id, ok := f.working[arg.RootID]; ok {
		run = id
	}
	f.steers[run] = append(slices.Clone(f.steers[run]), arg.Text)
	f.passing = append(f.passing, arg.Passing)
	f.steeredBy = append(f.steeredBy, arg.Person)
	return run.String(), nil
}

func (f *inboxStore) EndTreeRoomWaits(_ context.Context, arg db.EndTreeRoomWaitsParams) (int64, error) {
	f.roomEnded = append(f.roomEnded, arg)
	n := f.roomWaits
	f.roomWaits = 0
	return n, nil
}

func (f *inboxStore) SupersedeApprovals(_ context.Context, arg db.SupersedeApprovalsParams) ([]db.Approval, error) {
	f.superseded = append(f.superseded, arg)
	var ended, left []db.Approval
	for _, a := range f.asking {
		if a.RootRunID == arg.RootRunID && a.RequestedFor != nil && *a.RequestedFor == arg.UserID {
			ended = append(ended, a)
		} else {
			left = append(left, a)
		}
	}
	f.asking = left
	return ended, nil
}

func (f *inboxStore) AppendDecidedEvents(_ context.Context, ids []uuid.UUID) error {
	f.decided = append(f.decided, ids...)
	return nil
}

func (f *inboxStore) PendingSessionQuestion(_ context.Context, arg db.PendingSessionQuestionParams) (db.Question, error) {
	f.sessionAsked = append(f.sessionAsked, arg)
	// As the query: only a question of the root it is asked about, or with
	// none, of the agent's work open to the writer (openQuestion).
	if arg.RootRunID == nil && f.openQuestion != nil && arg.AgentID != nil && !arg.TheirsOnly {
		return *f.openQuestion, nil
	}
	if f.sessionQuestion == nil || arg.RootRunID == nil || f.sessionQuestion.RootRunID != *arg.RootRunID {
		return db.Question{}, pgx.ErrNoRows
	}
	return *f.sessionQuestion, nil
}

func (f *inboxStore) StopTreeQuestions(_ context.Context, arg db.StopTreeQuestionsParams) ([]uuid.UUID, error) {
	if !f.asksOthers[arg.RootRunID] {
		return nil, nil
	}
	f.stopped = append(f.stopped, arg.RootRunID)
	return []uuid.UUID{uuid.New()}, nil
}

func (f *inboxStore) PendingAutomationQuestion(_ context.Context, arg db.PendingAutomationQuestionParams) (db.Question, error) {
	f.automationAsked = append(f.automationAsked, arg)
	if f.automationQuestion == nil {
		return db.Question{}, pgx.ErrNoRows
	}
	return *f.automationQuestion, nil
}

func (f *inboxStore) AnswerQuestion(_ context.Context, arg db.AnswerQuestionParams) (db.Question, error) {
	if f.questionGone {
		return db.Question{}, pgx.ErrNoRows
	}
	f.answered = append(f.answered, arg)
	var q db.Question
	for _, w := range []*db.Question{f.sessionQuestion, f.automationQuestion, f.openQuestion} {
		if w != nil && w.ID == arg.ID {
			q = *w
		}
	}
	q.Status, q.Answer = "answered", &arg.Answer
	return q, nil
}

func (f *inboxStore) AppendAnsweredEvent(_ context.Context, id uuid.UUID) error {
	f.answeredEvents = append(f.answeredEvents, id)
	return nil
}

func (f *inboxStore) LockRunSession(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	f.lockedRuns = append(f.lockedRuns, id)
	return uuid.New(), nil
}

func (f *inboxStore) RequeueAnswered(context.Context, uuid.UUID) (db.RequeueAnsweredRow, error) {
	if f.requeued == nil || len(f.asking) > 0 {
		return db.RequeueAnsweredRow{}, pgx.ErrNoRows
	}
	return *f.requeued, nil
}

// Parked for delegates only where parked says so; store tests cover the wake
// (TestAMessageWakesARunParkedForItsDelegates).
func (f *inboxStore) WakeParked(_ context.Context, run uuid.UUID) (db.WakeForReportRow, bool, error) {
	if !f.parked[run] {
		return db.WakeForReportRow{}, false, nil
	}
	return db.WakeForReportRow{ID: run, Attempt: 3}, true, nil
}

func (f *inboxStore) BuilderCanRun(context.Context, uuid.UUID) (bool, error) {
	return !f.noModel, nil
}

// RunComputer is the computer a run was given as it was made.
func (f *inboxStore) RunComputer(_ context.Context, id uuid.UUID) (*uuid.UUID, error) {
	for _, r := range f.created {
		if r.ID == id {
			return r.DeviceID, f.windowErr
		}
	}
	return nil, pgx.ErrNoRows
}

// ShowComputer keeps the window a run was shown with its words.
func (f *inboxStore) ShowComputer(_ context.Context, arg db.ShowComputerParams) error {
	if f.windowErr != nil {
		return f.windowErr
	}
	f.windows = append(f.windows, arg)
	return nil
}

func (f *inboxStore) CreateChannelRun(_ context.Context, arg db.CreateChannelRunParams) (db.Run, error) {
	if f.runErr != nil {
		return db.Run{}, f.runErr
	}
	f.created = append(f.created, arg)
	f.active[arg.SessionID] = arg.ID
	if arg.BotID != nil {
		if f.runBot == nil {
			f.runBot = map[uuid.UUID]uuid.UUID{}
		}
		f.runBot[arg.ID] = *arg.BotID
	}
	return db.Run{ID: arg.ID, SessionID: arg.SessionID, MessageID: arg.MessageID, Hub: true, ReplyToChannel: true}, nil
}

// MessageSpeaker is the name a message was stored with, and the team's agents.
func (f *inboxStore) MessageSpeaker(_ context.Context, id uuid.UUID) (db.MessageSpeakerRow, error) {
	for i, m := range f.stored {
		if f.ids[i] == id {
			return db.MessageSpeakerRow{Name: m.SenderName, Shared: true, Agents: f.agents}, nil
		}
	}
	return db.MessageSpeakerRow{}, pgx.ErrNoRows
}

// MarkMessageAsks records the message as asking the agent of the run's
// bot, as the store keys an ask by the run's transcript.
func (f *inboxStore) MarkMessageAsks(_ context.Context, arg db.MarkMessageAsksParams) error {
	f.asked = append(f.asked, arg.MessageID)
	if bot, ok := f.runBot[arg.RunID]; ok {
		if f.askedBots == nil {
			f.askedBots = map[uuid.UUID]map[uuid.UUID]bool{}
		}
		if f.askedBots[arg.MessageID] == nil {
			f.askedBots[arg.MessageID] = map[uuid.UUID]bool{}
		}
		f.askedBots[arg.MessageID][bot] = true
	}
	return nil
}

func (f *inboxStore) GetStoredMessage(_ context.Context, arg db.GetStoredMessageParams) (db.GetStoredMessageRow, error) {
	key := arg.ChannelID.String() + "/" + arg.ExternalID
	m, ok := f.stored[key]
	if !ok {
		return db.GetStoredMessageRow{}, pgx.ErrNoRows
	}
	return db.GetStoredMessageRow{ID: f.ids[key], SessionID: m.SessionID, Answer: m.Answer, Chose: m.Choice != nil}, nil
}

// MessageAsksAnswerer is whether the message asks the agent the delivery's
// answerer is, as MarkMessageAsks recorded it by the run's bot's agent.
func (f *inboxStore) MessageAsksAnswerer(_ context.Context, arg db.MessageAsksAnswererParams) (bool, error) {
	if f.fromBefore[arg.MessageID] && len(f.askedBots[arg.MessageID]) == 0 {
		return true, nil
	}
	if arg.AgentID == nil {
		return false, nil
	}
	for bot := range f.askedBots[arg.MessageID] {
		if f.botAgent[bot] == *arg.AgentID {
			return true, nil
		}
	}
	return false, nil
}

// MarkMessageAnswer is a typed answer marked: the fake answers no typed
// message, so it records nothing.
func (f *inboxStore) MarkMessageAnswer(context.Context, uuid.UUID) error { return nil }

// RecordTaken is a message taken by its answerer as MarkMessageAsks has it
// asked: a repeat finds it so.
func (f *inboxStore) RecordTaken(_ context.Context, arg db.RecordTakenParams) error {
	f.taken = append(f.taken, arg)
	for bot, agent := range f.botAgent {
		if arg.AgentID != nil && agent == *arg.AgentID {
			if f.askedBots == nil {
				f.askedBots = map[uuid.UUID]map[uuid.UUID]bool{}
			}
			if f.askedBots[arg.MessageID] == nil {
				f.askedBots[arg.MessageID] = map[uuid.UUID]bool{}
			}
			f.askedBots[arg.MessageID][bot] = true
		}
	}
	return nil
}

func (f *inboxStore) ChainLastRun(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	return id, nil // named as its chain, for a test to know it by
}

// AtWorkWhenSaid is set by a test: the SQL is tried in cmd/brain.
func (f *inboxStore) AtWorkWhenSaid(_ context.Context, arg db.AtWorkWhenSaidParams) (*uuid.UUID, error) {
	f.whenSaid = append(f.whenSaid, arg)
	switch {
	case f.whenSaidErr != nil:
		return nil, f.whenSaidErr
	case !f.atWork:
		return nil, pgx.ErrNoRows
	}
	return f.theirs, nil
}

func (f *inboxStore) ConsumeMessages(_ context.Context, arg db.ConsumeMessagesParams) (int64, error) {
	f.consumed = append(f.consumed, arg)
	return 1, nil
}

// enqueued records the runs handed to the workers, and whether any was handed
// over while the transaction that created it was still open.
type enqueued struct {
	store   *inboxStore
	runs    []uuid.UUID
	resumed []db.RequeueAnsweredRow
	early   bool
	err     error
}

func (e *enqueued) Resume(_ context.Context, id uuid.UUID, attempt int32) error {
	if e.store != nil && e.store.inTx {
		e.early = true
	}
	e.resumed = append(e.resumed, db.RequeueAnsweredRow{ID: id, Attempt: attempt})
	return e.err
}

func (e *enqueued) Enqueue(_ context.Context, id uuid.UUID) error {
	if e.store != nil && e.store.inTx {
		e.early = true
	}
	e.runs = append(e.runs, id)
	return e.err
}

func inboxFor(store *inboxStore) *Inbox {
	return NewInbox(store, &enqueued{store: store}, slog.New(slog.DiscardHandler))
}

func (f *inboxStore) ShareChannel(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	f.trail = append(f.trail, "channel")
	return uuid.Nil, nil
}

func (f *inboxStore) KeyShareUser(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	f.trail = append(f.trail, "user")
	if f.userGone {
		return uuid.Nil, pgx.ErrNoRows
	}
	return id, nil
}

func (f *inboxStore) LockLiveTeam(_ context.Context, id uuid.UUID) (uuid.UUID, error) {
	f.trail = append(f.trail, "team")
	f.locks = append(f.locks, id)
	if f.lockErr != nil {
		return uuid.Nil, f.lockErr
	}
	if f.deleted || (f.liveFor > 0 && len(f.locks) > f.liveFor) {
		return uuid.Nil, pgx.ErrNoRows
	}
	return id, nil
}

func (f *inboxStore) ReserveObjects(_ context.Context, arg db.ReserveObjectsParams) error {
	f.reserved = append(f.reserved, arg)
	return nil
}

// ActiveSessionChain is the chain at work in a session, set by a test: its
// newest (chains), or of a message that was taken the one it was taken for by
// the same answerer, while that goes on. The SQL is tried in cmd/brain.
func (f *inboxStore) ActiveSessionChain(_ context.Context, arg db.ActiveSessionChainParams) (db.Chain, error) {
	newest, ok := f.chains[arg.SessionID]
	if arg.Taken == nil {
		if !ok {
			return db.Chain{}, pgx.ErrNoRows
		}
		return newest, nil
	}
	if f.takenErr != nil {
		return db.Chain{}, f.takenErr
	}
	for _, t := range f.taken {
		if t.MessageID == *arg.Taken && t.Builder == arg.Builder && reflect.DeepEqual(t.AgentID, arg.AgentID) &&
			(ok && t.RunID == newest.ID || slices.Contains(f.older, t.RunID)) {
			return db.Chain{ID: t.RunID, SessionID: arg.SessionID}, nil
		}
	}
	return db.Chain{}, pgx.ErrNoRows
}

func (f *inboxStore) SeeSessionBot(_ context.Context, arg db.SeeSessionBotParams) error {
	f.seenBots = append(f.seenBots, arg)
	return nil
}

func (f *inboxStore) EnsureSession(_ context.Context, arg db.EnsureSessionParams) (db.Session, error) {
	f.trail = append(f.trail, "session")
	f.sessionCalls = append(f.sessionCalls, arg)
	if f.sessionErr != nil {
		return db.Session{}, f.sessionErr
	}

	key := arg.ChannelID.String() + "/" + arg.ProviderRef
	if existing, seen := f.sessions[key]; seen {
		// ON CONFLICT DO UPDATE: the same row, touched.
		existing.LastMessageAt = time.Now()
		f.sessions[key] = existing
		return existing, nil
	}

	session := db.Session{
		ID: uuid.New(), TeamID: arg.TeamID, ChannelID: &arg.ChannelID,
		ProviderRef: &arg.ProviderRef, Kind: arg.Kind, Status: "open", Builder: arg.Builder,
		AgentID: arg.AgentID,
	}
	f.sessions[key] = session
	return session, nil
}

func (f *inboxStore) InsertMessage(_ context.Context, arg db.InsertMessageParams) (uuid.UUID, error) {
	f.calls = append(f.calls, arg)
	if f.err != nil {
		return uuid.Nil, f.err
	}

	// DO NOTHING returns no row, and pgx reports that as ErrNoRows rather than
	// as a zero id. A fake that returned uuid.Nil instead would let a caller
	// that never checks the error look like it works.
	key := arg.ChannelID.String() + "/" + arg.ExternalID
	if _, seen := f.stored[key]; seen {
		return uuid.Nil, pgx.ErrNoRows
	}
	// messages_one_choice_per_surface: not the arbiter, so an error, as
	// pgx reports it.
	if surface := choiceSurface(arg.Choice); surface != "" {
		if f.rivals > 0 {
			f.rivals--
			return uuid.Nil, &pgconn.PgError{Code: "23505", ConstraintName: "messages_one_choice_per_surface"}
		}
		if f.rival != nil {
			rival := *f.rival
			rival.SessionID, rival.ChannelID = arg.SessionID, arg.ChannelID
			f.committed = append(f.committed, rival)
			f.rival = nil
			return uuid.Nil, &pgconn.PgError{Code: "23505", ConstraintName: "messages_one_choice_per_surface"}
		}
		for _, m := range f.stored {
			if m.SessionID == arg.SessionID && choiceSurface(m.Choice) == surface {
				return uuid.Nil, &pgconn.PgError{Code: "23505", ConstraintName: "messages_one_choice_per_surface"}
			}
		}
	}

	id := uuid.New()
	f.stored[key] = arg
	f.ids[key] = id
	return id, nil
}

func (f *inboxStore) CreateAttachment(
	_ context.Context, arg db.CreateAttachmentParams,
) (db.Attachment, error) {
	// Record the write, not the attempt. A fake that appends first makes a
	// failed insert look like a stored row, and every assertion about what
	// was written silently counts it.
	if f.attachmentErr != nil {
		return db.Attachment{}, f.attachmentErr
	}
	f.attachments = append(f.attachments, arg)
	return db.Attachment{
		ID: uuid.New(), MessageID: arg.MessageID, SessionID: arg.SessionID,
		ObjectKey: arg.ObjectKey, KeyVersion: arg.KeyVersion,
		MediaType: arg.MediaType, SizeBytes: arg.SizeBytes, Filename: arg.Filename,
	}, nil
}

func delivery(externalID, text string) Delivery {
	return Delivery{
		UserID: uuid.New(),
		Inbound: Inbound{
			ExternalID: externalID,
			Author:     Author{Ref: "u-1", DisplayName: "Asha"},
			Session:    Session{Ref: "c-1", Kind: SessionDirect},
			Text:       text,
			SentAt:     time.Unix(1755412345, 0).UTC(),
		},
	}
}

func TestDeliverWritesTheMessage(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}
	msg := delivery("m-1", "what's our deploy status?")

	if err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(store.calls) != 1 {
		t.Fatalf("made %d inserts, want 1", len(store.calls))
	}

	got := store.calls[0]
	switch {
	case got.ChannelID != ch.ID:
		t.Errorf("ChannelID = %s, want %s", got.ChannelID, ch.ID)
	case got.UserID != msg.UserID:
		t.Errorf("UserID = %s, want the resolved sender %s", got.UserID, msg.UserID)
	case got.ExternalID != "m-1":
		t.Errorf("ExternalID = %q, want m-1", got.ExternalID)
	case got.Text != "what's our deploy status?":
		t.Errorf("Text = %q", got.Text)
	}

	// The message points at a session, and that session is the one the
	// adapter's ref named. Storing the channel instead would merge two threads
	// running in one room into a single conversation.
	if len(store.sessionCalls) != 1 {
		t.Fatalf("resolved %d sessions, want 1", len(store.sessionCalls))
	}
	if ref := store.sessionCalls[0].ProviderRef; ref != "c-1" {
		t.Errorf("session ref = %q, want c-1", ref)
	}
	if got.SessionID != store.sessions[ch.ID.String()+"/c-1"].ID {
		t.Error("the message was not stored against the session that was resolved")
	}
}

// A bind moving the sender holds their user while it rewrites their
// conversation. A delivery that took the conversation first and then wanted
// the user would wait for the bind as the bind waits for it, so the user is
// held before the session, after the channel and its team.
func TestADeliveryHoldsItsUserBeforeItsSession(t *testing.T) {
	t.Parallel()

	for _, via := range []string{"channel", "dashboard"} {
		store := newInboxStore()
		ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}
		var err error
		if via == "channel" {
			err = inboxFor(store).Deliver(t.Context(), ch, []Delivery{delivery("m-1", "hi")})
		} else {
			_, err = inboxFor(store).DeliverOne(t.Context(), ch, delivery("m-1", "hi"))
		}
		if err != nil {
			t.Fatalf("%s: %v", via, err)
		}
		if want := []string{"channel", "team", "user", "session"}; !slices.Equal(store.trail, want) {
			t.Errorf("%s took %v, want %v", via, store.trail, want)
		}
	}
}

// A sender whose user a bind deleted after they were resolved writes
// nothing, and says so, so the retry resolves them to who they are now.
func TestADeliveryWhoseUserWentWritesNothing(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	store.userGone = true
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{delivery("m-1", "hi")})
	if !errors.Is(err, ErrSenderGone) {
		t.Fatalf("Deliver = %v, want ErrSenderGone", err)
	}
	if len(store.sessionCalls) != 0 || len(store.calls) != 0 || len(store.stored) != 0 {
		t.Errorf("wrote a session or a message for a user who is gone: %d sessions, %d messages",
			len(store.sessionCalls), len(store.calls))
	}
	if _, err := inboxFor(store).DeliverOne(t.Context(), ch, delivery("m-2", "hi")); !errors.Is(err, ErrSenderGone) {
		t.Errorf("DeliverOne = %v, want ErrSenderGone", err)
	}
}

// Every provider retries whenever a response is slow, so the same message
// arriving twice is the normal case rather than an edge one.
func TestDeliveringTheSameMessageTwiceLeavesOneRow(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}
	msg := delivery("m-1", "hi")

	for range 2 {
		if err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}

	if len(store.stored) != 1 {
		t.Errorf("%d rows after two deliveries, want 1", len(store.stored))
	}
}

// A replay is success. Reporting it as an error would make the handler answer
// non-200, which is exactly what makes a provider retry — and every retry
// would then be another error, until the endpoint was disabled.
func TestAReplayIsNotAnError(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}
	msg := delivery("m-1", "hi")

	inbox := inboxFor(store)
	if err := inbox.Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
		t.Fatalf("first delivery: %v", err)
	}
	if err := inbox.Deliver(t.Context(), ch, []Delivery{msg}); err != nil {
		t.Errorf("a replay was reported as a failure: %v", err)
	}
}

// Slack's ts is unique within a channel, not globally, so two channels seeing
// the same provider-side id is legitimate and must be two rows.
func TestTheSameExternalIDInTwoChannelsIsTwoRows(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	first, second := uuid.New(), uuid.New()
	msg := delivery("m-1", "hi")

	inbox := inboxFor(store)
	for _, channelID := range []uuid.UUID{first, second} {
		if err := inbox.Deliver(t.Context(),
			Channel{ID: channelID, TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}

	if len(store.stored) != 2 {
		t.Errorf("%d rows across two channels, want 2", len(store.stored))
	}
}

func TestDeliverWritesEveryMessageInABatch(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	msgs := []Delivery{delivery("m-1", "first"), delivery("m-2", "second"), delivery("m-3", "third")}
	if err := inboxFor(store).Deliver(t.Context(), ch, msgs); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(store.stored) != 3 {
		t.Errorf("%d rows for a batch of 3, want 3", len(store.stored))
	}
}

// A batch with nothing in it is what a reaction or a join notice produces.
// It must not be an error, and it must not write anything.
func TestDeliveringNothingIsNotAnError(t *testing.T) {
	t.Parallel()

	store := newInboxStore()

	if err := inboxFor(store).Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, nil); err != nil {
		t.Errorf("Deliver with no messages: %v", err)
	}
	if len(store.calls) != 0 {
		t.Errorf("an empty batch made %d inserts", len(store.calls))
	}
}

// A provider that gives no timestamp stores null rather than the zero time.
// Year 1 in a timestamp column is a value somebody eventually plots.
func TestAMessageWithNoTimestampStoresNull(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	msg := delivery("m-1", "hi")
	msg.SentAt = time.Time{}

	if err := inboxFor(store).Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if store.calls[0].SentAt != nil {
		t.Errorf("SentAt = %v, want null", *store.calls[0].SentAt)
	}
}

func TestAMessageWithATimestampKeepsIt(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	want := time.Unix(1755412345, 0).UTC()
	msg := delivery("m-1", "hi")
	msg.SentAt = want

	if err := inboxFor(store).Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if store.calls[0].SentAt == nil {
		t.Fatal("SentAt was dropped")
	}
	if !store.calls[0].SentAt.Equal(want) {
		t.Errorf("SentAt = %v, want %v", *store.calls[0].SentAt, want)
	}
}

// The pointer must not alias the loop variable, or every message in a batch
// ends up with the last one's timestamp.
func TestEachMessageKeepsItsOwnTimestamp(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	first := delivery("m-1", "first")
	first.SentAt = time.Unix(1000, 0).UTC()
	second := delivery("m-2", "second")
	second.SentAt = time.Unix(2000, 0).UTC()

	if err := inboxFor(store).Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{first, second}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if store.calls[0].SentAt.Equal(*store.calls[1].SentAt) {
		t.Errorf("both messages stored %v — the pointer aliases the loop variable", *store.calls[0].SentAt)
	}
	if !store.calls[0].SentAt.Equal(first.SentAt) {
		t.Errorf("first stored %v, want %v", *store.calls[0].SentAt, first.SentAt)
	}
}

// A failed write must reach the handler, which answers 500 so the provider
// retries. Swallowing it would lose the message with nothing to say so.
func TestAFailedWriteIsReported(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	store.err = errors.New("connection reset")

	err := inboxFor(store).Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{delivery("m-1", "hi")})
	if err == nil {
		t.Fatal("a failed write was swallowed")
	}
	// The id is what somebody reading the log needs to find the message the
	// provider will send again.
	if !errors.Is(err, store.err) {
		t.Errorf("the underlying error was not wrapped: %v", err)
	}
}

// Inbox is the Sink the orchestrator replaces, so it has to satisfy the
// interface rather than merely have a method of the same shape.
func TestInboxIsASink(t *testing.T) {
	t.Parallel()

	var _ Sink = inboxFor(newInboxStore())
}

// --- sessions ---

// The adapter decided what a conversation is; the inbox only records it. Two
// messages naming the same ref are one session, which is what stops every
// message becoming a conversation of its own.
func TestTwoMessagesInOneConversationShareASession(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	first, second := delivery("m-1", "hi"), delivery("m-2", "still here")
	if err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{first, second}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(store.sessions) != 1 {
		t.Fatalf("%d sessions for one conversation, want 1", len(store.sessions))
	}
	if store.calls[0].SessionID != store.calls[1].SessionID {
		t.Error("two messages in one conversation went to different sessions")
	}
}

// And two refs are two sessions, even in the same channel — which is the whole
// reason a session is not the channel.
func TestTwoConversationsInOneChannelAreTwoSessions(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	first := delivery("m-1", "about the deploy")
	second := delivery("m-2", "unrelated")
	second.Session.Ref = "c-2"

	if err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{first, second}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(store.sessions) != 2 {
		t.Errorf("%d sessions for two conversations, want 2", len(store.sessions))
	}
	if store.calls[0].SessionID == store.calls[1].SessionID {
		t.Error("two conversations were merged into one session")
	}
}

// The kind is the adapter's answer to how many people can speak, and it is
// what a visibility rule will eventually read. Dropping it here would make
// every session look like a group one.
func TestTheSessionCarriesItsKind(t *testing.T) {
	t.Parallel()

	for _, kind := range []SessionKind{SessionDirect, SessionGroup, SessionThread} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()

			store := newInboxStore()
			msg := delivery("m-1", "hi")
			msg.Session.Kind = kind

			if err := inboxFor(store).Deliver(t.Context(),
				Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
				t.Fatalf("Deliver: %v", err)
			}

			if got := store.sessionCalls[0].Kind; got != string(kind) {
				t.Errorf("kind = %q, want %q", got, kind)
			}
		})
	}
}

// The session is written to the channel's team, not to whatever team happens
// to be handy. Getting this wrong puts a conversation in a team that cannot
// see the channel it arrived on.
func TestTheSessionBelongsToTheChannelsTeam(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	if err := inboxFor(store).Deliver(t.Context(), ch, []Delivery{delivery("m-1", "hi")}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	got := store.sessionCalls[0]
	if got.TeamID != ch.TeamID {
		t.Errorf("TeamID = %s, want %s", got.TeamID, ch.TeamID)
	}
	if got.ChannelID != ch.ID {
		t.Errorf("ChannelID = %s, want %s", got.ChannelID, ch.ID)
	}
}

// A session that cannot be resolved must not become a message with no
// conversation. The handler answers 500 and the provider sends it again.
func TestAFailedSessionStopsTheMessage(t *testing.T) {
	t.Parallel()

	store := newInboxStore()
	store.sessionErr = errors.New("connection reset")

	err := inboxFor(store).Deliver(t.Context(),
		Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{delivery("m-1", "hi")})
	if err == nil {
		t.Fatal("a failed session was swallowed")
	}
	if len(store.calls) != 0 {
		t.Error("the message was stored without a session")
	}
}

// --- who a session belongs to ---

// A direct session is private to one person, and the column the read queries
// filter on is set here. Nowhere else can set it: the API never creates a
// session, so this is the only writer.
func TestADirectSessionRecordsItsParticipant(t *testing.T) {
	store := newInboxStore()
	inbox := inboxFor(store)

	msg := Delivery{
		Inbound: Inbound{
			ExternalID: "m-1",
			Author:     Author{Ref: "U-ASHA"},
			Session:    Session{Ref: "D-ASHA", Kind: SessionDirect},
			Text:       "quick one, privately",
		},
		UserID: uuid.New(),
	}

	if err := inbox.Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(store.sessionCalls) != 1 {
		t.Fatalf("%d EnsureSession calls, want 1", len(store.sessionCalls))
	}

	got := store.sessionCalls[0].UserID
	if got == nil {
		t.Fatal("a direct session was stored with no participant, so nobody can read it")
	}
	if *got != msg.UserID {
		t.Errorf("UserID = %s, want the approved sender %s", *got, msg.UserID)
	}
}

// A group session names nobody on purpose: several people speak in it, so
// recording one of them would be a fact that is not true — and the database
// refuses it, which would turn every group message into a failed delivery.
func TestAGroupSessionRecordsNoParticipant(t *testing.T) {
	for _, kind := range []SessionKind{SessionGroup, SessionThread} {
		t.Run(string(kind), func(t *testing.T) {
			store := newInboxStore()
			inbox := inboxFor(store)

			msg := Delivery{
				Inbound: Inbound{
					ExternalID: "m-1",
					Author:     Author{Ref: "U-ASHA"},
					Session:    Session{Ref: "C-SUPPORT", Kind: kind},
					Text:       "the deploy finished",
				},
				UserID: uuid.New(),
			}

			if err := inbox.Deliver(t.Context(), Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}, []Delivery{msg}); err != nil {
				t.Fatalf("Deliver: %v", err)
			}
			if got := store.sessionCalls[0].UserID; got != nil {
				t.Errorf("a %s session named %s as its participant", kind, *got)
			}
		})
	}
}

func stored(key, filename string) Stored {
	return Stored{
		ObjectKey: key,
		MediaType: "image/png",
		SizeBytes: 33,
		Filename:  filename,
	}
}

func TestAnAttachmentIsWrittenAgainstItsMessageAndSession(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	d := delivery("m-1", "here is the label")
	d.Files = []Stored{stored("teams/x/objects/one", "label.png")}

	if err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{d}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}

	if len(f.attachments) != 1 {
		t.Fatalf("wrote %d attachment rows, want 1", len(f.attachments))
	}
	got := f.attachments[0]

	// The pair is a foreign key onto messages (id, session_id), so a row that
	// names the wrong one of either is refused by the database. Asserting both
	// here is what makes that refusal impossible to reach.
	wantMessage := f.ids[ch.ID.String()+"/m-1"]
	if got.MessageID == nil || *got.MessageID != wantMessage {
		t.Errorf("MessageID = %v, want the id the insert returned, %s",
			got.MessageID, wantMessage)
	}
	wantSession := f.sessions[ch.ID.String()+"/c-1"].ID
	if got.SessionID != wantSession {
		t.Errorf("SessionID = %s, want %s", got.SessionID, wantSession)
	}

	if got.ObjectKey != "teams/x/objects/one" || got.Filename != "label.png" {
		t.Errorf("row = %+v", got)
	}
	if got.MediaType != "image/png" || got.SizeBytes != 33 {
		t.Errorf("the measured values did not survive: %+v", got)
	}
	if got.KeyVersion != 1 {
		t.Errorf("KeyVersion = %d, want 1 — a read has to know which key sealed it",
			got.KeyVersion)
	}
}

// The whole reason the replay skip exists. Without it a provider retrying a
// delivery stores the same photo again under a new object key, and the first
// one is orphaned in the bucket with no row naming it.
func TestAReplayWritesNoAttachments(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	d := delivery("m-1", "here is the label")
	d.Files = []Stored{stored("teams/x/objects/one", "label.png")}

	inbox := inboxFor(f)
	if err := inbox.Deliver(t.Context(), ch, []Delivery{d}); err != nil {
		t.Fatalf("first delivery: %v", err)
	}

	// The same message again, carrying a second copy of the file as it would
	// if the fetch step ran twice.
	replay := delivery("m-1", "here is the label")
	replay.Files = []Stored{stored("teams/x/objects/two", "label.png")}

	if err := inbox.Deliver(t.Context(), ch, []Delivery{replay}); err != nil {
		t.Fatalf("replay: %v", err)
	}

	if len(f.attachments) != 1 {
		t.Fatalf("%d attachment rows after a replay, want 1: %+v",
			len(f.attachments), f.attachments)
	}
	if f.attachments[0].ObjectKey != "teams/x/objects/one" {
		t.Errorf("the replay's object won: %+v", f.attachments[0])
	}
}

func TestAMessageWithNoFilesWritesNoAttachments(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	if err := inboxFor(f).Deliver(t.Context(), ch,
		[]Delivery{delivery("m-1", "just words")}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(f.attachments) != 0 {
		t.Errorf("wrote %+v", f.attachments)
	}
}

func TestEveryFileOnAMessageBecomesARow(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	d := delivery("m-1", "three files")
	d.Files = []Stored{
		stored("teams/x/objects/one", "a.png"),
		stored("teams/x/objects/two", "b.png"),
		stored("teams/x/objects/three", "c.png"),
	}

	if err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{d}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(f.attachments) != 3 {
		t.Fatalf("wrote %d rows, want 3", len(f.attachments))
	}
	for i, want := range []string{"a.png", "b.png", "c.png"} {
		if f.attachments[i].Filename != want {
			t.Errorf("row %d is %q, want %q", i, f.attachments[i].Filename, want)
		}
	}
}

// The object is already in the bucket by the time the row is written, so a
// failure here has to be a 500 the provider will retry. Answering 200 leaves
// bytes nothing names and a message nobody has.
func TestAFailedAttachmentWriteIsReported(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	f.attachmentErr = errors.New("constraint violated")
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	d := delivery("m-1", "here is the label")
	d.Files = []Stored{stored("teams/x/objects/one", "label.png")}

	err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{d})
	if err == nil {
		t.Fatal("Deliver reported success after the attachment write failed")
	}
	if !strings.Contains(err.Error(), "teams/x/objects/one") {
		t.Errorf("err = %v, want it to name the object", err)
	}
}

// The message and its attachment rows are one unit. Without a transaction the
// message commits first, and a failure on the attachment leaves it there — so
// the provider's retry finds the external id already present, takes the replay
// path, and never writes the file. The message is permanently textless and the
// object is orphaned in the bucket.
//
// The replay skip is what makes a retry safe for a message. This is the window
// where it makes one unsafe for a file.
func TestARetryAfterAFailedAttachmentStillStoresIt(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	d := delivery("m-1", "here is the label")
	d.Files = []Stored{stored("teams/x/objects/one", "label.png")}

	inbox := inboxFor(f)

	f.attachmentErr = errors.New("connection reset")
	if err := inbox.Deliver(t.Context(), ch, []Delivery{d}); err == nil {
		t.Fatal("Deliver reported success after the attachment write failed")
	}

	// The provider retries, as it must after a 500.
	f.attachmentErr = nil
	if err := inbox.Deliver(t.Context(), ch, []Delivery{d}); err != nil {
		t.Fatalf("retry: %v", err)
	}

	if len(f.stored) != 1 {
		t.Errorf("%d messages after the retry, want 1", len(f.stored))
	}
	written := 0
	for _, a := range f.attachments {
		if a.ObjectKey == "teams/x/objects/one" {
			written++
		}
	}
	if written != 1 {
		t.Fatalf("the attachment was written %d times across both attempts; "+
			"the retry has to complete what the first attempt could not", written)
	}
}

// --- a team deleted under a delivery --------------------------------------

func withFiles(d Delivery, keys ...string) Delivery {
	for _, k := range keys {
		d.Files = append(d.Files, stored(k, k+".png"))
	}
	return d
}

func reservedKeys(f *inboxStore) []string {
	var keys []string
	for _, r := range f.reserved {
		keys = append(keys, r.ObjectKeys...)
	}
	return keys
}

// The channel was read while the team was live and the files were uploaded;
// the team was deleted before the write. Nothing is written for it, and every
// object uploaded for it is tombstoned in the refusal's own transaction, so
// the reaper deletes bytes no row will ever name.
func TestADeliveryToADeletedTeamTombstonesItsFiles(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	f.deleted = true
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{
		withFiles(delivery("m-1", "one"), "k1", "k2"),
		withFiles(delivery("m-2", "two"), "k3"),
	})

	if !errors.Is(err, ErrTeamDeleted) {
		t.Fatalf("Deliver = %v, want ErrTeamDeleted", err)
	}
	if got := reservedKeys(f); !slices.Equal(got, []string{"k1", "k2", "k3"}) {
		t.Errorf("tombstoned %v, want every fetched key", got)
	}
	for _, r := range f.reserved {
		if r.TeamID != ch.TeamID || r.HoldSeconds != 0 {
			t.Errorf("tombstone %+v, want the channel's team and no hold", r)
		}
	}
	if len(f.stored) != 0 || len(f.sessions) != 0 || len(f.attachments) != 0 {
		t.Errorf("wrote %d messages, %d sessions, %d attachments for a deleted team",
			len(f.stored), len(f.sessions), len(f.attachments))
	}
}

// Each message is its own transaction, so a delete landing mid-batch keeps
// what already committed (it belongs to the team, and the purge takes it with
// the rest) and tombstones only the files of the messages it refused.
func TestATeamDeletedMidBatchKeepsWhatLanded(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	f.liveFor = 1
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{
		withFiles(delivery("m-1", "one"), "k1"),
		withFiles(delivery("m-2", "two"), "k2"),
		withFiles(delivery("m-3", "three"), "k3"),
	})

	if !errors.Is(err, ErrTeamDeleted) {
		t.Fatalf("Deliver = %v, want ErrTeamDeleted", err)
	}
	if len(f.stored) != 1 || len(f.attachments) != 1 || f.attachments[0].ObjectKey != "k1" {
		t.Errorf("stored %d messages and %v, want only the first", len(f.stored), f.attachments)
	}
	if got := reservedKeys(f); !slices.Equal(got, []string{"k2", "k3"}) {
		t.Errorf("tombstoned %v, want the refused messages' keys", got)
	}
}

// The lock is the first statement of every message's transaction, on the
// channel's team, so a delete either waits for the message or is seen by it.
func TestEveryMessageLocksItsTeamFirst(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	if err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{
		delivery("m-1", "one"), delivery("m-2", "two"),
	}); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(f.locks) != 2 || f.locks[0] != ch.TeamID || f.locks[1] != ch.TeamID {
		t.Errorf("locked %v, want the channel's team once per message", f.locks)
	}
	if len(f.reserved) != 0 {
		t.Errorf("tombstoned %v on a live team", f.reserved)
	}
}

// A lock that failed is not a deleted team: nothing is tombstoned, since the
// row may yet be written on the provider's retry.
func TestAFailedTeamLockIsReported(t *testing.T) {
	t.Parallel()

	f := newInboxStore()
	f.lockErr = errors.New("connection reset")
	ch := Channel{ID: uuid.New(), TeamID: uuid.New(), AgentID: anAgent()}

	err := inboxFor(f).Deliver(t.Context(), ch, []Delivery{withFiles(delivery("m-1", "one"), "k1")})

	if err == nil || errors.Is(err, ErrTeamDeleted) {
		t.Fatalf("Deliver = %v, want the lock's error", err)
	}
	if len(f.reserved) != 0 || len(f.stored) != 0 {
		t.Errorf("wrote %d messages and tombstoned %v after a failed lock", len(f.stored), f.reserved)
	}
}

// The inbox's own tests ask nothing; a conversation with no request waiting
// takes every yes and no as an ordinary message.
func (f *inboxStore) ListPendingApprovalsBySession(context.Context, uuid.UUID) ([]db.Approval, error) {
	return f.pending, nil
}

func (f *inboxStore) GetApproval(context.Context, db.GetApprovalParams) (db.Approval, error) {
	return db.Approval{}, pgx.ErrNoRows
}

func (f *inboxStore) CreateTakenRun(_ context.Context, arg db.CreateTakenRunParams) (string, error) {
	f.over = append(f.over, arg)
	return "triage", nil
}

func (f *inboxStore) AppendBrainRunEvent(_ context.Context, arg db.AppendBrainRunEventParams) (int32, error) {
	f.overSaid = append(f.overSaid, arg)
	var seq int32
	for _, e := range f.overSaid {
		if e.RunID == arg.RunID {
			seq++
		}
	}
	return seq, nil
}

// InsertPost writes nothing for an event that is not there, as the query does.
func (f *inboxStore) InsertPost(_ context.Context, arg db.InsertPostParams) (int64, error) {
	if f.noPosts || !slices.ContainsFunc(f.overSaid, func(e db.AppendBrainRunEventParams) bool { return e.RunID == arg.RunID }) {
		return 0, nil
	}
	f.overPost = append(f.overPost, arg)
	return 1, nil
}

func (f *inboxStore) GetOwnApprovalByCode(context.Context, db.GetOwnApprovalByCodeParams) (db.Approval, error) {
	return db.Approval{}, pgx.ErrNoRows
}

func (f *inboxStore) GetApprovalPrompt(_ context.Context, arg db.GetApprovalPromptParams) (db.GetApprovalPromptRow, error) {
	f.promptAsks++
	if row, ok := f.prompts[arg]; ok {
		return row, nil
	}
	return db.GetApprovalPromptRow{}, pgx.ErrNoRows
}

func (f *inboxStore) DecideApproval(_ context.Context, arg db.DecideApprovalParams) (db.Approval, error) {
	a, ok := f.requests[arg.ID]
	if !ok || a.TeamID != arg.TeamID || a.Status != "pending" {
		return db.Approval{}, pgx.ErrNoRows
	}
	a.Status, a.DecisionScope = arg.Status, arg.DecisionScope
	f.requests[arg.ID] = a
	return a, nil
}

func (f *inboxStore) ListApprovalsByIDs(_ context.Context, arg db.ListApprovalsByIDsParams) ([]db.Approval, error) {
	var out []db.Approval
	for _, id := range arg.Ids {
		if a, ok := f.requests[id]; ok && a.TeamID == arg.TeamID {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *inboxStore) InsertNotice(_ context.Context, arg db.InsertNoticeParams) (int64, error) {
	f.notices = append(f.notices, arg)
	return 1, nil
}

// anAgent is an agent for a test channel to name: every channel names the
// agent that answers it.
func anAgent() *uuid.UUID {
	id := uuid.New()
	return &id
}
