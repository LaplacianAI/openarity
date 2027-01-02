// Package memory is what a team's agents remember: the rules every write is
// held to, in one transaction, and the blocks a run's prompt carries.
//
// A row is only ever real. An edit is a new row that replaces the old one,
// kept as replaced; a drop keeps the row as dropped. A person's own memory is
// theirs: it is deleted rather than kept, edits included.
package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// Scope is whose a memory is.
type Scope string

const (
	Agent        Scope = "agent"
	Team         Scope = "team"
	Conversation Scope = "conversation"
	User         Scope = "user"
	// About is what is known of one person or bot in one chat: used in that
	// chat alone, in the list of who is there.
	About Scope = "about"
)

// MaxAbout is the most memories kept of one person in one chat, and
// MaxAboutChars the longest of them: each is a phrase beside a name, and one
// that did not fit there would be cut to say something else.
const (
	MaxAbout      = 20
	MaxAboutChars = 200
)

// Status is where a memory is in its chain.
const (
	Active   = "active"
	Replaced = "replaced"
	Dropped  = "dropped"
)

// WriteAction is the permission writing a memory takes: the team's, a
// conversation's, or one's own, by hand or by asking an agent. A guest has
// none, so keeps no memory of their own.
const WriteAction = "memory:write"

// ReadAction is the permission reading any of them takes, but one's own.
const ReadAction = "memory:read"

// notAMember is why nothing more is written to the own memory of someone who
// has left the team.
const notAMember = "this person is no longer a member of the team"

// MayNotKeep is why someone without WriteAction keeps no memory of their own
// when an agent asks for one.
const MayNotKeep = "this person may not keep memories of their own (" + WriteAction + ")"

// OnlyOfThemselves is why someone without WriteAction teaches an agent nothing
// about another person in the chat.
const OnlyOfThemselves = "this person may say only what they do themselves, not what someone else does (" + WriteAction + ")"

// Members reads what a member of a team may do.
type Members interface {
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
}

// MaySay is whether by may teach agents what of does, of being the account
// that person is, nil for one with none: someone who may keep memories, of
// anyone; anyone else, of themselves alone (OnlyOfThemselves).
func MaySay(ctx context.Context, r Members, team, by uuid.UUID, of *uuid.UUID) (bool, error) {
	if of != nil && *of == by {
		return true, nil
	}
	may, err := r.MemberMay(ctx, db.MemberMayParams{TeamID: team, UserID: by, Action: WriteAction})
	if err != nil {
		return false, fmt.Errorf("reading whether they may teach the team's agents: %w", err)
	}
	return may, nil
}

// HasModel is whether a model setting names one to call: a name and the
// tokens it may write.
func HasModel(name *string, maxTokens *int32) bool { return name != nil && maxTokens != nil }

// Where a memory came from.
const (
	// SourcePerson is a memory written by hand.
	SourcePerson = "person"
	// SourceRun is one a run asked for, kept as asked or approved by a person.
	SourceRun = "run"
	// SourceFound is one found by reading a conversation its person had, and
	// kept once they said yes.
	SourceFound = "extractor"
)

// Origin is who a write is from: the person who made it, and the run it
// came from when a run asked for it.
type Origin struct {
	By      uuid.UUID
	Source  string
	FromRun *uuid.UUID
	// OfSelf is that By was, when they said it, who it is about. One who still
	// is needs no saying.
	OfSelf bool
}

// ByHand is a person's own write.
func ByHand(by uuid.UUID) Origin { return Origin{By: by, Source: SourcePerson} }

// ParseScope reads a scope from outside.
func ParseScope(s string) (Scope, bool) {
	switch sc := Scope(s); sc {
	case Agent, Team, Conversation, User, About:
		return sc, true
	default:
		return "", false
	}
}

// Owner is the one a memory belongs to: the team, or an agent, a group
// conversation, a person in the team, or someone in one of its chats
// (chat_people), by its scope.
type Owner struct {
	Scope     Scope
	AgentID   uuid.UUID
	SessionID uuid.UUID
	UserID    uuid.UUID
	PersonID  uuid.UUID
}

