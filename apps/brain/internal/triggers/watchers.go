package triggers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers/watch"
)

// The sources a watcher watches: a page and a feed are polled; a webhook is
// called.
const (
	SourceWebPage = watch.WebPage
	SourceFeed    = watch.Feed
	SourceWebhook = "webhook"
)

// WaitingSecret is a webhook watcher an agent proposed, waiting for its maker
// to make its secret.
const WaitingSecret = "waiting_secret"

const (
	// defaultCooldown is how long a watcher waits after a run before the next
	// change starts another; a change in between is held, not lost.
	defaultCooldown = time.Hour
	maxCooldown     = 7 * 24 * time.Hour
	maxEvery        = 31 * 24 * time.Hour
	// waitingLife is how long a proposed webhook watcher waits for its secret.
	waitingLife = 7 * 24 * time.Hour
)

// WatcherInput is a new watcher. A zero Cooldown is an hour; AgentID is
// needed; a zero Target is its own conversation.
type WatcherInput struct {
	Name, Objective string
	Source          string
	URL, Selector   string
	// Place is what a device looks at, and Once that it ends as it finds what it
	// looks for: both for a window or a folder alone.
	Place    string
	Once     bool
	Every    time.Duration
	Cooldown *time.Duration
	AgentID  uuid.UUID
	Target   Target
}

// WatcherPatch changes what it sets, all at once or none of it. An empty
// Selector clears it. Status pauses or resumes. What it does is the maker's alone to change, as it runs as them.
type WatcherPatch struct {
	Name, Objective *string
	Every, Cooldown *time.Duration
	Selector        *string
	AgentID         *uuid.UUID
	Status          *string
}

func (p WatcherPatch) changesWhatItDoes() bool {
	return p.Name != nil || p.Objective != nil || p.Every != nil || p.Cooldown != nil ||
		p.Selector != nil || p.AgentID != nil
}

// A WatcherView is a watcher as it is shown. Secret is a webhook watcher's,
// only in the answer that made or rolled it.
type WatcherView struct {
	db.Watcher
	// AgentName is the agent it runs, "" for none.
	AgentName string
	// SessionID and EarlierSessionID are as ScheduleView's.
	SessionID        uuid.UUID
	EarlierSessionID *uuid.UUID
	SessionChannelID *uuid.UUID
	URL              string
	LastOutcome      string
	LastCheckedAt    *time.Time
	Secret           string
	// Read for one alone, not in a list.
	hold
}

