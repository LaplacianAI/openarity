// Package triggers is what starts a run when nobody asked just then: a
// schedule, on the clock. Its rules are written once here, for the routes, an
// agent's tools and the jobs alike: who may make one, the team's limits, the
// minimum interval, where it answers, and confirming one an agent proposed.
//
// A schedule runs as the person who made it, with their permissions when it
// fires: in the chat it answers in, in that chat's own conversation, or in a
// conversation of its own (on the dashboard, or at a Slack channel's top
// level). It is never deleted: a delete marks it so and closes its own
// conversation, which stays with its runs for review.
package triggers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// runWrite is what a fire needs its maker to still hold.
const (
	runWrite     = "run:write"
	channelWrite = "channel:write"
)

const (
	// proposalLife is how long an agent's proposal waits to be confirmed.
	proposalLife = time.Hour
	// keepFires is how many fires each schedule keeps.
	keepFires = 200
)

// The team's limits when it never saved its own (D7).
const (
	defaultTimezone          = "UTC"
	defaultMinInterval       = 60
	defaultPerMember         = 20
	defaultPerTeam           = 20
	defaultFiresPerHour      = 20
	defaultAgentsMaySchedule = true
)

// What a refusal is, as the routes answer it.
type Kind int

const (
	// Invalid is a request that cannot be saved as asked.
	Invalid Kind = iota + 1
	// NotFound is none the caller may see.
	NotFound
	// Conflict is one whose state does not allow it: a name taken, one already
	// paused, a run still working.
	Conflict
	// Limit is a team limit reached.
	Limit
	// Forbidden is one the caller may see but not change.
	Forbidden
	// Unauthorized is a webhook delivery whose signature does not match.
	Unauthorized
	// Unavailable is the secret store, or a platform, not answering: try again.
	Unavailable
)

// An Error is a refusal said for a person: the routes pass it on as it is,
// and so will an agent's tools.
type Error struct {
	Kind Kind
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

func refuse(k Kind, format string, args ...any) error {
	return &Error{Kind: k, Msg: fmt.Sprintf(format, args...)}
}

// KindOf is the refusal err is, or zero for a failure.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return 0
}

// Who is the caller: a member of a team, whether they hold schedule:manage,
// which reaches everyone's, and whether they hold channel:write, which a
// schedule posting at a channel's top level takes.
type Who struct {
	Team, User   uuid.UUID
	Manage       bool
	ChannelWrite bool
}

// Origin is the run whose tool call this is. Zero is a person on the
// dashboard or with oa.
type Origin struct {
	Run, Session uuid.UUID
	// Message is the yes itself, where the brain takes it as it comes and no run does.
	Message uuid.UUID
}

func (o Origin) viaTool() bool { return o.Run != uuid.Nil }

// inChat is whether it was said in a chat, which holds it to who was asked there.
func (o Origin) inChat() bool { return o.viaTool() || o.Message != uuid.Nil }

// Enqueuer hands a created run to the workers. A lost enqueue is started by
// the runtime's sweep.
type Enqueuer interface {
	Enqueue(ctx context.Context, runID uuid.UUID) error
}

