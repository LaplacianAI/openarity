package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/memory"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

const (
	// RememberToolName asks for something to be remembered: queued, and
	// sorted by the memory job.
	RememberToolName = "remember"

	// requestsPerRun is how often one run asks; past it a run in a loop
	// would flood the queue and the model bill.
	requestsPerRun = 10
)

// MemoryRequestStore is what asking to remember takes: the run's count, the
// row, whether someone who is not a member spoke in the conversation, and
// whether another agent handed the run anything.
type MemoryRequestStore interface {
	CountRunMemoryRequests(ctx context.Context, runID uuid.UUID) (int32, error)
	InsertMemoryRequest(ctx context.Context, arg db.InsertMemoryRequestParams) (uuid.UUID, error)
	SessionHasOutsider(ctx context.Context, arg db.SessionHasOutsiderParams) (bool, error)
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
	RunWasHandedTo(ctx context.Context, runID uuid.UUID) (bool, error)
}

// WithMemoryRequests gives runs remember, where the team has memory on.
// Without it no run is given remember.
func (b *Builder) WithMemoryRequests(s MemoryRequestStore) *Builder {
	b.memoryRequests = s
	return b
}

// rememberTool is the tool. With no store, as in a replay, it is a stand-in
// that queues nothing.
type rememberTool struct {
	// mu holds the run's count and its next request together, so parallel
	// calls of one turn cannot both pass at nine: they are calls of this
	// one tool, which is built for the run in the process running it.
	mu    sync.Mutex
	store MemoryRequestStore
	run   db.Run
	// agent is the run's agent; nil for the built-in hub, which has no row.
	agent *uuid.UUID
	// sess is the run's conversation, for a top-level run; nil for a
	// delegate, which asks only for its agent's or the team's memory.
	sess *db.GetMemorySessionRow
	// here is who is in the run's chat, for what is said of one of them.
	here     takerSource
	maxChars int
	user     bool
	kick     func(id uuid.UUID)
}

// remembers is whether a run holds remember: a run of a team with memory on
// and a model to sort requests with, never the builder's. A replay holds a
// stand-in.
func (b *Builder) remembers(run db.Run, set db.TeamSetting) bool {
	if run.Builder || !set.Memory {
		return false
	}
	return b.replay || (b.memoryRequests != nil && sortsWith(set))
}

// sortsWith is whether a team has a model to sort requests with: its judge
// model or its own, as the memory job picks.
func sortsWith(set db.TeamSetting) bool {
	return memory.HasModel(set.ModelName, set.ModelMaxTokens) || memory.HasModel(set.JudgeModelName, set.JudgeModelMaxTokens)
}

func (b *Builder) rememberFor(run db.Run, a db.Agent, sess *db.GetMemorySessionRow, set db.TeamSetting, here takerSource) (agent.Tool, bool) {
	if !b.remembers(run, set) {
		return agent.Tool{}, false
	}
	if b.replay {
		return (&rememberTool{run: run, maxChars: int(set.MemoryMaxChars), user: set.MemoryUser}).tool(), true
	}
	t := &rememberTool{
		store: b.memoryRequests, run: run, sess: sess, here: here,
		maxChars: int(set.MemoryMaxChars), user: set.MemoryUser,
		kick: b.kickMemory,
	}
	if a.ID != uuid.Nil {
		id := a.ID
		t.agent = &id
	}
	return t.tool(), true
}

func (t *rememberTool) tool() agent.Tool {
	return agent.Tool{
		Name: RememberToolName,
		Description: "Ask for one fact to be remembered in later runs: something stated, decided or corrected " +
			"that will still hold, not what happened in this task. " + t.unasked() +
			"Not for a fix to this task alone. scope says whose memory it becomes: user, the " +
			"person's own, only in their own chat; conversation, this group conversation's; agent, yours; team, " +
			"every agent's. In a group chat, about says instead whom the fact is about, for this chat alone: someone " +
			"in it other than your team's agents, by name, and what they do, as when one says who approves payouts or " +
			"what they work on; it is then beside their name in the list of who is here. Only what someone said, " +
			"never a guess, an opinion of them, what they cannot do or are new to, or anything private. " +
			"It is sorted in the background and may still be refused; a person's own memory, and one with about, is " +
			"then kept without approval, and every other once a person approves it. " +
			"Set always for a fact every prompt needs, and correction when something you were told is wrong (the " +
			"text then says what is true, or is empty when nothing replaces it). Never a secret, a key or a password. " +
			fmt.Sprintf("At most %d characters, or %d with about, so ask for each fact on its own, and at most %d a run.",
				t.maxChars, memory.LongestOf(memory.About, t.maxChars), requestsPerRun),
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			fmt.Sprintf(`"text":{"type":"string","maxLength":%d,"description":"the fact, in a sentence, clear on its own"},`, t.maxChars) +
			`"scope":{"type":"string","enum":["user","conversation","agent","team"],"description":"whose memory it becomes; left out with about"},` +
			`"about":{"type":"string","maxLength":200,"description":"who in this group chat it is about, by name, instead of scope"},` +
			`"always":{"type":"boolean","description":"in every prompt it reaches, rather than found when needed"},` +
			`"correction":{"type":"boolean","description":"a memory you were given is wrong"}},` +
			`"required":["text"],"additionalProperties":false}`),
		Invoke: t.invoke,
	}
}