// CreateWatcher saves a new watcher and its conversation. A page or feed
// has its first check due now: that check is its baseline, and starts
// nothing (D12). Made by a person it is active at once; proposed by an
// agent's tool, it waits for the person's reply with its code (D10).
// A webhook watcher made by a person is active with its secret, shown once;
// proposed by a tool it waits for its maker to make the secret on the
// dashboard, which is the confirmation, and no secret passes through a chat.
func (s *Service) CreateWatcher(ctx context.Context, who Who, origin Origin, in WatcherInput) (WatcherView, error) {
	name, objective, err := named("watcher", in.Name, in.Objective)
	if err != nil {
		return WatcherView{}, err
	}
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return WatcherView{}, err
	}
	var how poll
	switch {
	case onDevice(in.Source):
		how, err = looked(in)
	case in.Place != "" || in.Once || in.Target.Kind == TargetDevice:
		err = refuse(Invalid, "place, once and a person's device are for watching a window or a folder")
	case in.Source == SourceWebhook:
		how.cooldown, err = hooked(in)
	default:
		how, err = polled(in, l)
	}
	if err != nil {
		return WatcherView{}, err
	}
	if in.Target.Kind != "" && in.Target.Kind != TargetOwn {
		if err := s.store.InTx(ctx, func(q *db.Queries) error { return mayMake(ctx, q, who, "watcher", in.AgentID, l) }); err != nil {
			return WatcherView{}, err
		}
	}
	at, err := s.place(ctx, who, in.Target, in.AgentID)
	if err != nil {
		return WatcherView{}, err
	}

	now := s.now()
	id := uuid.New()
	var hook, secret string
	if in.Source == SourceWebhook {
		hook = newHookID()
		if !origin.viaTool() {
			secret = newSecret()
		}
	}
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		if err := mayMake(ctx, q, who, "watcher", in.AgentID, l); err != nil {
			return err
		}
		row := db.CreateWatcherParams{
			ID: id, TeamID: who.Team, CreatedBy: who.User, AgentID: in.AgentID,
			Name: name, Objective: objective, Source: in.Source, Selector: how.selector,
			CooldownSeconds: seconds(how.cooldown), Status: Active, Target: TargetOwn,
		}
		switch {
		case in.Source == SourceWebhook:
			row.HookID = &hook
		case onDevice(in.Source):
			row.Place, row.Once, row.EverySeconds = ptr(strings.TrimSpace(in.Place)), in.Once, ptr(seconds(how.every))
		default:
			target, err := q.UpsertWatchTarget(ctx, db.UpsertWatchTargetParams{
				ID: uuid.New(), Kind: in.Source, Url: how.url, Host: how.host, NextCheckAt: now,
			})
			if err != nil {
				return fmt.Errorf("save the address it watches: %w", err)
			}
			row.TargetID, row.EverySeconds, row.NextCheckAt = &target.ID, ptr(seconds(how.every)), &now
		}
		if origin.viaTool() {
			row.Status, row.NextCheckAt = Proposed, nil
			row.ProposedRun, row.ProposedIn = &origin.Run, &origin.Session
			if in.Source == SourceWebhook {
				// Making its secret on the dashboard confirms it, so it has
				// no code.
				row.Status = WaitingSecret
			} else {
				row.YesCode = newYesCode()
			}
		}
		session, err := sessionAt(ctx, q, who, at, id)
		if err != nil {
			return err
		}
		if at != nil {
			row.Target, row.TargetLabel, row.DeviceID = at.target, at.label, at.device
			// Held now, as a schedule's: it may have been signed out since it was found.
			if err := deviceLinked(ctx, q, trigger{noun: "watcher", target: at.target, device: at.device}); err != nil {
				return err
			}
		}
		if _, err := q.CreateWatcher(ctx, row); err != nil {
			return watcherNameTaken(err, name)
		}
		session.WatcherID = &id
		own, err := q.CreateTriggerSession(ctx, session)
		if err != nil {
			return fmt.Errorf("start the watcher's conversation: %w", err)
		}
		if at != nil {
			if err := (stay{own: own.ID, bot: at.bot}).keep(ctx, q); err != nil {
				return err
			}
		}
		if secret == "" {
			return nil
		}
		// Written in the transaction that saves the row, so none is made
		// without its secret kept; one written for a row that then fails to
		// commit is at a path nothing reads.
		return s.putSecret(ctx, &db.Watcher{ID: id, TeamID: who.Team}, secret)
	})
	if err != nil {
		return WatcherView{}, err
	}
	v, err := s.watcherView(ctx, who, id)
	if err != nil {
		return WatcherView{}, err
	}
	v.Secret = secret
	return v, nil
}

// sessionAt is the trigger session a schedule or watcher is made with: where
// place put it, or a conversation of its own on the dashboard.
func sessionAt(ctx context.Context, q *db.Queries, who Who, at *placed, id uuid.UUID) (db.CreateTriggerSessionParams, error) {
	session := db.CreateTriggerSessionParams{
		TeamID: who.Team, Kind: string(gateway.SessionDirect), UserID: &who.User,
	}
	if at != nil {
		session.ChannelID, session.ProviderRef, session.Kind, session.UserID = at.channel, at.ref, at.kind, at.user
		return session, nil
	}
	ch, err := q.DashboardChannel(ctx, who.Team)
	if err != nil {
		return session, fmt.Errorf("read the dashboard channel: %w", err)
	}
	session.ChannelID, session.ProviderRef = ch.ID, "trigger:"+id.String()
	return session, nil
}

// poll is a polling watcher's address and timing, checked.
type poll struct {
	url, host       string
	selector        *string
	every, cooldown time.Duration
}

