package triggers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/when"
)

// The states a schedule is in.
const (
	Proposed = "proposed"
	Active   = "active"
	Paused   = "paused"
	Done     = "done"
	Deleted  = "deleted"
)

// Why a schedule paused.
const (
	ByPerson       = "by_person"
	Failing        = "failing"
	MakerCannotRun = "maker_cannot_run"
	MakerGone      = "maker_gone"
	// NoAgent is a schedule with no agent to run: its agent was deleted, or it
	// is from before each named one and its team had none to give it. It waits
	// for a person to choose one rather than have one chosen for it.
	NoAgent = "no_agent"
	// DeviceGone is a schedule on a device that was signed out, which nothing
	// begins any more (devices_pause_schedules).
	DeviceGone = "device_gone"
)

const (
	maxName      = 80
	maxObjective = 4000
	upcoming     = 3
)

// When is a time rule as asked for: one of at, every or cron, by Kind.
type When struct {
	Kind  when.Kind
	At    time.Time
	Every time.Duration
	Cron  string
}

// ScheduleInput is a new schedule. AgentID is needed; an empty Timezone is the
// team's; a zero Target is its own conversation.
type ScheduleInput struct {
	Name, Objective string
	When            When
	Timezone        string
	AgentID         uuid.UUID
	Target          Target
}

// SchedulePatch changes what it sets, all at once or none of it. Status pauses
// or resumes. What it does (name, objective, rule, agent) is the maker's alone
// to change, as it runs as them; one who manages everyone's may pause and
// resume it.
type SchedulePatch struct {
	Name, Objective *string
	When            *When
	Timezone        *string
	AgentID         *uuid.UUID
	Status          *string
}

// changesWhatItDoes is a patch that sets more than the status.
func (p SchedulePatch) changesWhatItDoes() bool {
	return p.Name != nil || p.Objective != nil || p.When != nil || p.Timezone != nil || p.AgentID != nil
}

// Ref picks a schedule by id, or by name among the caller's own.
type Ref struct {
	ID   uuid.UUID
	Name string
}

// A ScheduleView is a schedule as it is shown.
type ScheduleView struct {
	db.Schedule
	// AgentName is the agent it runs, "" for none.
	AgentName string
	// SessionID is where its runs run: the chat it answers in, or its own
	// conversation. EarlierSessionID is its own, while that still holds
	// runs from before they ran in the chat (those not moved into it).
	SessionID        uuid.UUID
	EarlierSessionID *uuid.UUID
	// SessionChannelID is the channel its conversation is on.
	SessionChannelID *uuid.UUID
	LastOutcome      string
	Upcoming         []time.Time
	// Read for one alone, not in a list.
	hold
}

// Preview is the next fires of a rule and the zone it reads them in, before
// anything is saved: what a person is shown, or an agent says, to confirm.
func (s *Service) Preview(ctx context.Context, who Who, w When, zone string) ([]time.Time, string, error) {
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return nil, "", err
	}
	if zone == "" {
		zone = l.Timezone
	}
	now := s.now()
	rule, err := ruleFor(w, zone, now, l.MinInterval)
	if err != nil {
		return nil, "", err
	}
	return rule.Upcoming(now, upcoming), zone, nil
}

