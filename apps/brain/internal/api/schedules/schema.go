package schedules

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
)

// whenBody is a time rule on the wire: one of at, every_seconds or cron, by
// kind.
type whenBody struct {
	Kind         string     `json:"kind"`
	At           *time.Time `json:"at,omitempty"`
	EverySeconds *int64     `json:"every_seconds,omitempty"`
	Cron         *string    `json:"cron,omitempty"`
}

// target is where a schedule answers, as it is shown: own, chat, channel or
// direct, with how the place was shown when it was picked.
type target struct {
	Kind      string     `json:"kind"`
	Label     string     `json:"label,omitempty"`
	ChannelID *uuid.UUID `json:"channel_id,omitempty"`
}

// pick is a place as the picker hands it back on create: what a listed place
// carried, sent back as it was. own needs nothing.
type pick struct {
	Kind      string     `json:"kind"`
	SessionID *uuid.UUID `json:"session_id,omitempty"`
	ChannelID *uuid.UUID `json:"channel_id,omitempty"`
	Ref       string     `json:"ref,omitempty"`
}

func (p pick) target() triggers.Target {
	t := triggers.Target{Kind: p.Kind, Ref: p.Ref}
	if p.SessionID != nil {
		t.SessionID = *p.SessionID
	}
	if p.ChannelID != nil {
		t.ChannelID = *p.ChannelID
	}
	return t
}

func pickOf(t triggers.Target) pick {
	p := pick{Kind: t.Kind, Ref: t.Ref}
	if t.SessionID != uuid.Nil {
		p.SessionID = &t.SessionID
	}
	if t.ChannelID != uuid.Nil {
		p.ChannelID = &t.ChannelID
	}
	return p
}

// place is one place the caller may pick, or see and not pick.
type place struct {
	Kind      string     `json:"kind"`
	Label     string     `json:"label"`
	Detail    string     `json:"detail"`
	Channel   placeOn    `json:"channel"`
	At        *time.Time `json:"at,omitempty"`
	Available bool       `json:"available"`
	Reason    *string    `json:"reason,omitempty"`
	Target    pick       `json:"target"`
}

type placeOn struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Provider string    `json:"provider"`
}

type placeProblem struct {
	ChannelID uuid.UUID `json:"channel_id"`
	Provider  string    `json:"provider"`
	Message   string    `json:"message"`
}

type placePage struct {
	Items      []place        `json:"items"`
	NextCursor string         `json:"next_cursor,omitempty"`
	Problems   []placeProblem `json:"problems"`
}

func placeOf(it triggers.TargetItem) place {
	p := place{
		Kind: it.Kind, Label: it.Label, Detail: it.Detail, At: it.At, Available: it.Available,
		Channel: placeOn{ID: it.ChannelID, Name: it.ChannelName, Provider: it.Provider}, Target: pickOf(it.Target),
	}
	if it.Reason != "" {
		p.Reason = &it.Reason
	}
	return p
}

type schedule struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Objective string    `json:"objective"`
	When      whenBody  `json:"when"`
	Timezone  string    `json:"timezone"`
	// AgentID and AgentName are the agent it runs, absent for none: one
	// deleted, or never chosen.
	AgentID   *uuid.UUID `json:"agent_id,omitempty"`
	AgentName string     `json:"agent_name,omitempty"`
	Target    target     `json:"target"`
	SessionID uuid.UUID  `json:"session_id"`
	// EarlierSessionID is its own conversation, while it still holds runs
	// from before they ran in its chat (those not moved into it).
	EarlierSessionID  *uuid.UUID  `json:"earlier_session_id,omitempty"`
	Status            string      `json:"status"`
	PausedReason      *string     `json:"paused_reason,omitempty"`
	MakerCannotResume bool        `json:"maker_cannot_resume,omitempty"`
	CanTakeOver       bool        `json:"can_take_over,omitempty"`
	NextFireAt        *time.Time  `json:"next_fire_at,omitempty"`
	Upcoming          []time.Time `json:"upcoming"`
	LastFiredAt       *time.Time  `json:"last_fired_at,omitempty"`
	LastOutcome       *string     `json:"last_outcome,omitempty"`
	CreatedBy         *uuid.UUID  `json:"created_by,omitempty"`
	CreatedAt         time.Time   `json:"created_at"`
	UpdatedAt         time.Time   `json:"updated_at"`
	// WaitingChange is an agent's change waiting for its maker's yes.
	WaitingChange *waitingChange `json:"waiting_change,omitempty"`
}

// waitingChange is what an agent's change sets, said for a person, and when
// it was proposed. Confirming the schedule or watcher applies it.
type waitingChange struct {
	Says  string    `json:"says"`
	Since time.Time `json:"since"`
}

func waitingOf(says string, since *time.Time) *waitingChange {
	if says == "" || since == nil {
		return nil
	}
	return &waitingChange{Says: says, Since: *since}
}