func polled(in WatcherInput, l Limits) (poll, error) {
	switch in.Source {
	case SourceWebPage, SourceFeed:
	default:
		return poll{}, refuse(Invalid, "a watcher's source is web_page, feed, webhook, or window or folder on a person's device")
	}
	u, host, err := watch.Normalize(in.URL)
	if err != nil {
		return poll{}, refuse(Invalid, "%s", err.Error())
	}
	p := poll{url: u, host: host, cooldown: defaultCooldown}
	if in.Selector != "" {
		if in.Source != SourceWebPage {
			return poll{}, refuse(Invalid, "only a web_page watcher takes a selector")
		}
		if err := watch.CompileSelector(in.Selector); err != nil {
			return poll{}, refuse(Invalid, "%s", err.Error())
		}
		p.selector = &in.Selector
	}
	if p.every, err = everyOf(in.Every, l); err != nil {
		return poll{}, err
	}
	if in.Cooldown != nil {
		if p.cooldown, err = cooldownOf(*in.Cooldown); err != nil {
			return poll{}, err
		}
	}
	return p, nil
}

func everyOf(every time.Duration, l Limits) (time.Duration, error) {
	switch {
	case every <= 0:
		return 0, refuse(Invalid, "a watcher needs every: how often to look")
	case every%time.Minute != 0:
		return 0, refuse(Invalid, "every is in whole minutes")
	case every < l.MinInterval:
		return 0, refuse(Invalid, "this team looks at most every %s; ask an admin to lower its minimum interval", l.MinInterval)
	case every > maxEvery:
		return 0, refuse(Invalid, "every is at most 31 days")
	}
	return every, nil
}

func cooldownOf(c time.Duration) (time.Duration, error) {
	if c < 0 || c > maxCooldown || c%time.Second != 0 {
		return 0, refuse(Invalid, "cooldown is whole seconds, from 0 to 7 days")
	}
	return c, nil
}

func seconds(d time.Duration) int32 { return int32(d / time.Second) } //nolint:gosec // bounded to 31 days

// Watcher is one the caller may see.
func (s *Service) Watcher(ctx context.Context, who Who, ref Ref) (WatcherView, error) {
	id, err := s.resolveWatcher(ctx, who, ref)
	if err != nil {
		return WatcherView{}, err
	}
	return s.watcherView(ctx, who, id)
}