// CreateSchedule saves a new schedule and its conversation. Made by a person
// it is active at once; proposed by an agent's tool, it waits for the
// person's reply with its code (D10).
func (s *Service) CreateSchedule(ctx context.Context, who Who, origin Origin, in ScheduleInput) (ScheduleView, error) {
	name, objective, err := named("schedule", in.Name, in.Objective)
	if err != nil {
		return ScheduleView{}, err
	}
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return ScheduleView{}, err
	}
	zone := in.Timezone
	if zone == "" {
		zone = l.Timezone
	}
	now := s.now()
	rule, err := ruleFor(in.When, zone, now, l.MinInterval)
	if err != nil {
		return ScheduleView{}, err
	}
	first, ok := rule.Next(now)
	if !ok {
		return ScheduleView{}, refuse(Invalid, "the schedule never fires")
	}
	// What needs only the database is checked before a platform is asked;
	// it is all checked again in the transaction that saves it.
	if in.Target.Kind != "" && in.Target.Kind != TargetOwn {
		if err := s.store.InTx(ctx, func(q *db.Queries) error { return mayMake(ctx, q, who, "schedule", in.AgentID, l) }); err != nil {
			return ScheduleView{}, err
		}
	}
	// Where it answers is checked, and looked up on its platform, before the
	// transaction: a direct conversation is opened by asking Slack.
	at, err := s.place(ctx, who, in.Target, in.AgentID)
	if err != nil {
		return ScheduleView{}, err
	}

	id := uuid.New()
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		if err := mayMake(ctx, q, who, "schedule", in.AgentID, l); err != nil {
			return err
		}
		session := db.CreateTriggerSessionParams{
			TeamID: who.Team, ProviderRef: "trigger:" + id.String(), Kind: string(gateway.SessionDirect), UserID: &who.User, ScheduleID: &id,
		}
		target, label := TargetOwn, ""
		var device *uuid.UUID
		if at != nil {
			session.ChannelID, session.ProviderRef, session.Kind, session.UserID = at.channel, at.ref, at.kind, at.user
			target, label, device = at.target, at.label, at.device
			// Held now: it may have been signed out since it was found.
			if err := deviceLinked(ctx, q, trigger{noun: "schedule", target: target, device: device}); err != nil {
				return err
			}
		} else {
			ch, err := q.DashboardChannel(ctx, who.Team)
			if err != nil {
				return fmt.Errorf("read the dashboard channel: %w", err)
			}
			session.ChannelID = ch.ID
		}
		row := db.CreateScheduleParams{
			ID: id, TeamID: who.Team, CreatedBy: who.User, AgentID: in.AgentID,
			Name: name, Objective: objective, Kind: string(rule.Kind), Rule: rule.Stored(),
			Anchor: rule.Anchor, Timezone: zone, Status: Active, NextFireAt: &first,
			Target: target, TargetLabel: label, DeviceID: device,
		}
		if origin.viaTool() {
			row.Status, row.NextFireAt = Proposed, nil
			row.ProposedRun, row.ProposedIn, row.YesCode = &origin.Run, &origin.Session, newYesCode()
		}
		if _, err := q.CreateSchedule(ctx, row); err != nil {
			return nameTaken(err, name)
		}
		own, err := q.CreateTriggerSession(ctx, session)
		if err != nil {
			return fmt.Errorf("start the schedule's conversation: %w", err)
		}
		if at != nil {
			return stay{own: own.ID, bot: at.bot}.keep(ctx, q)
		}
		return nil
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