// Store is what the rules read and write. Everything that decides is done in
// one transaction.
type Store interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	GetScheduleView(ctx context.Context, arg db.GetScheduleViewParams) (db.GetScheduleViewRow, error)
	ListScheduleViews(ctx context.Context, arg db.ListScheduleViewsParams) ([]db.ListScheduleViewsRow, error)
	ListScheduleFires(ctx context.Context, arg db.ListScheduleFiresParams) ([]db.ScheduleFire, error)
	ListScheduleNews(ctx context.Context, arg db.ListScheduleNewsParams) ([]db.ListScheduleNewsRow, error)
	MarkScheduleSeen(ctx context.Context, arg db.MarkScheduleSeenParams) (int64, error)
	ScheduleIDByName(ctx context.Context, arg db.ScheduleIDByNameParams) (uuid.UUID, error)
	ScheduleIDsByYesCode(ctx context.Context, arg db.ScheduleIDsByYesCodeParams) ([]uuid.UUID, error)
	ListTargetChats(ctx context.Context, arg db.ListTargetChatsParams) ([]db.ListTargetChatsRow, error)
	ListTargetGroups(ctx context.Context, arg db.ListTargetGroupsParams) ([]db.ListTargetGroupsRow, error)
	ListSenderChannels(ctx context.Context, arg db.ListSenderChannelsParams) ([]db.ListSenderChannelsRow, error)
	ListChannelsOn(ctx context.Context, arg db.ListChannelsOnParams) ([]db.ListChannelsOnRow, error)
	GetAgent(ctx context.Context, id uuid.UUID) (db.Agent, error)
	ListAgentVoices(ctx context.Context, arg db.ListAgentVoicesParams) ([]db.ListAgentVoicesRow, error)
	ListSessionsWithAgent(ctx context.Context, arg db.ListSessionsWithAgentParams) ([]uuid.UUID, error)
	GetTriggerPlace(ctx context.Context, arg db.GetTriggerPlaceParams) (db.GetTriggerPlaceRow, error)
	ListPlaceBots(ctx context.Context, arg db.ListPlaceBotsParams) ([]uuid.UUID, error)
	GetWatcherView(ctx context.Context, arg db.GetWatcherViewParams) (db.GetWatcherViewRow, error)
	ListWatcherViews(ctx context.Context, arg db.ListWatcherViewsParams) ([]db.ListWatcherViewsRow, error)
	ListWatcherChecks(ctx context.Context, arg db.ListWatcherChecksParams) ([]db.WatcherCheck, error)
	ListWatcherNews(ctx context.Context, arg db.ListWatcherNewsParams) ([]db.ListWatcherNewsRow, error)
	MarkWatcherSeen(ctx context.Context, arg db.MarkWatcherSeenParams) (int64, error)
	WatcherIDByName(ctx context.Context, arg db.WatcherIDByNameParams) (uuid.UUID, error)
	WatcherIDsByYesCode(ctx context.Context, arg db.WatcherIDsByYesCodeParams) ([]uuid.UUID, error)
	WatcherByHook(ctx context.Context, hookID *string) (db.Watcher, error)
	GetLinkedDevice(ctx context.Context, arg db.GetLinkedDeviceParams) (db.GetLinkedDeviceRow, error)
	ListDeviceSchedules(ctx context.Context, device uuid.UUID) ([]db.ListDeviceSchedulesRow, error)
	ListDeviceWatchers(ctx context.Context, device uuid.UUID) ([]db.ListDeviceWatchersRow, error)
	RunCalledOtherThan(ctx context.Context, arg db.RunCalledOtherThanParams) (bool, error)
}

// Service applies the rules. now is the clock; tests set it.
type Service struct {
	store   Store
	runs    Enqueuer
	chats   Chats
	secrets Secrets
	logger  *slog.Logger
	now     func() time.Time
	// whole is that an ask which is confirmed and cannot be done waits on, as if nobody had
	// confirmed it (within).
	whole bool
	// gone are the webhook watchers deleted in a transaction that somebody else has open,
	// whose secrets are destroyed once that is saved (within); nil destroys each at once.
	gone *[]*db.Watcher
}

// NewService is the rules over a store, handing the runs it starts to runs.
func NewService(s Store, runs Enqueuer, logger *slog.Logger) *Service {
	return &Service{store: s, runs: runs, chats: noChats{}, secrets: noSecrets{}, logger: logger, now: time.Now}
}

// within is the service in a transaction that somebody else has open: what it does is
// saved with that, or not at all. The runs that it starts go to runs, and the watchers whose
// secret is to be destroyed to gone, for whoever commits to see to after.
func (s *Service) within(q *db.Queries, runs Enqueuer, gone *[]*db.Watcher) *Service {
	in := *s
	in.store, in.runs, in.gone, in.whole = joined{q}, runs, gone, true
	return &in
}

type joined struct{ *db.Queries }

// joinedMark is the mark that each InTx of a joined store goes back to. One within another
// has a mark of its own by the same name, and a name is the last one's.
const joinedMark = "joined"