// unasked is when to remember without being told to. What someone says of
// themselves is asked for only where the team keeps people's own memory, as
// it is refused anywhere else. It goes by the team's setting and not by who is
// speaking, as tools are cached for every chat of the agent.
func (t *rememberTool) unasked() string {
	if !t.user {
		return "Use it unasked, in the same turn, when someone corrects such a fact. "
	}
	return "Use it unasked, in the same turn, when someone corrects such a fact or, in their own chat, tells you " +
		"something lasting about themselves that changes how to work with them: what they know or are new to, how " +
		"they like to be answered, when they are away. Leave out what is private, such as their health, family, " +
		"beliefs, pay or address, and why they are away, unless they ask you to remember it. "
}

type rememberArgs struct {
	Text       string `json:"text"`
	Scope      string `json:"scope"`
	About      string `json:"about"`
	Always     bool   `json:"always"`
	Correction bool   `json:"correction"`
}

func (t *rememberTool) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var a rememberArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, a text and a scope or about: %w", RememberToolName, err)
	}
	if t.store == nil {
		return "", notKept("this run is a replay of a past one")
	}
	scope, person, err := t.check(ctx, a)
	if err != nil {
		return "", err
	}
	id, err := t.queue(ctx, scope, person, a)
	if err != nil {
		return "", err
	}
	if t.kick != nil {
		t.kick(id)
	}
	switch scope {
	case memory.User:
		return "Asked to remember that for the person. It is sorted in the background, and kept unless it is refused.", nil
	case memory.About:
		return "Asked to remember that of them, for this chat alone. It is sorted in the background, and kept unless it is refused.", nil
	case memory.Agent, memory.Team, memory.Conversation:
	}
	return "Asked to remember that. It is sorted in the background, and kept once a person approves it in Improvements.", nil
}

// queue writes the request, held to the run's cap.
func (t *rememberTool) queue(ctx context.Context, scope memory.Scope, person *uuid.UUID, a rememberArgs) (uuid.UUID, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	asked, err := t.store.CountRunMemoryRequests(ctx, t.run.ID)
	if err != nil {
		return uuid.Nil, notStored(err)
	}
	if asked >= requestsPerRun {
		return uuid.Nil, notKept(fmt.Sprintf("this run has asked to remember %d things, the most a run asks", requestsPerRun))
	}
	outsider, err := t.store.SessionHasOutsider(ctx, db.SessionHasOutsiderParams{SessionID: t.run.SessionID, TeamID: t.run.TeamID})
	if err != nil {
		return uuid.Nil, notStored(err)
	}
	id, err := t.store.InsertMemoryRequest(ctx, db.InsertMemoryRequestParams{
		TeamID: t.run.TeamID, RunID: &t.run.ID, SessionID: &t.run.SessionID, AgentID: t.agent, UserID: t.run.UserID, PersonID: person,
		Scope: string(scope), Text: a.Text, Always: a.Always, Correction: a.Correction, Outsider: outsider,
	})
	if personGone(err) {
		return uuid.Nil, notKept("the person this run is for is no longer a user here")
	}
	if err != nil {
		return uuid.Nil, notStored(err)
	}
	return id, nil
}

// RequestUserFK is memory_requests.user_id's foreign key to users, as
// Postgres names it; store's TestTheRequestsUserForeignKeyIsNamedSo holds it
// to the schema.
const RequestUserFK = "memory_requests_user_id_fkey"

// personGone is a request naming a user deleted since the run began, as a
// sender's move deletes the channel user it leaves with nothing: asking
// again names them again, so it is not a failure worth retrying.
func personGone(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23503" && pg.ConstraintName == RequestUserFK
}

// notStored is the store failing, told to the agent plainly: what the
// store said is the error's cause, which errors.Is and errors.As reach and
// the model does not read.
func notStored(err error) error { return storeFailure{err} }

type storeFailure struct{ cause error }

func (storeFailure) Error() string {
	return "nothing was kept: the request could not be written down just now; try again later"
}