// Schedule is one the caller may see.
func (s *Service) Schedule(ctx context.Context, who Who, ref Ref) (ScheduleView, error) {
	id, err := s.resolve(ctx, who, ref)
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

// ListSchedules is the caller's own, newest first, or everyone's for one who
// may manage them. No statuses is every one not deleted.
func (s *Service) ListSchedules(ctx context.Context, who Who, everyone bool, statuses []string,
	after *time.Time, afterID *uuid.UUID, limit int32,
) ([]ScheduleView, error) {
	if everyone && !who.Manage {
		return nil, refuse(Forbidden, "seeing everyone's schedules takes schedule:manage")
	}
	if statuses == nil {
		statuses = []string{}
	}
	rows, err := s.store.ListScheduleViews(ctx, db.ListScheduleViewsParams{
		TeamID: who.Team, Everyone: everyone, Viewer: who.User, Statuses: statuses,
		AfterCreated: after, AfterID: afterID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list the schedules: %w", err)
	}
	now := s.now()
	out := make([]ScheduleView, len(rows))
	for i, r := range rows {
		out[i] = viewOf(scheduleRow(r), now)
	}
	return out, nil
}

// Fires is the history, newest first, of a schedule the caller may see.
func (s *Service) Fires(ctx context.Context, who Who, ref Ref, before *time.Time, limit int32) ([]db.ScheduleFire, error) {
	id, err := s.resolve(ctx, who, ref)
	if err != nil {
		return nil, err
	}
	// resolve trusts an id as given: whose it is, and which team's, is view's.
	if _, err := s.view(ctx, who, id); err != nil {
		return nil, err
	}
	rows, err := s.store.ListScheduleFires(ctx, db.ListScheduleFiresParams{
		ScheduleID: id, TeamID: who.Team, Before: before, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list the schedule's fires: %w", err)
	}
	return rows, nil
}

// UpdateSchedule changes what the patch sets, in one transaction. A new rule
// or zone moves the next fire; the conversation it answers in never moves.
func (s *Service) UpdateSchedule(ctx context.Context, who Who, ref Ref, p SchedulePatch) (ScheduleView, error) {
	if p.Status != nil && *p.Status != Active && *p.Status != Paused {
		return ScheduleView{}, refuse(Invalid, "status is active or paused")
	}
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return ScheduleView{}, err
	}
	bot, err := s.scheduleAgentChange(ctx, who, ref, p)
	if err != nil {
		return ScheduleView{}, err
	}
	now := s.now()
	id, err := s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		if p.changesWhatItDoes() {
			if err := ownsIt(who, *row); err != nil {
				return err
			}
			// The maker's own change replaces an agent's waiting one.
			waitingOnSchedule(row).drop()
		}
		if err := applyPatch(ctx, q, row, p, l, now); err != nil {
			return err
		}
		if err := bot.keep(ctx, q); err != nil {
			return err
		}
		switch {
		case p.Status == nil || *p.Status == row.Status:
			return nil
		case *p.Status == Paused:
			return pauseRow(row)
		default:
			return resumeRow(ctx, q, row, now)
		}
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

// scheduleAgentChange is checkAgentChange for one of the caller's own
// schedules. Another's is left for the change itself to refuse.
func (s *Service) scheduleAgentChange(ctx context.Context, who Who, ref Ref, p SchedulePatch) (stay, error) {
	if p.AgentID == nil {
		return stay{}, nil
	}
	v, err := s.Schedule(ctx, who, ref)
	if err != nil {
		return stay{}, err
	}
	if !made(who, v.Schedule) {
		return stay{}, nil
	}
	return s.checkAgentChange(ctx, scheduleOf(&v.Schedule), *p.AgentID)
}

// applyPatch sets what the patch names on row, checked as a create checks it.
func applyPatch(ctx context.Context, q *db.Queries, row *db.Schedule, p SchedulePatch, l Limits, now time.Time) error {
	if p.Name != nil || p.Objective != nil {
		name, objective := row.Name, row.Objective
		if p.Name != nil {
			name = *p.Name
		}
		if p.Objective != nil {
			objective = *p.Objective
		}
		var err error
		if row.Name, row.Objective, err = named("schedule", name, objective); err != nil {
			return err
		}
	}
	if p.AgentID != nil {
		if err := agentInTeam(ctx, q, row.TeamID, "schedule", *p.AgentID); err != nil {
			return err
		}
		row.AgentID = p.AgentID
	}
	if p.When == nil && p.Timezone == nil {
		return nil
	}
	if row.Status == Done {
		return refuse(Conflict, "this schedule has already run; make a new one")
	}
	zone := row.Timezone
	if p.Timezone != nil {
		zone = *p.Timezone
	}
	var rule when.Rule
	var err error
	if p.When != nil {
		rule, err = ruleFor(*p.When, zone, now, l.MinInterval)
	} else if rule, err = when.Parse(row.Kind, row.Rule, zone, row.Anchor); err == nil {
		err = checked(rule, now, l.MinInterval)
	}
	if err != nil {
		return asInvalid(err)
	}
	row.Kind, row.Rule, row.Anchor, row.Timezone = string(rule.Kind), rule.Stored(), rule.Anchor, zone
	row.LastLocal = nil
	if row.Status == Active {
		next, ok := rule.Next(now)
		if !ok {
			return refuse(Invalid, "the schedule never fires")
		}
		row.NextFireAt = &next
	}
	return nil
}

// Pause stops a schedule until it is resumed. Missed fires are not caught up
// after.
func (s *Service) Pause(ctx context.Context, who Who, ref Ref) (ScheduleView, error) {
	id, err := s.change(ctx, who, ref, func(_ *db.Queries, row *db.Schedule) error {
		return pauseRow(row)
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

// Resume starts a paused schedule again from now, as long as its maker may
// still start runs and its agent is still there.
func (s *Service) Resume(ctx context.Context, who Who, ref Ref) (ScheduleView, error) {
	now := s.now()
	id, err := s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		return resumeRow(ctx, q, row, now)
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

func pauseRow(row *db.Schedule) error {
	if row.Status != Active {
		return refuse(Conflict, "only an active schedule can be paused; this one is %s", row.Status)
	}
	row.Status, row.PausedReason, row.NextFireAt = Paused, ptr(ByPerson), nil
	return nil
}

// mayMake is whether the caller may make one, a schedule or a watcher, that
// runs agent: it is in the team, they may start runs, and they are under the
// limits.
func mayMake(ctx context.Context, q *db.Queries, who Who, noun string, agent uuid.UUID, l Limits) error {
	if err := agentInTeam(ctx, q, who.Team, noun, agent); err != nil {
		return err
	}
	if err := mayRun(ctx, q, who.Team, who.User, Forbidden,
		"you may not start runs in this team, so a schedule of yours could not run"); err != nil {
		return err
	}
	return underLimits(ctx, q, who.Team, who.User, l)
}

func resumeRow(ctx context.Context, q *db.Queries, row *db.Schedule, now time.Time) error {
	if row.Status != Paused {
		return refuse(Conflict, "only a paused schedule can be resumed; this one is %s", row.Status)
	}
	if err := mayResume(ctx, q, scheduleOf(row)); err != nil {
		return err
	}
	rule, err := when.Parse(row.Kind, row.Rule, row.Timezone, row.Anchor)
	if err != nil {
		return asInvalid(err)
	}
	next, ok := rule.Next(now)
	if !ok {
		return refuse(Conflict, "this schedule's time has passed; give it a new one")
	}
	row.Status, row.PausedReason, row.NextFireAt, row.ConsecutiveFailures = Active, nil, &next, 0
	return nil
}

// Confirm makes a proposal active. From an agent's tool, only a run started by
// a later message from the same person, in the conversation it was proposed
// in, may: text the proposing run read cannot confirm what it proposed.
func (s *Service) Confirm(ctx context.Context, who Who, origin Origin, ref Ref) (ScheduleView, error) {
	v, _, err := s.confirm(ctx, who, origin, ref)
	return v, err
}

// confirm is Confirm, and what it was a yes to: an ask, or "" for a proposal. That is
// also told where the ask was taken and could not be done.
func (s *Service) confirm(ctx context.Context, who Who, origin Origin, ref Ref) (ScheduleView, string, error) {
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return ScheduleView{}, "", err
	}
	now := s.now()
	act := ""
	id, err := s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		if row.Status != Proposed && row.Pending != nil {
			var asked error
			act, asked = confirmScheduleAsk(ctx, q, who, origin, row, l, now)
			return asked
		}
		if row.Status != Proposed {
			return refuse(Conflict, "this schedule is not waiting to be confirmed; it is %s", row.Status)
		}
		if row.CreatedBy == nil || *row.CreatedBy != who.User {
			return refuse(Forbidden, "only the person it was proposed to may confirm it")
		}
		if now.Sub(proposalOf(row).at) > proposalLife {
			return refuse(Conflict, "the proposal waited more than an hour and lapsed; ask for it again")
		}
		if err := hasAgent(scheduleOf(row)); err != nil {
			return err
		}
		if err := deviceLinked(ctx, q, scheduleOf(row)); err != nil {
			return err
		}
		if origin.inChat() {
			if err := laterMessage(ctx, q, proposalOf(row), origin); err != nil {
				return err
			}
		}
		rule, err := when.Parse(row.Kind, row.Rule, row.Timezone, row.Anchor)
		if err != nil {
			return asInvalid(err)
		}
		next, ok := rule.Next(now)
		if !ok {
			return refuse(Conflict, "the proposed time has passed; ask for a new one")
		}
		row.Status, row.NextFireAt, row.YesCode = Active, &next, nil
		return nil
	})
	if err != nil {
		return ScheduleView{}, "", err
	}
	if err := s.actOnSchedule(ctx, who, id, act); err != nil {
		return ScheduleView{}, act, err
	}
	v, err := s.view(ctx, who, id)
	return v, act, err
}

// A proposal is what confirming one reads: which run proposed it, where, to
// whom, when, and the code a yes to it carries.
type proposal struct {
	run, in, maker *uuid.UUID
	at             time.Time
	code           *string
	noun           string
}

func proposalOf(row *db.Schedule) proposal {
	return proposal{
		run: row.ProposedRun, in: row.ProposedIn, maker: row.CreatedBy, at: proposedAt(row.ProposedAt, row.CreatedAt),
		code: row.YesCode, noun: "schedule",
	}
}

// proposedAt is when a proposal was last made or revised.
func proposedAt(at *time.Time, created time.Time) time.Time {
	if at != nil {
		return *at
	}
	return created
}

// laterMessage holds a confirmation in a chat to the conversation and the person a
// schedule or watcher was proposed to, and to a later message of theirs that carries
// the proposal's code, which only the person's own reply can (changes.go). From a tool
// it is the one that started the run, sent once the proposing run finished. Whose a
// message is that the brain takes itself, its caller knows (TakeMessage).
func laterMessage(ctx context.Context, q *db.Queries, row proposal, origin Origin) error {
	if row.run != nil && *row.run == origin.Run {
		return refuse(Conflict, "ask the person; a %s is confirmed by their next message, not in the run that proposed it", row.noun)
	}
	if row.in == nil || *row.in != origin.Session {
		return refuse(Forbidden, "a %s is confirmed in the conversation it was proposed in", row.noun)
	}
	said := origin.Message
	if origin.viaTool() {
		run, err := q.GetRun(ctx, origin.Run)
		if err != nil {
			return fmt.Errorf("read the confirming run: %w", err)
		}
		if run.UserID == nil || row.maker == nil || *run.UserID != *row.maker || run.MessageID == nil {
			return refuse(Forbidden, "only a message from the person it was proposed to confirms it")
		}
		said = *run.MessageID
	}
	msg, err := q.ConfirmingMessage(ctx, db.ConfirmingMessageParams{ID: said, SessionID: origin.Session})
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(Forbidden, "only a message from the person it was proposed to confirms it")
	}
	if err != nil {
		return fmt.Errorf("read the confirming message: %w", err)
	}
	at := msg.ReceivedAt
	if !at.After(row.at) {
		return refuse(Forbidden, "only a message sent after the proposal confirms it")
	}
	// The person answers what the run said once it finished; what an agent reads in a
	// message that was sent while it worked is no answer to it. A message that is a yes with
	// the code, and nothing else, is one: the code was made at random and told here.
	if origin.viaTool() {
		if err := afterItsRun(ctx, q, row, at); err != nil {
			return err
		}
	}
	if row.code == nil || !carriesCode(gateway.InDigits(msg.Text), *row.code) {
		return refuse(Forbidden, "the person's message does not carry this %s's code, so it is not their yes to it; "+
			"the code is in this tool's answer when it was asked, and list gives it again, though a list counts as a read, so confirm "+
			"only in the run their reply starts; ask them to reply with it, and do not confirm until they do", row.noun)
	}
	return nil
}

// afterItsRun refuses a yes that came at a time before the run that asked had finished.
func afterItsRun(ctx context.Context, q *db.Queries, row proposal, at time.Time) error {
	if row.run == nil {
		return refuse(Forbidden, "only a message sent after the proposal confirms it")
	}
	proposer, err := q.GetRun(ctx, *row.run)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(Forbidden, "only a message sent after the proposal confirms it")
	}
	if err != nil {
		return fmt.Errorf("read the proposing run: %w", err)
	}
	if proposer.FinishedAt == nil || !at.After(*proposer.FinishedAt) {
		return refuse(Forbidden, "only a message sent after the run that proposed it finished confirms it")
	}
	return nil
}

// Delete marks a schedule deleted and closes its conversation, which stays
// with its runs. A run already working finishes as usual.
func (s *Service) Delete(ctx context.Context, who Who, ref Ref) error {
	now := s.now()
	_, err := s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		return deleteRow(ctx, q, row, now)
	})
	return err
}