// OwnerOf is the owner a stored memory names.
func OwnerOf(m db.Memory) Owner {
	o := Owner{Scope: Scope(m.Scope)}
	if m.AgentID != nil {
		o.AgentID = *m.AgentID
	}
	if m.SessionID != nil {
		o.SessionID = *m.SessionID
	}
	if m.UserID != nil {
		o.UserID = *m.UserID
	}
	if m.PersonID != nil {
		o.PersonID = *m.PersonID
	}
	return o
}

// OwnerIDs are an owner's columns, by name so that no two can be swapped.
type OwnerIDs struct{ Agent, Session, User, Person *uuid.UUID }

// IDs are the owner's columns: the one its scope uses, the rest null.
func (o Owner) IDs() OwnerIDs {
	switch o.Scope {
	case Agent:
		return OwnerIDs{Agent: &o.AgentID}
	case Conversation:
		return OwnerIDs{Session: &o.SessionID}
	case User:
		return OwnerIDs{User: &o.UserID}
	case About:
		return OwnerIDs{Person: &o.PersonID}
	case Team:
		return OwnerIDs{}
	default:
		return OwnerIDs{}
	}
}

// Draft is a memory as a person writes it.
type Draft struct {
	Text   string
	Always bool
	// ValidUntil is the last day the memory holds, or nil for none.
	ValidUntil *time.Time
}

// DraftOf is a stored memory as a draft, for an edit that changes part of it.
func DraftOf(m db.Memory) Draft {
	d := Draft{Text: m.Text, Always: m.Always}
	if m.ValidUntil.Valid {
		t := m.ValidUntil.Time
		d.ValidUntil = &t
	}
	return d
}

// Kind is why a write was refused.
type Kind int

const (
	// Invalid is a memory that cannot be kept as written.
	Invalid Kind = iota + 1
	// NotFound is a memory or an owner not in the team.
	NotFound
	// Conflict is a memory whose state does not allow the change.
	Conflict
	// Limit is an owner's count or always block full.
	Limit
	// Off is memory, or a person's memory, switched off for the team.
	Off
)

// Error is a write refused, with a reason a person can act on.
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

// Settings are a team's memory settings.
type Settings struct {
	On          bool
	User        bool
	MaxChars    int
	AlwaysBytes int
	MaxPerOwner int
}

// The columns' defaults, which a team that never saved its settings has.
const (
	DefaultMaxChars    = 500
	DefaultAlwaysBytes = 2048
	DefaultMaxPerOwner = 200
)

// DefaultSettings are a team's before it saves any.
func DefaultSettings() Settings {
	return Settings{On: true, User: true, MaxChars: DefaultMaxChars, AlwaysBytes: DefaultAlwaysBytes, MaxPerOwner: DefaultMaxPerOwner}
}

// SettingsOf reads a team's stored settings.
func SettingsOf(row db.TeamSetting) Settings {
	return Settings{
		On:          row.Memory,
		User:        row.MemoryUser,
		MaxChars:    int(row.MemoryMaxChars),
		AlwaysBytes: int(row.MemoryAlwaysBytes),
		MaxPerOwner: int(row.MemoryMaxPerOwner),
	}
}

// Store is what the rules read and write.
type Store interface {
	InTx(ctx context.Context, fn func(*db.Queries) error) error
}

// Service applies the rules. now is the clock; tests set it.
type Service struct {
	store Store
	now   func() time.Time
}

// New is the service over store.
func New(store Store) *Service {
	return &Service{store: store, now: time.Now}
}

// WithClock is the service on another clock, for tests.
func (s *Service) WithClock(now func() time.Time) *Service {
	c := *s
	c.now = now
	return &c
}

// Add keeps a new memory for o, written by a person.
func (s *Service) Add(ctx context.Context, team uuid.UUID, o Owner, d Draft, by uuid.UUID) (db.Memory, error) {
	var out db.Memory
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		var err error
		out, err = s.AddIn(ctx, q, team, o, d, ByHand(by))
		return err
	})
	return out, err
}