// ListWatchers is the caller's own, newest first, or everyone's for one who
// may manage them. No statuses is every one not deleted.
func (s *Service) ListWatchers(ctx context.Context, who Who, everyone bool, statuses []string,
	after *time.Time, afterID *uuid.UUID, limit int32,
) ([]WatcherView, error) {
	if everyone && !who.Manage {
		return nil, refuse(Forbidden, "seeing everyone's watchers takes schedule:manage")
	}
	if statuses == nil {
		statuses = []string{}
	}
	rows, err := s.store.ListWatcherViews(ctx, db.ListWatcherViewsParams{
		TeamID: who.Team, Everyone: everyone, Viewer: who.User, Statuses: statuses,
		AfterCreated: after, AfterID: afterID, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list the watchers: %w", err)
	}
	out := make([]WatcherView, len(rows))
	for i, r := range rows {
		out[i] = watcherViewOf(r)
	}
	return out, nil
}

// Checks is the history, newest first, of a watcher the caller may see.
func (s *Service) Checks(ctx context.Context, who Who, ref Ref, before *time.Time, limit int32) ([]db.WatcherCheck, error) {
	id, err := s.resolveWatcher(ctx, who, ref)
	if err != nil {
		return nil, err
	}
	if _, err := s.watcherView(ctx, who, id); err != nil {
		return nil, err
	}
	rows, err := s.store.ListWatcherChecks(ctx, db.ListWatcherChecksParams{
		WatcherID: id, TeamID: who.Team, Before: before, PageSize: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list the watcher's checks: %w", err)
	}
	return rows, nil
}

// UpdateWatcher changes what the patch sets, in one transaction. The address
// and the conversation it answers in never move: delete it and make another.
func (s *Service) UpdateWatcher(ctx context.Context, who Who, ref Ref, p WatcherPatch) (WatcherView, error) {
	if p.Status != nil && *p.Status != Active && *p.Status != Paused {
		return WatcherView{}, refuse(Invalid, "status is active or paused")
	}
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return WatcherView{}, err
	}
	bot, err := s.watcherAgentChange(ctx, who, ref, p)
	if err != nil {
		return WatcherView{}, err
	}
	now := s.now()
	id, err := s.changeWatcher(ctx, who, ref, func(q *db.Queries, row *db.Watcher) error {
		if p.changesWhatItDoes() {
			if !madeBy(who, row.CreatedBy) {
				return refuse(Forbidden, "only the person who made this watcher may change what it does or check it now")
			}
			// The maker's own change replaces an agent's waiting one.
			waitingOnWatcher(row).drop()
		}
		if err := patchWatcher(ctx, q, row, p, l); err != nil {
			return err
		}
		if err := bot.keep(ctx, q); err != nil {
			return err
		}
		switch {
		case p.Status != nil && *p.Status == Paused && row.Status == Paused && deref(row.PausedReason) == Found:
			// Its run may still find that it was not that, and it would look on.
			row.PausedReason = ptr(ByPerson)
			return nil
		case p.Status == nil || *p.Status == row.Status:
			return nil
		case *p.Status == Paused:
			return pauseWatcher(row)
		default:
			return resumeWatcher(ctx, q, row, now)
		}
	})
	if err != nil {
		return WatcherView{}, err
	}
	return s.watcherView(ctx, who, id)
}

// watcherAgentChange is checkAgentChange for one of the caller's own watchers.
// Another's is left for the change itself to refuse.
func (s *Service) watcherAgentChange(ctx context.Context, who Who, ref Ref, p WatcherPatch) (stay, error) {
	if p.AgentID == nil {
		return stay{}, nil
	}
	v, err := s.Watcher(ctx, who, ref)
	if err != nil {
		return stay{}, err
	}
	if !madeBy(who, v.CreatedBy) {
		return stay{}, nil
	}
	return s.checkAgentChange(ctx, watcherOf(&v.Watcher), *p.AgentID)
}

func patchWatcher(ctx context.Context, q *db.Queries, row *db.Watcher, p WatcherPatch, l Limits) error {
	if p.Name != nil || p.Objective != nil {
		name, objective := row.Name, row.Objective
		if p.Name != nil {
			name = *p.Name
		}
		if p.Objective != nil {
			objective = *p.Objective
		}
		var err error
		if row.Name, row.Objective, err = named("watcher", name, objective); err != nil {
			return err
		}
	}
	if p.AgentID != nil {
		if err := agentInTeam(ctx, q, row.TeamID, "watcher", *p.AgentID); err != nil {
			return err
		}
		row.AgentID = p.AgentID
	}
	if p.Every != nil {
		if row.Source == SourceWebhook {
			return refuse(Invalid, "a webhook watcher has no every: it runs when its URL is called")
		}
		of := func(d time.Duration) (time.Duration, error) { return everyOf(d, l) }
		if onDevice(row.Source) {
			of = deviceEveryOf
		}
		every, err := of(*p.Every)
		if err != nil {
			return err
		}
		row.EverySeconds = ptr(seconds(every))
	}
	if p.Cooldown != nil {
		of := cooldownOf
		if onDevice(row.Source) {
			of = deviceCooldownOf
		}
		c, err := of(*p.Cooldown)
		if err != nil {
			return err
		}
		row.CooldownSeconds = seconds(c)
	}
	if p.Selector != nil {
		if row.Source != SourceWebPage {
			return refuse(Invalid, "only a web_page watcher takes a selector")
		}
		if *p.Selector == "" {
			row.Selector = nil
		} else {
			if err := watch.CompileSelector(*p.Selector); err != nil {
				return refuse(Invalid, "%s", err.Error())
			}
			row.Selector = p.Selector
		}
		// What it reads changed, so what it saw no longer compares: the next
		// check is a new baseline, not a change.
		row.State = []byte("{}")
	}
	return nil
}

func pauseWatcher(row *db.Watcher) error {
	if row.Status != Active {
		return refuse(Conflict, "only an active watcher can be paused; this one is %s", row.Status)
	}
	row.Status, row.PausedReason, row.NextCheckAt = Paused, ptr(ByPerson), nil
	return nil
}

// resumeWatcher starts a paused watcher again with a check now, as long as its
// maker may still run and post where it answers, and its agent is there.
func resumeWatcher(ctx context.Context, q *db.Queries, row *db.Watcher, now time.Time) error {
	if row.Status != Paused {
		return refuse(Conflict, "only a paused watcher can be resumed; this one is %s", row.Status)
	}
	if err := mayResume(ctx, q, watcherOf(row)); err != nil {
		return err
	}
	row.Status, row.PausedReason, row.NextCheckAt, row.ConsecutiveFailures = Active, nil, &now, 0
	if onDevice(row.Source) {
		row.NextCheckAt = nil // its device looks
		return nil
	}
	if row.Source == SourceWebhook {
		// What it held while paused is dropped: it starts again from what
		// is delivered next (§3.4).
		row.NextCheckAt = nil
		if err := q.LetGoOfHeldDeliveries(ctx, row.ID); err != nil {
			return fmt.Errorf("drop what the watcher held: %w", err)
		}
		return nil
	}
	// Others' fetches may have moved the target's validators past a change
	// it never saw while paused: its next look reads the address whole.
	if row.TargetID != nil {
		if err := q.ForgetTargetValidators(ctx, *row.TargetID); err != nil {
			return fmt.Errorf("have the watcher's next look read the address whole: %w", err)
		}
	}
	return checkSoon(ctx, q, row, now)
}

// checkSoon has a watcher's target fetched by at, for a watcher due then.
func checkSoon(ctx context.Context, q *db.Queries, row *db.Watcher, at time.Time) error {
	if row.TargetID == nil {
		return nil
	}
	if err := q.PullTargetCheck(ctx, db.PullTargetCheckParams{ID: *row.TargetID, At: at}); err != nil {
		return fmt.Errorf("bring the watcher's check forward: %w", err)
	}
	return nil
}

// CheckNow has an active watcher look now rather than at its next time: a
// change it finds runs as any would, past its cooldown.
func (s *Service) CheckNow(ctx context.Context, who Who, ref Ref) (WatcherView, error) {
	now := s.now()
	id, err := s.changeWatcher(ctx, who, ref, func(q *db.Queries, row *db.Watcher) error {
		if !madeBy(who, row.CreatedBy) {
			return refuse(Forbidden, "only the person who made this watcher may change what it does or check it now")
		}
		if row.Status != Active {
			return refuse(Conflict, "only an active watcher can be checked; this one is %s", row.Status)
		}
		if row.Source == SourceWebhook {
			return refuse(Invalid, "a webhook watcher runs when its URL is called; there is nothing for it to look at")
		}
		if onDevice(row.Source) {
			return refuse(Invalid, "%s looks by itself; to have it look now, ask for that there", row.TargetLabel)
		}
		if err := hasAgent(watcherOf(row)); err != nil {
			return err
		}
		row.NextCheckAt = &now
		return checkSoon(ctx, q, row, now)
	})
	if err != nil {
		return WatcherView{}, err
	}
	return s.watcherView(ctx, who, id)
}

// ConfirmWatcher makes a proposal active, with its first check now. From an
// agent's tool, only a run started by a later message from the same person,
// in the conversation it was proposed in, may.
func (s *Service) ConfirmWatcher(ctx context.Context, who Who, origin Origin, ref Ref) (WatcherView, error) {
	v, _, err := s.confirmWatcher(ctx, who, origin, ref)
	return v, err
}

// confirmWatcher is ConfirmWatcher, and what it was a yes to, as confirm says it.
func (s *Service) confirmWatcher(ctx context.Context, who Who, origin Origin, ref Ref) (WatcherView, string, error) {
	l, err := s.limits(ctx, who.Team)
	if err != nil {
		return WatcherView{}, "", err
	}
	now := s.now()
	act := ""
	id, err := s.changeWatcher(ctx, who, ref, func(q *db.Queries, row *db.Watcher) error {
		if row.Status != Proposed && row.Status != WaitingSecret && row.Pending != nil {
			var asked error
			act, asked = confirmWatcherAsk(ctx, q, who, origin, row, l, now)
			return asked
		}
		if row.Status != Proposed {
			return refuse(Conflict, "this watcher is not waiting to be confirmed; it is %s", row.Status)
		}
		if !madeBy(who, row.CreatedBy) {
			return refuse(Forbidden, "only the person it was proposed to may confirm it")
		}
		at := proposedAt(row.ProposedAt, row.CreatedAt)
		if now.Sub(at) > proposalLife {
			return refuse(Conflict, "the proposal waited more than an hour and lapsed; ask for it again")
		}
		if err := hasAgent(watcherOf(row)); err != nil {
			return err
		}
		if err := deviceLinked(ctx, q, watcherOf(row)); err != nil {
			return err
		}
		if origin.inChat() {
			if err := laterMessage(ctx, q, proposal{
				run: row.ProposedRun, in: row.ProposedIn, maker: row.CreatedBy, at: at, code: row.YesCode, noun: "watcher",
			}, origin); err != nil {
				return err
			}
		}
		row.Status, row.NextCheckAt, row.YesCode = Active, &now, nil
		if onDevice(row.Source) {
			row.NextCheckAt = nil // its device looks
			return nil
		}
		return checkSoon(ctx, q, row, now)
	})
	if err != nil {
		return WatcherView{}, "", err
	}
	if err := s.actOnWatcher(ctx, who, id, act); err != nil {
		return WatcherView{}, act, err
	}
	v, err := s.watcherView(ctx, who, id)
	return v, act, err
}

// PauseWatcher stops a watcher looking until it is resumed, as Pause does a
// schedule.
func (s *Service) PauseWatcher(ctx context.Context, who Who, ref Ref) (WatcherView, error) {
	paused := Paused
	return s.UpdateWatcher(ctx, who, ref, WatcherPatch{Status: &paused})
}

// DeleteWatcher deletes a watcher as a schedule is: marked so, its
// conversation closed and kept with its runs. It lets go of its address,
// which the sweep deletes once nobody watches it. A webhook watcher drops
// what it held, and its secret is destroyed, so its URL answers 404 from
// then on whatever the secret store says.
func (s *Service) DeleteWatcher(ctx context.Context, who Who, ref Ref) error {
	now := s.now()
	var hooked *db.Watcher
	_, err := s.changeWatcher(ctx, who, ref, func(q *db.Queries, row *db.Watcher) error {
		var err error
		hooked, err = deleteWatcherRow(ctx, q, row, now)
		return err
	})
	if err != nil {
		return err
	}
	s.destroySecret(ctx, hooked)
	return nil
}

// deleteWatcherRow marks a watcher deleted, drops what an agent asked of it
// and closes its conversation. A webhook watcher lets go of what it held and
// is returned, for its secret to be destroyed once this commits.
func deleteWatcherRow(ctx context.Context, q *db.Queries, row *db.Watcher, now time.Time) (*db.Watcher, error) {
	row.Status, row.PausedReason, row.NextCheckAt, row.DeletedAt = Deleted, nil, nil, &now
	row.TargetID = nil
	waitingOnWatcher(row).drop()
	if err := q.CloseTriggerSession(ctx, db.CloseTriggerSessionParams{WatcherID: &row.ID}); err != nil {
		return nil, fmt.Errorf("close the watcher's conversation: %w", err)
	}
	if row.Source != SourceWebhook {
		return nil, nil
	}
	if err := q.LetGoOfHeldDeliveries(ctx, row.ID); err != nil {
		return nil, fmt.Errorf("drop what the watcher held: %w", err)
	}
	return row, nil
}

// destroySecret destroys a deleted webhook watcher's secret, if there is one. Where its
// delete is not saved yet that waits: were it undone, the watcher would be there without it.
func (s *Service) destroySecret(ctx context.Context, hooked *db.Watcher) {
	if hooked == nil {
		return
	}
	if s.gone != nil {
		*s.gone = append(*s.gone, hooked)
		return
	}
	if err := s.secrets.Delete(ctx, secretPath(hooked)); err != nil && !errors.Is(err, secrets.ErrNotFound) {
		s.logger.WarnContext(ctx, "A deleted webhook watcher's secret was not destroyed; its URL answers 404 all the same",
			"watcher_id", hooked.ID, "error", err)
	}
}

// TakeOverWatcher gives a paused watcher whose maker cannot resume it to the
// admin asking, as with a schedule. It stays paused until they resume it. A
// webhook watcher gets a new secret, shown once: the one its old maker held
// would otherwise sign what now runs as the admin.
func (s *Service) TakeOverWatcher(ctx context.Context, who Who, ref Ref) (WatcherView, error) {
	if !who.Manage {
		return WatcherView{}, refuse(Forbidden, "taking over a watcher takes schedule:manage")
	}
	var secret string
	id, err := s.changeWatcher(ctx, who, ref, func(q *db.Queries, row *db.Watcher) error {
		if err := takeOver(ctx, q, who, watcherOf(row)); err != nil {
			return err
		}
		row.CreatedBy = &who.User
		row.PausedReason = takenReason(row.PausedReason, row.AgentID)
		// What an agent asked of the old maker is not the new one's to confirm.
		waitingOnWatcher(row).drop()
		if err := q.SetWatcherSessionUser(ctx, db.SetWatcherSessionUserParams{UserID: who.User, WatcherID: row.ID}); err != nil {
			return fmt.Errorf("hand over the watcher's conversation: %w", err)
		}
		if row.Source != SourceWebhook {
			return nil
		}
		// Before the watcher is saved, so a failure leaves the safe side:
		// should the save or the commit fail, the old maker's secret has
		// stopped working all the same, and the new one is never shown, so
		// the admin makes another with a roll.
		secret = newSecret()
		return s.putSecret(ctx, row, secret)
	})
	if err != nil {
		return WatcherView{}, err
	}
	v, err := s.watcherView(ctx, who, id)
	if err != nil {
		return WatcherView{}, err
	}
	v.Secret = secret
	return v, nil
}

// WatcherNews is what the caller has not yet seen of their own watchers.
func (s *Service) WatcherNews(ctx context.Context, who Who, limit int32) ([]db.ListWatcherNewsRow, error) {
	rows, err := s.store.ListWatcherNews(ctx, db.ListWatcherNewsParams{TeamID: who.Team, Maker: who.User, PageSize: limit})
	if err != nil {
		return nil, fmt.Errorf("list the news of your watchers: %w", err)
	}
	return rows, nil
}

// WatcherSeen marks what a watcher of the caller's did as seen.
func (s *Service) WatcherSeen(ctx context.Context, who Who, watcher uuid.UUID) error {
	if _, err := s.store.MarkWatcherSeen(ctx, db.MarkWatcherSeenParams{WatcherID: watcher, TeamID: who.Team, Maker: who.User}); err != nil {
		return fmt.Errorf("mark the watcher seen: %w", err)
	}
	return nil
}

func (s *Service) resolveWatcher(ctx context.Context, who Who, ref Ref) (uuid.UUID, error) {
	if ref.ID != uuid.Nil {
		return ref.ID, nil
	}
	id, err := s.store.WatcherIDByName(ctx, db.WatcherIDByNameParams{TeamID: who.Team, Maker: who.User, Name: ref.Name})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, refuse(NotFound, "you have no watcher named %q", ref.Name)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("find the watcher %q: %w", ref.Name, err)
	}
	return id, nil
}