// deleteRow marks a schedule deleted and closes its conversation.
func deleteRow(ctx context.Context, q *db.Queries, row *db.Schedule, now time.Time) error {
	row.Status, row.PausedReason, row.NextFireAt, row.DeletedAt = Deleted, nil, nil, &now
	waitingOnSchedule(row).drop()
	if err := q.CloseTriggerSession(ctx, db.CloseTriggerSessionParams{ScheduleID: &row.ID}); err != nil {
		return fmt.Errorf("close the schedule's conversation: %w", err)
	}
	return nil
}

// TakeOver gives a schedule whose maker left, or may no longer start runs or
// post where it answers, to the admin asking. It stays paused until they
// resume it.
func (s *Service) TakeOver(ctx context.Context, who Who, ref Ref) (ScheduleView, error) {
	if !who.Manage {
		return ScheduleView{}, refuse(Forbidden, "taking over a schedule takes schedule:manage")
	}
	id, err := s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		if err := takeOver(ctx, q, who, scheduleOf(row)); err != nil {
			return err
		}
		row.CreatedBy = &who.User
		row.PausedReason = takenReason(row.PausedReason, row.AgentID)
		// What an agent asked of the old maker is not the new one's to confirm.
		waitingOnSchedule(row).drop()
		if err := q.SetTriggerSessionUser(ctx, db.SetTriggerSessionUserParams{UserID: who.User, ScheduleID: row.ID}); err != nil {
			return fmt.Errorf("hand over the schedule's conversation: %w", err)
		}
		return nil
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return s.view(ctx, who, id)
}