func view(v triggers.ScheduleView) schedule {
	out := schedule{
		ID: v.ID, Name: v.Name, Objective: v.Objective, When: whenOf(v.Schedule), Timezone: v.Timezone,
		AgentID: v.AgentID, AgentName: v.AgentName, Target: targetOf(v), SessionID: v.SessionID, EarlierSessionID: v.EarlierSessionID,
		Status:       v.Status,
		PausedReason: v.PausedReason, MakerCannotResume: v.MakerCannotResume, CanTakeOver: v.CanTakeOver, NextFireAt: v.NextFireAt, Upcoming: v.Upcoming,
		LastFiredAt: v.LastFiredAt, CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt,
	}
	if out.Upcoming == nil {
		out.Upcoming = []time.Time{}
	}
	if v.LastOutcome != "" {
		out.LastOutcome = &v.LastOutcome
	}
	out.WaitingChange = waitingOf(v.WaitingChange())
	return out
}

func whenOf(s db.Schedule) whenBody {
	w := whenBody{Kind: s.Kind}
	switch s.Kind {
	case "at":
		if at, err := time.Parse(time.RFC3339, s.Rule); err == nil {
			w.At = &at
		}
	case "every":
		if secs, err := strconv.ParseInt(s.Rule, 10, 64); err == nil {
			w.EverySeconds = &secs
		}
	case "cron":
		w.Cron = &s.Rule
	}
	return w
}

// goneHub is hub, which said the team's hub ran one until each named its
// agent. A client from before still sends it, and is told what to send.
type goneHub struct {
	Hub json.RawMessage `json:"hub"`
}

// sent is whether hub was, having refused it.
func (g goneHub) sent(w http.ResponseWriter) bool {
	if g.Hub == nil {
		return false
	}
	http.Error(w, "hub is no longer taken: name the agent that runs it, with agent_id", http.StatusBadRequest)
	return true
}

type createRequest struct {
	goneHub
	Name      string    `json:"name"`
	Objective string    `json:"objective"`
	When      whenBody  `json:"when"`
	Timezone  string    `json:"timezone"`
	AgentID   uuid.UUID `json:"agent_id"`
	Target    *pick     `json:"target"`
}

// updateRequest changes what it names. status pauses or resumes.
type updateRequest struct {
	goneHub
	Name      *string    `json:"name"`
	Objective *string    `json:"objective"`
	When      *whenBody  `json:"when"`
	Timezone  *string    `json:"timezone"`
	AgentID   *uuid.UUID `json:"agent_id"`
	Status    *string    `json:"status"`
}

type previewRequest struct {
	When     whenBody `json:"when"`
	Timezone string   `json:"timezone"`
}

type preview struct {
	Timezone string      `json:"timezone"`
	Upcoming []time.Time `json:"upcoming"`
}

type fire struct {
	ScheduledFor time.Time  `json:"scheduled_for"`
	FiredAt      time.Time  `json:"fired_at"`
	Outcome      string     `json:"outcome"`
	RunID        *uuid.UUID `json:"run_id,omitempty"`
}

type ranNow struct {
	RunID uuid.UUID `json:"run_id"`
}

// newsItem is a schedule's fire or a watcher's check: which one says, and
// fired_at is when it happened.
type newsItem struct {
	ScheduleID   *uuid.UUID `json:"schedule_id,omitempty"`
	WatcherID    *uuid.UUID `json:"watcher_id,omitempty"`
	Name         string     `json:"name"`
	SessionID    uuid.UUID  `json:"session_id"`
	ScheduledFor *time.Time `json:"scheduled_for,omitempty"`
	FiredAt      time.Time  `json:"fired_at"`
	Outcome      string     `json:"outcome"`
	RunID        *uuid.UUID `json:"run_id,omitempty"`
}

type news struct {
	Items []newsItem `json:"items"`
	Count int        `json:"count"`
	// More is news beyond what one page shows.
	More bool `json:"more"`
}

type seenRequest struct {
	ScheduleID *uuid.UUID `json:"schedule_id"`
	WatcherID  *uuid.UUID `json:"watcher_id"`
}

type settings struct {
	AgentsMaySchedule          bool   `json:"agents_may_schedule"`
	Timezone                   string `json:"timezone"`
	ScheduleMinIntervalMinutes int32  `json:"schedule_min_interval_minutes"`
	SchedulesPerMember         int32  `json:"schedules_per_member"`
	SchedulesPerTeam           int32  `json:"schedules_per_team"`
	FiresPerHour               int32  `json:"fires_per_hour"`
}

type listCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}

type fireCursor struct {
	Before time.Time `json:"b"`
}

func targetOf(v triggers.ScheduleView) target {
	t := target{Kind: v.Target, Label: v.TargetLabel}
	if v.Target != triggers.TargetOwn {
		t.ChannelID = v.SessionChannelID
	}
	return t
}