// InTx undoes what fn did where it fails, and no more: whoever has the transaction open can
// go on with it. Without the mark one failed statement would end all of it.
func (j joined) InTx(ctx context.Context, fn func(*db.Queries) error) error {
	if err := j.Savepoint(ctx, joinedMark); err != nil {
		return fmt.Errorf("mark an open transaction: %w", err)
	}
	err := fn(j.Queries)
	if err != nil {
		if back := j.RollbackToSavepoint(ctx, joinedMark); back != nil {
			return fmt.Errorf("go back in an open transaction after %q: %w", err.Error(), back) // err is not wrapped: this is no refusal
		}
	}
	if done := j.ReleaseSavepoint(ctx, joinedMark); done != nil {
		return fmt.Errorf("let go of a mark in an open transaction: %w", done)
	}
	return err
}

// WithChats lets schedules answer in chats, channels and direct
// conversations, looked up on their platforms through chats. Without it a
// schedule answers only in its own conversation.
func (s *Service) WithChats(chats Chats) *Service {
	s.chats = chats
	return s
}

// mayRun refuses a maker who may not start runs in the team: a schedule runs
// as them, so it would only pause itself at its first fire.
func mayRun(ctx context.Context, q *db.Queries, team, user uuid.UUID, k Kind, msg string) error {
	may, err := q.MemberMay(ctx, db.MemberMayParams{TeamID: team, UserID: user, Action: runWrite})
	if err != nil {
		return fmt.Errorf("check the maker may start runs: %w", err)
	}
	if !may {
		return refuse(k, "%s", msg)
	}
	return nil
}

// Limits are a team's settings for schedules and watchers.
type Limits struct {
	AgentsMaySchedule bool
	Timezone          string
	MinInterval       time.Duration
	PerMember         int
	PerTeam           int
	FiresPerHour      int
}

// LimitsOf is a team's limits from its settings row; a team that never saved
// has the defaults.
func LimitsOf(row db.TeamSetting, err error) (Limits, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return Limits{
			AgentsMaySchedule: defaultAgentsMaySchedule, Timezone: defaultTimezone,
			MinInterval: defaultMinInterval * time.Minute, PerMember: defaultPerMember,
			PerTeam: defaultPerTeam, FiresPerHour: defaultFiresPerHour,
		}, nil
	}
	if err != nil {
		return Limits{}, fmt.Errorf("read the team's settings: %w", err)
	}
	return Limits{
		AgentsMaySchedule: row.AgentsMaySchedule, Timezone: row.Timezone,
		MinInterval: time.Duration(row.ScheduleMinIntervalMinutes) * time.Minute,
		PerMember:   int(row.SchedulesPerMember), PerTeam: int(row.SchedulesPerTeam),
		FiresPerHour: int(row.FiresPerHour),
	}, nil
}

func (s *Service) limits(ctx context.Context, team uuid.UUID) (Limits, error) {
	row, err := s.store.GetTeamSettings(ctx, team)
	return LimitsOf(row, err)
}

// underLimits counts the team's and the maker's live schedules and watchers,
// holding the team's trigger lock so a second create waits for this one's
// count.
func underLimits(ctx context.Context, q *db.Queries, team, maker uuid.UUID, l Limits) error {
	if err := q.LockTeamTriggers(ctx, team); err != nil {
		return fmt.Errorf("take the team's trigger lock: %w", err)
	}
	n, err := q.CountLiveTriggers(ctx, db.CountLiveTriggersParams{TeamID: team, Maker: maker})
	if err != nil {
		return fmt.Errorf("count the team's schedules: %w", err)
	}
	if int(n.Maker) >= l.PerMember && l.PerMember == l.PerTeam { // one person may have no more than the team
		return refuse(Limit, "you already have %d schedules and watchers, which is this team's limit, per person and for all; an admin can raise both in Team settings, or delete one", n.Maker)
	}
	if int(n.Maker) >= l.PerMember {
		return refuse(Limit, "you already have %d schedules and watchers, which is this team's limit per person; an admin can raise it in Team settings, or delete one", n.Maker)
	}
	if int(n.Team) >= l.PerTeam {
		return refuse(Limit, "this team already has %d schedules and watchers, which is its limit; an admin can raise it in Team settings", n.Team)
	}
	return nil
}

func ptr[T any](v T) *T { return &v }