// RunNow fires a schedule once, now, as an extra time: under the same checks
// as a fire on the clock, said back as a refusal rather than recorded.
func (s *Service) RunNow(ctx context.Context, who Who, ref Ref) (uuid.UUID, error) {
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return uuid.Nil, err
	}
	now := s.now().Truncate(time.Second)
	var run uuid.UUID
	_, err = s.change(ctx, who, ref, func(q *db.Queries, row *db.Schedule) error {
		if err := ownsIt(who, *row); err != nil {
			return err
		}
		if row.Status == Proposed {
			return refuse(Conflict, "confirm this schedule before running it")
		}
		if row.Target == TargetDevice {
			return refuse(Conflict, "this schedule runs on %s, which begins it at its time; to have it done now, ask for it there", row.TargetLabel)
		}
		slot := when.Slot{ScheduledFor: now, Outcome: when.Started, Local: now.In(zoneOr(row.Timezone)).Format(when.LocalLayout)}
		st, err := start(ctx, q, *row, l, slot, now, fireWait{asked: true})
		if errors.Is(err, errMakerHeld) {
			return refuse(Conflict, "the person who made this schedule is being moved to another user; try again in a moment")
		}
		if err != nil {
			return err
		}
		switch {
		case st.already:
			return refuse(Conflict, "this schedule was just run; try again in a moment")
		case st.outcome == skippedMaker:
			return refuse(Conflict, "the person who made this schedule may no longer start runs in this team, "+
				"or post where it answers")
		case st.outcome == skippedTarget:
			return noAgent("schedule")
		case st.outcome == skippedCap:
			return refuse(Limit, "this team's schedules and watchers have started %d runs in the last hour, which is its limit", l.FiresPerHour)
		case st.outcome == skippedBusy && st.inChat:
			return refuse(Conflict, "the schedule's agent is at work in the chat it answers in; try again when it has finished")
		case st.outcome == skippedBusy:
			return refuse(Conflict, "the schedule's last run is still working; try again when it has finished")
		}
		run = st.run
		return nil
	})
	if err != nil {
		return uuid.Nil, err
	}
	if err := s.runs.Enqueue(ctx, run); err != nil {
		s.logger.WarnContext(ctx, "A schedule's run was not enqueued; the runtime's sweep will start it", "run_id", run, "error", err)
	}
	return run, nil
}