func (f storeFailure) Unwrap() error { return f.cause }

// notKept is a refusal the agent can tell the person as it is.
func notKept(why any) error {
	if err, ok := why.(error); ok {
		return fmt.Errorf("nothing was kept: %w", err)
	}
	return fmt.Errorf("nothing was kept: %v", why)
}

// check is whether the run may ask for this, said as one sentence the agent
// can tell the person when it may not.
func (t *rememberTool) check(ctx context.Context, a rememberArgs) (memory.Scope, *uuid.UUID, error) {
	if a.About != "" {
		person, err := t.aboutSomeone(ctx, a)
		return memory.About, person, err
	}
	scope, err := t.scoped(ctx, a)
	return scope, nil, err
}

// scoped is check for whose memory the scope says it becomes.
func (t *rememberTool) scoped(ctx context.Context, a rememberArgs) (memory.Scope, error) {
	scope, ok := memory.ParseScope(a.Scope)
	if !ok || scope == memory.About {
		return "", notKept("scope is user, conversation, agent or team, or about names who in this chat it is about")
	}
	switch scope {
	case memory.User:
		if err := t.forThePerson(ctx); err != nil {
			return "", err
		}
	case memory.Conversation:
		if t.sess == nil || !memory.GroupKind(t.sess.Kind) {
			return "", notKept("there is no group conversation here to remember it for")
		}
	case memory.Agent:
		if t.agent == nil {
			return "", notKept("the built-in hub has no memory of its own; ask for the team's")
		}
	case memory.Team, memory.About:
	}
	// Refused before it is stored, a secret's shape too: the request keeps
	// its text.
	if err := memory.Screen(a.Text, t.maxChars, a.Correction); err != nil {
		return "", notKept(err)
	}
	return scope, nil
}

// aboutSomeone is who in the run's chat the fact is about, and whether the
// one speaking may say it: only from what someone says there, so never in a
// schedule's or a watcher's run, nor a delegate's.
func (t *rememberTool) aboutSomeone(ctx context.Context, a rememberArgs) (*uuid.UUID, error) {
	switch {
	case a.Scope != "":
		return nil, notKept("about is for this chat alone, so it takes no scope: leave one of the two out")
	case a.Always:
		return nil, notKept("what is known of someone is in the list of who is here, so it takes no always")
	case t.here.hand == nil || t.sess == nil || !memory.GroupKind(t.sess.Kind):
		return nil, notKept("about is for a group chat, of someone in it")
	case t.sess.Automated || t.run.UserID == nil:
		return nil, notKept("nobody is speaking here, and what is known of someone comes only from what is said")
	case t.run.MessageID == nil:
		// A hand-over's run has its tagger's person, and a follow-up's the run
		// before's: what either was given is an agent's words, not theirs.
		return nil, notKept("this run was not started by a person's message, and what is known of someone comes only from what one says; ask again when they next write")
	}
	// Handed something while at work, it reads an agent's words as well.
	switch handed, err := t.store.RunWasHandedTo(ctx, t.run.ID); {
	case err != nil:
		return nil, notStored(err)
	case handed:
		return nil, notKept("another agent handed this run work, so whose words it goes by is not known; ask again when someone next writes")
	}
	who, why, err := t.here.hand.WhoIs(ctx, t.run.ID, a.About)
	if err != nil {
		return nil, notStored(err)
	}
	if why != "" {
		return nil, notKept(why)
	}
	if err := memory.ScreenAbout(a.Text, t.maxChars, a.Correction); err != nil {
		return nil, notKept(err)
	}
	may, err := memory.MaySay(ctx, t.store, t.run.TeamID, *t.run.UserID, who.UserID)
	if err != nil {
		return nil, notStored(err)
	}
	if !may {
		return nil, notKept(memory.OnlyOfThemselves)
	}
	return &who.ID, nil
}

// forThePerson is whether the run is the person's alone, as their own
// memory is read: a top-level run in their direct chat, which no schedule or
// watcher runs in; and whether they may keep one, as by hand.
func (t *rememberTool) forThePerson(ctx context.Context) error {
	if !t.user {
		return notKept("people's own memory is off for this team")
	}
	s := t.sess
	if s == nil || !memory.DirectKind(s.Kind) || s.Automated ||
		s.UserID == nil || t.run.UserID == nil || *s.UserID != *t.run.UserID {
		return notKept("only the person can ask for their own memory, in their own chat")
	}
	may, err := t.store.MemberMay(ctx, db.MemberMayParams{TeamID: t.run.TeamID, UserID: *t.run.UserID, Action: memory.WriteAction})
	if err != nil {
		return notStored(err)
	}
	if !may {
		return notKept(memory.MayNotKeep)
	}
	return nil
}