// changeWatcher locks a watcher the caller may act on, lets fn change it, and
// saves it whole, in one transaction.
func (s *Service) changeWatcher(ctx context.Context, who Who, ref Ref, fn func(*db.Queries, *db.Watcher) error) (uuid.UUID, error) {
	id, err := s.resolveWatcher(ctx, who, ref)
	if err != nil {
		return uuid.Nil, err
	}
	err = s.store.InTx(ctx, func(q *db.Queries) error {
		row, err := q.LockWatcher(ctx, db.LockWatcherParams{ID: id, TeamID: who.Team})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, "no such watcher")
		}
		if err != nil {
			return fmt.Errorf("lock the watcher: %w", err)
		}
		if !who.Manage && !madeBy(who, row.CreatedBy) {
			return refuse(NotFound, "no such watcher")
		}
		if err := fn(q, &row); err != nil {
			return err
		}
		if _, err := q.SaveWatcher(ctx, saveWatcherOf(row)); err != nil {
			return watcherNameTaken(err, row.Name)
		}
		return nil
	})
	return id, err
}

func (s *Service) watcherView(ctx context.Context, who Who, id uuid.UUID) (WatcherView, error) {
	r, err := s.store.GetWatcherView(ctx, db.GetWatcherViewParams{ID: id, TeamID: who.Team})
	if errors.Is(err, pgx.ErrNoRows) {
		return WatcherView{}, refuse(NotFound, "no such watcher")
	}
	if err != nil {
		return WatcherView{}, fmt.Errorf("read the watcher: %w", err)
	}
	if !who.Manage && !madeBy(who, r.Watcher.CreatedBy) {
		return WatcherView{}, refuse(NotFound, "no such watcher")
	}
	v := watcherViewOf(db.ListWatcherViewsRow(r))
	if v.hold, err = s.holdOf(ctx, watcherOf(&v.Watcher)); err != nil {
		return WatcherView{}, err
	}
	return v, nil
}