// News is what the caller has not yet seen of their own schedules.
func (s *Service) News(ctx context.Context, who Who, limit int32) ([]db.ListScheduleNewsRow, error) {
	rows, err := s.store.ListScheduleNews(ctx, db.ListScheduleNewsParams{TeamID: who.Team, Maker: who.User, PageSize: limit})
	if err != nil {
		return nil, fmt.Errorf("read the schedules' news: %w", err)
	}
	return rows, nil
}

// Seen marks everything one of the caller's schedules said as seen.
func (s *Service) Seen(ctx context.Context, who Who, schedule uuid.UUID) error {
	if _, err := s.store.MarkScheduleSeen(ctx, db.MarkScheduleSeenParams{
		ScheduleID: schedule, TeamID: who.Team, Maker: who.User,
	}); err != nil {
		return fmt.Errorf("mark the schedule seen: %w", err)
	}
	return nil
}

// resolve is the id a ref names, among what the caller may see.
func (s *Service) resolve(ctx context.Context, who Who, ref Ref) (uuid.UUID, error) {
	if ref.ID != uuid.Nil {
		return ref.ID, nil
	}
	id, err := s.store.ScheduleIDByName(ctx, db.ScheduleIDByNameParams{TeamID: who.Team, Maker: who.User, Name: ref.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, refuse(NotFound, "you have no schedule named %q", ref.Name)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find the schedule %q: %w", ref.Name, err)
	}
	return id, nil
}

// change locks a schedule the caller may change, lets fn change it, and
// writes it back, all in one transaction.
func (s *Service) change(ctx context.Context, who Who, ref Ref, fn func(*db.Queries, *db.Schedule) error) (uuid.UUID, error) {
	id, err := s.resolve(ctx, who, ref)
	if err != nil {
		return uuid.Nil, err
	}
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		row, err := q.LockSchedule(ctx, db.LockScheduleParams{ID: id, TeamID: who.Team})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, "no such schedule")
		}
		if err != nil {
			return fmt.Errorf("lock the schedule: %w", err)
		}
		if !mine(who, row) {
			return refuse(NotFound, "no such schedule")
		}
		if err := fn(q, &row); err != nil {
			return err
		}
		if _, err := q.SaveSchedule(ctx, saveOf(row)); err != nil {
			return nameTaken(err, row.Name)
		}
		return nil
	})
	return id, err
}