// CheckOwner refuses an owner the team does not have, as adding to it would.
// It is meant for team, agent and conversation owners.
func (s *Service) CheckOwner(ctx context.Context, team uuid.UUID, o Owner) error {
	return s.store.InTx(ctx, func(q *db.Queries) error {
		return ownerIn(ctx, q, team, o)
	})
}

// AddIn is Add in the caller's transaction, from whoever from says.
func (s *Service) AddIn(ctx context.Context, q *db.Queries, team uuid.UUID, o Owner, d Draft, from Origin) (db.Memory, error) {
	set, err := settings(ctx, q, team)
	if err != nil {
		return db.Memory{}, err
	}
	if err := writable(set, o.Scope); err != nil {
		return db.Memory{}, err
	}
	if err := ownerIn(ctx, q, team, o); err != nil {
		return db.Memory{}, err
	}
	text, until, err := s.check(set, o.Scope, d)
	if err != nil {
		return db.Memory{}, err
	}
	if err := s.fits(ctx, q, team, o, set, d.Always, text, nil); err != nil {
		return db.Memory{}, err
	}
	return insert(ctx, q, team, o, text, d.Always, until, nil, from)
}

// Edit replaces an active memory with what d says: a new row, the old one kept
// as replaced; a person's own memory is replaced and the old row deleted.
func (s *Service) Edit(ctx context.Context, team, id uuid.UUID, d Draft, by uuid.UUID) (db.Memory, error) {
	var out db.Memory
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		var err error
		out, err = s.EditIn(ctx, q, team, id, d, ByHand(by))
		return err
	})
	return out, err
}

// EditIn is Edit in the caller's transaction, from whoever from says.
func (s *Service) EditIn(ctx context.Context, q *db.Queries, team, id uuid.UUID, d Draft, from Origin) (db.Memory, error) {
	old, err := lock(ctx, q, team, id)
	if err != nil {
		return db.Memory{}, err
	}
	// A person's own memory is theirs alone to change, whatever the caller
	// checked before: to anyone else it is not there.
	if old.Scope == string(User) && (old.UserID == nil || *old.UserID != from.By) {
		return db.Memory{}, refuse(NotFound, "memory not found")
	}
	if old.Status != Active {
		return db.Memory{}, refuse(Conflict, "the memory is %s: restore it before editing it", old.Status)
	}
	set, err := settings(ctx, q, team)
	if err != nil {
		return db.Memory{}, err
	}
	o := OwnerOf(old)
	if err := writable(set, o.Scope); err != nil {
		return db.Memory{}, err
	}
	if o.Scope == About {
		// Of one who left, nothing more is written: it is on its way out.
		if err := ownerIn(ctx, q, team, o); err != nil {
			return db.Memory{}, err
		}
	}
	text, until, err := s.check(set, o.Scope, d)
	if err != nil {
		return db.Memory{}, err
	}
	if err := s.fits(ctx, q, team, o, set, d.Always, text, []uuid.UUID{old.ID}); err != nil {
		return db.Memory{}, err
	}
	if o.Scope == User {
		if _, err := q.DeleteUserMemory(ctx, db.DeleteUserMemoryParams{TeamID: team, ID: old.ID, UserID: &o.UserID}); err != nil {
			return db.Memory{}, fmt.Errorf("deleting the memory it replaces: %w", err)
		}
		return insert(ctx, q, team, o, text, d.Always, until, nil, from)
	}
	if err := q.SetMemoryStatus(ctx, db.SetMemoryStatusParams{TeamID: team, ID: old.ID, Status: Replaced, ChangedBy: &from.By}); err != nil {
		return db.Memory{}, fmt.Errorf("marking the memory replaced: %w", err)
	}
	return insert(ctx, q, team, o, text, d.Always, until, &old.ID, from)
}