// watcherViewOf is a watcher as its view query reads it.
func watcherViewOf(r db.ListWatcherViewsRow) WatcherView {
	return WatcherView{
		Watcher: r.Watcher, AgentName: r.AgentName, SessionID: r.SessionID, EarlierSessionID: r.EarlierSessionID, SessionChannelID: r.SessionChannelID,
		URL: r.Url, LastOutcome: r.LastOutcome, LastCheckedAt: r.LastCheckedAt,
	}
}

// madeBy is a trigger the caller made.
func madeBy(who Who, maker *uuid.UUID) bool {
	return maker != nil && *maker == who.User
}

func watcherNameTaken(err error, name string) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" && pg.ConstraintName == "watchers_name_key" {
		return refuse(Conflict, "you already have a watcher named %q", name)
	}
	return fmt.Errorf("save the watcher: %w", err)
}

func saveWatcherOf(r db.Watcher) db.SaveWatcherParams {
	state := r.State
	if len(state) == 0 {
		state = []byte("{}")
	}
	return db.SaveWatcherParams{
		ID: r.ID, CreatedBy: r.CreatedBy, AgentID: r.AgentID, Name: r.Name, Objective: r.Objective,
		TargetID: r.TargetID, Selector: r.Selector, EverySeconds: r.EverySeconds, CooldownSeconds: r.CooldownSeconds,
		State: state, Status: r.Status, PausedReason: r.PausedReason, DeletedAt: r.DeletedAt,
		NextCheckAt: r.NextCheckAt, LastRunAt: r.LastRunAt, ConsecutiveFailures: r.ConsecutiveFailures,
		ProposedRun: r.ProposedRun, ProposedIn: r.ProposedIn, ProposedAt: r.ProposedAt,
		Pending: r.Pending, PendingRun: r.PendingRun, PendingIn: r.PendingIn, PendingAt: r.PendingAt, YesCode: r.YesCode,
	}
}

// stateOf is what a watcher saw last, or nothing for one never checked.
func stateOf(row db.Watcher) (watch.State, error) {
	var st watch.State
	if len(row.State) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(row.State, &st); err != nil {
		return st, fmt.Errorf("read watcher %s's state: %w", row.ID, err)
	}
	return st, nil
}