func (s *Service) view(ctx context.Context, who Who, id uuid.UUID) (ScheduleView, error) {
	row, err := s.store.GetScheduleView(ctx, db.GetScheduleViewParams{ID: id, TeamID: who.Team})
	if errors.Is(err, pgx.ErrNoRows) {
		return ScheduleView{}, refuse(NotFound, "no such schedule")
	}
	if err != nil {
		return ScheduleView{}, fmt.Errorf("read the schedule: %w", err)
	}
	if !mine(who, row.Schedule) {
		return ScheduleView{}, refuse(NotFound, "no such schedule")
	}
	v := viewOf(scheduleRow(db.ListScheduleViewsRow(row)), s.now())
	if v.hold, err = s.holdOf(ctx, scheduleOf(&v.Schedule)); err != nil {
		return ScheduleView{}, err
	}
	return v, nil
}

// scheduleRow is a schedule as its view query reads it, without its
// upcoming fires.
func scheduleRow(r db.ListScheduleViewsRow) ScheduleView {
	return ScheduleView{
		Schedule: r.Schedule, AgentName: r.AgentName, SessionID: r.SessionID, EarlierSessionID: r.EarlierSessionID,
		SessionChannelID: r.SessionChannelID, LastOutcome: r.LastOutcome,
	}
}

// viewOf is v with its next fires, for one that will fire.
func viewOf(v ScheduleView, now time.Time) ScheduleView {
	row := v.Schedule
	if row.Status != Active && row.Status != Proposed {
		return v
	}
	if rule, err := when.Parse(row.Kind, row.Rule, row.Timezone, row.Anchor); err == nil {
		v.Upcoming = rule.Upcoming(now, upcoming)
	}
	return v
}

// mine is a schedule the caller made, or one they may manage.
func mine(who Who, row db.Schedule) bool {
	return who.Manage || made(who, row)
}

func made(who Who, row db.Schedule) bool {
	return row.CreatedBy != nil && *row.CreatedBy == who.User
}

// ownsIt holds what a schedule does, and running it, to its maker: its runs
// are theirs, with their permissions, so nobody else words or starts them.
func ownsIt(who Who, row db.Schedule) error {
	if made(who, row) {
		return nil
	}
	return refuse(Forbidden, "only the person who made this schedule may change what it does or run it")
}