// Drop takes an active memory out of use, keeping it so it can be restored. A
// person's own memory is deleted instead, with Delete.
func (s *Service) Drop(ctx context.Context, team, id, by uuid.UUID) error {
	return s.store.InTx(ctx, func(q *db.Queries) error {
		return s.DropIn(ctx, q, team, id, by)
	})
}

// DropIn is Drop in the caller's transaction.
func (s *Service) DropIn(ctx context.Context, q *db.Queries, team, id, by uuid.UUID) error {
	m, err := lock(ctx, q, team, id)
	if err != nil {
		return err
	}
	if m.Scope == string(User) {
		return refuse(Conflict, "a person's own memory is deleted, not dropped")
	}
	if m.Status != Active {
		return refuse(Conflict, "the memory is already %s", m.Status)
	}
	if err := q.SetMemoryStatus(ctx, db.SetMemoryStatusParams{TeamID: team, ID: m.ID, Status: Dropped, ChangedBy: &by}); err != nil {
		return fmt.Errorf("dropping the memory: %w", err)
	}
	return nil
}

// Restore makes a dropped or replaced memory active again. Any other active
// memory of its chain, on whichever branch, is replaced by it, so one memory
// of a chain is active at most.
func (s *Service) Restore(ctx context.Context, team, id, by uuid.UUID) (db.Memory, error) {
	var out db.Memory
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		var err error
		out, err = s.RestoreIn(ctx, q, team, id, by)
		return err
	})
	return out, err
}

// RestoreIn is Restore in the caller's transaction.
func (s *Service) RestoreIn(ctx context.Context, q *db.Queries, team, id, by uuid.UUID) (db.Memory, error) {
	m, err := lock(ctx, q, team, id)
	if err != nil {
		return db.Memory{}, err
	}
	if m.Status == Active {
		return db.Memory{}, refuse(Conflict, "the memory is already active")
	}
	if m.Scope == string(User) {
		return db.Memory{}, refuse(Conflict, "a person's own memory is deleted, never kept to restore")
	}
	set, err := settings(ctx, q, team)
	if err != nil {
		return db.Memory{}, err
	}
	o := OwnerOf(m)
	if err := writable(set, o.Scope); err != nil {
		return db.Memory{}, err
	}
	if err := ownerIn(ctx, q, team, o); err != nil {
		return db.Memory{}, err
	}
	if m.ValidUntil.Valid && m.ValidUntil.Time.Before(s.today()) {
		return db.Memory{}, refuse(Invalid, "the memory ended on %s: edit its date to keep it", m.ValidUntil.Time.Format(time.DateOnly))
	}
	newer, err := q.ActiveInChain(ctx, db.ActiveInChainParams{TeamID: team, ID: m.ID})
	if err != nil {
		return db.Memory{}, fmt.Errorf("reading the memory's chain: %w", err)
	}
	if err := s.fits(ctx, q, team, o, set, m.Always, m.Text, newer); err != nil {
		return db.Memory{}, err
	}
	for _, n := range newer {
		if err := q.SetMemoryStatus(ctx, db.SetMemoryStatusParams{TeamID: team, ID: n, Status: Replaced, ChangedBy: &by}); err != nil {
			return db.Memory{}, fmt.Errorf("replacing the newer memory: %w", err)
		}
	}
	if err := q.SetMemoryStatus(ctx, db.SetMemoryStatusParams{TeamID: team, ID: m.ID, Status: Active, ChangedBy: &by}); err != nil {
		return db.Memory{}, fmt.Errorf("restoring the memory: %w", err)
	}
	return q.GetMemory(ctx, db.GetMemoryParams{TeamID: team, ID: m.ID})
}