// ruleFor reads a rule as asked: an interval's first fire is one interval
// from the minute it was asked.
func ruleFor(w When, zone string, now time.Time, minInterval time.Duration) (when.Rule, error) {
	var stored string
	anchor := now
	switch w.Kind {
	case when.At:
		if w.At.IsZero() {
			return when.Rule{}, refuse(Invalid, "at needs a time")
		}
		stored = w.At.UTC().Format(time.RFC3339)
	case when.Every:
		stored = fmt.Sprint(int64(w.Every / time.Second))
		anchor = now.Truncate(time.Minute).Add(w.Every)
	case when.Cron:
		stored = w.Cron
	default:
		return when.Rule{}, refuse(Invalid, "a schedule is at a time, every interval, or a cron rule")
	}
	rule, err := when.Parse(string(w.Kind), stored, zone, anchor)
	if err != nil {
		return when.Rule{}, asInvalid(err)
	}
	if err := checked(rule, now, minInterval); err != nil {
		return when.Rule{}, err
	}
	return rule, nil
}

func checked(r when.Rule, now time.Time, minInterval time.Duration) error {
	if err := r.Check(now, minInterval); err != nil {
		return asInvalid(err)
	}
	return nil
}

func asInvalid(err error) error {
	if KindOf(err) != 0 {
		return err
	}
	return &Error{Kind: Invalid, Msg: err.Error()}
}

func named(noun, name, objective string) (string, string, error) {
	name, objective = strings.TrimSpace(name), strings.TrimSpace(objective)
	switch {
	case name == "":
		return "", "", refuse(Invalid, "a %s needs a name", noun)
	case utf8.RuneCountInString(name) > maxName:
		return "", "", refuse(Invalid, "a name is at most %d characters", maxName)
	case objective == "":
		return "", "", refuse(Invalid, "a %s needs an objective: what to do each time it runs", noun)
	case utf8.RuneCountInString(objective) > maxObjective:
		return "", "", refuse(Invalid, "an objective is at most %d characters", maxObjective)
	case strings.ContainsRune(name+objective, 0):
		return "", "", refuse(Invalid, "a name or objective must not contain a NUL character")
	}
	return name, objective, nil
}

// agentInTeam refuses an agent not the team's for one, a schedule or a
// watcher, to run, and none at all.
func agentInTeam(ctx context.Context, q *db.Queries, team uuid.UUID, noun string, agent uuid.UUID) error {
	if agent == uuid.Nil {
		return refuse(Invalid, "a %s needs an agent to run it: say which", noun)
	}
	a, err := q.GetAgent(ctx, agent)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && a.TeamID != team) {
		return errNoSuchAgent()
	}
	if err != nil {
		return fmt.Errorf("read the agent: %w", err)
	}
	return nil
}

func errNoSuchAgent() error { return refuse(Invalid, "no such agent in this team") }

func nameTaken(err error, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "schedules_name_key" {
		return refuse(Conflict, "you already have a schedule named %q", name)
	}
	return fmt.Errorf("save the schedule: %w", err)
}

func saveOf(r db.Schedule) db.SaveScheduleParams {
	return db.SaveScheduleParams{
		ID: r.ID, CreatedBy: r.CreatedBy, AgentID: r.AgentID, Name: r.Name, Objective: r.Objective,
		Kind: r.Kind, Rule: r.Rule, Anchor: r.Anchor, Timezone: r.Timezone, Status: r.Status,
		PausedReason: r.PausedReason, DeletedAt: r.DeletedAt, NextFireAt: r.NextFireAt,
		LastFiredAt: r.LastFiredAt, LastLocal: r.LastLocal, ConsecutiveFailures: r.ConsecutiveFailures,
		ProposedRun: r.ProposedRun, ProposedIn: r.ProposedIn, ProposedAt: r.ProposedAt,
		Pending: r.Pending, PendingRun: r.PendingRun, PendingIn: r.PendingIn, PendingAt: r.PendingAt, YesCode: r.YesCode,
	}
}

func zoneOr(name string) *time.Location {
	if loc, err := when.Zone(name); err == nil {
		return loc
	}
	return time.UTC
}