// Delete deletes one of a person's own memories, or what is known of them in a
// chat with every version of it. It answers NotFound for one that is neither.
func (s *Service) Delete(ctx context.Context, team, id, user uuid.UUID) error {
	n, err := s.storeQueries(ctx, func(q *db.Queries) (int64, error) {
		// Held as an edit holds it: one going on ends first, and what it wrote
		// is not left behind by a delete that says all is gone.
		m, err := lock(ctx, q, team, id)
		if err != nil {
			return 0, err
		}
		if m.Scope == string(About) {
			return q.DeleteOwnAboutMemory(ctx, db.DeleteOwnAboutMemoryParams{TeamID: team, ID: id, UserID: user})
		}
		return q.DeleteUserMemory(ctx, db.DeleteUserMemoryParams{TeamID: team, ID: id, UserID: &user})
	})
	if err != nil && KindOf(err) != NotFound {
		return fmt.Errorf("deleting the memory: %w", err)
	}
	if n == 0 {
		return refuse(NotFound, "memory not found")
	}
	return nil
}

// Forget deletes every memory a person has in the team, their requests for
// one and what was found in their private chats and not shared, and says how
// many memories.
func (s *Service) Forget(ctx context.Context, team, user uuid.UUID) (int64, error) {
	n, err := s.storeQueries(ctx, func(q *db.Queries) (int64, error) {
		// The membership before them, as a request being finished shares it: a
		// fact found again settles two rows of theirs, in no order of this
		// delete's. Then the requests, as one being finished holds its row
		// before a memory's.
		if err := q.KeyShareTeam(ctx, team); err != nil {
			return 0, err
		}
		if err := q.HoldTeamMember(ctx, db.HoldTeamMemberParams{TeamID: team, UserID: user}); err != nil {
			return 0, err
		}
		if err := q.ForgetUserMemoryRequests(ctx, db.ForgetUserMemoryRequestsParams{TeamID: team, UserID: &user}); err != nil {
			return 0, err
		}
		return q.ForgetUserMemories(ctx, db.ForgetUserMemoriesParams{TeamID: team, UserID: &user})
	})
	if err != nil {
		return 0, fmt.Errorf("forgetting the memories: %w", err)
	}
	return n, nil
}

func (s *Service) storeQueries(ctx context.Context, fn func(*db.Queries) (int64, error)) (int64, error) {
	var n int64
	err := s.store.InTx(ctx, func(q *db.Queries) error {
		var err error
		n, err = fn(q)
		return err
	})
	return n, err
}

// today is the date memories are held to, in UTC.
func (s *Service) today() time.Time {
	y, m, d := s.now().UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// Today is the date a memory's valid-until is compared with, in UTC.
func Today(now time.Time) pgtype.Date {
	y, m, d := now.UTC().Date()
	return pgtype.Date{Time: time.Date(y, m, d, 0, 0, 0, 0, time.UTC), Valid: true}
}

// check holds a draft to the team's rules, and answers the text and date to
// keep. A text with anything a person would not see in it is refused rather
// than cleaned, so what a person reads is what the model reads.
func (s *Service) check(set Settings, scope Scope, d Draft) (string, pgtype.Date, error) {
	text, err := CheckText(d.Text, LongestOf(scope, set.MaxChars))
	if err != nil {
		return "", pgtype.Date{}, err
	}
	if d.ValidUntil == nil {
		return text, pgtype.Date{}, nil
	}
	y, m, day := d.ValidUntil.UTC().Date()
	until := time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
	if until.Before(s.today()) {
		return "", pgtype.Date{}, refuse(Invalid, "valid_until %s has passed", until.Format(time.DateOnly))
	}
	return text, pgtype.Date{Time: until, Valid: true}, nil
}

// LongestOf is the most characters a scope's memory has, in a team whose own
// most is maxChars.
func LongestOf(scope Scope, maxChars int) int {
	if scope == About {
		return min(maxChars, MaxAboutChars)
	}
	return maxChars
}

// CheckText is a memory's text as it is kept, or why it cannot be: some
// text, at most maxChars characters, with nothing a person would not see.
func CheckText(text string, maxChars int) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return "", refuse(Invalid, "a memory needs some text")
	}
	if !utf8.ValidString(text) {
		return "", refuse(Invalid, "a memory must be UTF-8 text")
	}
	if n := utf8.RuneCountInString(text); n > maxChars {
		return "", refuse(Invalid, "a memory is at most %d characters; this one is %d", maxChars, n)
	}
	for _, r := range text {
		if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) {
			return "", refuse(Invalid, "a memory cannot hold control or invisible characters (found %U)", r)
		}
	}
	return text, nil
}

// MaxChars is the most a team may raise memory_max_chars to, and so the
// longest memory any team keeps.
const MaxChars = 2000

// fits holds the owner to its count and its always block, under the owner's
// lock, with leaving the memories the write takes the place of. The owner's
// lock is the one lock() took already, for a write to an existing memory;
// taken twice in a transaction, it is held once.
func (s *Service) fits(ctx context.Context, q *db.Queries, team uuid.UUID, o Owner, set Settings, always bool, text string, leaving []uuid.UUID) error {
	if o.Scope == About && always {
		return refuse(Invalid, "what is known of someone is in the list of who is in their chat, so it is never always")
	}
	ids := o.IDs()
	err := q.LockMemoryOwner(ctx, db.LockMemoryOwnerParams{TeamID: team, Scope: string(o.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User, PersonID: ids.Person})
	if err != nil {
		return fmt.Errorf("locking the memories: %w", err)
	}
	use, err := q.OwnerMemoryUse(ctx, db.OwnerMemoryUseParams{
		TeamID: team, Scope: string(o.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User, PersonID: ids.Person,
		Today: Today(s.now()), Leaving: append([]uuid.UUID{}, leaving...),
	})
	if err != nil {
		return fmt.Errorf("counting the memories: %w", err)
	}
	if o.Scope == About && int(use.Active)+1 > MaxAbout {
		return refuse(Limit, "%d things are known of this person here already, the most kept; drop one first", use.Active)
	}
	if int(use.Active)+1 > set.MaxPerOwner {
		return refuse(Limit, "this %s already has %d memories, the team's most; drop one first", o.Scope, use.Active)
	}
	if always {
		if total := int(use.AlwaysBytes) + len(text); total > set.AlwaysBytes {
			return refuse(Limit, "the %s's always block would be %d bytes, over its %d (%d used); take a memory out of it first",
				o.Scope, total, set.AlwaysBytes, use.AlwaysBytes)
		}
	}
	return nil
}

func settings(ctx context.Context, q *db.Queries, team uuid.UUID) (Settings, error) {
	row, err := q.GetTeamSettings(ctx, team)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultSettings(), nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	return SettingsOf(row), nil
}

func writable(set Settings, scope Scope) error {
	if !set.On {
		return refuse(Off, "memory is off for this team")
	}
	if scope == User && !set.User {
		return refuse(Off, "people's own memory is off for this team")
	}
	return nil
}

// ownerIn makes sure the owner is the team's: its agent, a group conversation
// of it, or one of its members.
func ownerIn(ctx context.Context, q *db.Queries, team uuid.UUID, o Owner) error {
	switch o.Scope {
	case Team:
		return nil
	case Agent:
		a, err := q.GetAgent(ctx, o.AgentID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && a.TeamID != team) {
			return refuse(NotFound, "agent not found")
		}
		if err != nil {
			return fmt.Errorf("reading the agent: %w", err)
		}
		return nil
	case Conversation:
		sess, err := q.GetMemorySession(ctx, db.GetMemorySessionParams{TeamID: team, ID: o.SessionID})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, "conversation not found")
		}
		if err != nil {
			return fmt.Errorf("reading the conversation: %w", err)
		}
		if !GroupKind(sess.Kind) {
			return refuse(Invalid, "conversation memory is for a group conversation or thread, not a direct one")
		}
		return nil
	case User:
		// The team, the user, then their membership, in the order of
		// store/members.go: a removal or a role change waits on this, or
		// this on it, never both.
		if err := q.KeyShareTeam(ctx, team); err != nil {
			return fmt.Errorf("locking the team: %w", err)
		}
		if _, err := q.KeyShareUser(ctx, o.UserID); errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, notAMember)
		} else if err != nil {
			return fmt.Errorf("locking the member: %w", err)
		}
		// Held until the write commits, so a removal that forgets the
		// member's memories cannot land between this check and the insert.
		_, err := q.ShareTeamMember(ctx, db.ShareTeamMemberParams{TeamID: team, UserID: o.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(NotFound, notAMember)
		}
		if err != nil {
			return fmt.Errorf("reading the member: %w", err)
		}
		return nil
	case About:
		gone, err := holdPerson(ctx, q, team, o.PersonID)
		if err != nil {
			return err
		}
		if gone {
			return refuse(Conflict, "they left the chat, so nothing more is kept of them there")
		}
		return nil
	default:
		return refuse(Invalid, "scope must be agent, team, conversation, user or about")
	}
}

// holdPerson holds someone in one of the team's chats, so they are not deleted
// while a memory of them is written, and says whether they left it.
func holdPerson(ctx context.Context, q *db.Queries, team, id uuid.UUID) (gone bool, err error) {
	gone, err = q.HoldChatPerson(ctx, db.HoldChatPersonParams{ID: id, TeamID: team})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, refuse(NotFound, "no one in the team's chats has that id")
	}
	if err != nil {
		return false, fmt.Errorf("holding who the memory is about: %w", err)
	}
	return gone, nil
}

// DirectKind is whether a session of this kind is one person's own
// conversation with the team.
func DirectKind(kind string) bool {
	return kind == "direct"
}

// GroupKind is whether a session of this kind is a group conversation, which
// holds conversation memory.
func GroupKind(kind string) bool {
	return kind == "group" || kind == "thread"
}

func lock(ctx context.Context, q *db.Queries, team, id uuid.UUID) (db.Memory, error) {
	m, err := q.GetMemory(ctx, db.GetMemoryParams{TeamID: team, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Memory{}, refuse(NotFound, "memory not found")
	}
	if err != nil {
		return db.Memory{}, fmt.Errorf("reading the memory: %w", err)
	}
	if err := HoldOwner(ctx, q, team, OwnerOf(m)); err != nil {
		return db.Memory{}, err
	}
	m, err = q.LockMemory(ctx, db.LockMemoryParams{TeamID: team, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Memory{}, refuse(NotFound, "memory not found")
	}
	if err != nil {
		return db.Memory{}, fmt.Errorf("reading the memory: %w", err)
	}
	return m, nil
}

// HoldOwner takes an owner's locks, until the transaction ends, in the one
// order every write of a memory takes them: a person's membership, or who in
// a chat it is about, then the owner's memories, then (the caller's) a memory's row. A write that took
// them another way would deadlock with one that did not. The membership is
// held so a removal that forgets the person cannot pass a write of their
// memory; a person not in the team is refused NotFound.
func HoldOwner(ctx context.Context, q *db.Queries, team uuid.UUID, o Owner) error {
	if o.Scope == User {
		if err := ownerIn(ctx, q, team, o); err != nil {
			return err
		}
	}
	if o.Scope == About {
		if _, err := holdPerson(ctx, q, team, o.PersonID); err != nil {
			return err
		}
	}
	ids := o.IDs()
	err := q.LockMemoryOwner(ctx, db.LockMemoryOwnerParams{TeamID: team, Scope: string(o.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User, PersonID: ids.Person})
	if err != nil {
		return fmt.Errorf("locking the memories: %w", err)
	}
	return nil
}

func insert(ctx context.Context, q *db.Queries, team uuid.UUID, o Owner, text string, always bool, until pgtype.Date, replaces *uuid.UUID, from Origin) (db.Memory, error) {
	ids := o.IDs()
	m, err := q.InsertMemory(ctx, db.InsertMemoryParams{
		TeamID: team, Scope: string(o.Scope), AgentID: ids.Agent, SessionID: ids.Session, UserID: ids.User, PersonID: ids.Person,
		Text: text, Always: always, ValidUntil: until, Replaces: replaces,
		Source: from.Source, FromRunID: from.FromRun, CreatedBy: &from.By, OfSelf: from.OfSelf,
	})
	if err != nil {
		return db.Memory{}, fmt.Errorf("keeping the memory: %w", err)
	}
	return m, nil
}
