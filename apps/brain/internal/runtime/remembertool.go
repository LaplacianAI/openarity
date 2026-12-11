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
// row, and whether someone who is not a member spoke in the conversation.
type MemoryRequestStore interface {
	CountRunMemoryRequests(ctx context.Context, runID uuid.UUID) (int32, error)
	InsertMemoryRequest(ctx context.Context, arg db.InsertMemoryRequestParams) (uuid.UUID, error)
	SessionHasOutsider(ctx context.Context, arg db.SessionHasOutsiderParams) (bool, error)
	MemberMay(ctx context.Context, arg db.MemberMayParams) (bool, error)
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
	sess     *db.GetMemorySessionRow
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

func (b *Builder) rememberFor(run db.Run, a db.Agent, sess *db.GetMemorySessionRow, set db.TeamSetting) (agent.Tool, bool) {
	if !b.remembers(run, set) {
		return agent.Tool{}, false
	}
	if b.replay {
		return (&rememberTool{run: run}).tool(), true
	}
	t := &rememberTool{
		store: b.memoryRequests, run: run, sess: sess,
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
			"that will still hold, not what happened in this task. scope says whose memory it becomes: user, the " +
			"person's own, only in their own chat; conversation, this group conversation's; agent, yours; team, " +
			"every agent's. It is sorted in the background and may still be refused; a person's own memory is then " +
			"kept without approval, and every other once a person approves it. " +
			"Set always for a fact every prompt needs, and correction when something you were told is wrong (the " +
			"text then says what is true, or is empty when nothing replaces it). Never a secret, a key or a password. " +
			fmt.Sprintf("At most %d a run.", requestsPerRun),
		Schema: json.RawMessage(`{"type":"object","properties":{` +
			`"text":{"type":"string","maxLength":2000,"description":"the fact, in a sentence, clear on its own"},` +
			`"scope":{"type":"string","enum":["user","conversation","agent","team"]},` +
			`"always":{"type":"boolean","description":"in every prompt it reaches, rather than found when needed"},` +
			`"correction":{"type":"boolean","description":"a memory you were given is wrong"}},` +
			`"required":["text","scope"],"additionalProperties":false}`),
		Invoke: t.invoke,
	}
}

type rememberArgs struct {
	Text       string `json:"text"`
	Scope      string `json:"scope"`
	Always     bool   `json:"always"`
	Correction bool   `json:"correction"`
}

func (t *rememberTool) invoke(ctx context.Context, raw json.RawMessage) (string, error) {
	var a rememberArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return "", fmt.Errorf("the arguments are not what %s takes, a text and a scope: %w", RememberToolName, err)
	}
	if t.store == nil {
		return "", notKept("this run is a replay of a past one")
	}
	scope, err := t.check(ctx, a)
	if err != nil {
		return "", err
	}
	id, err := t.queue(ctx, scope, a)
	if err != nil {
		return "", err
	}
	if t.kick != nil {
		t.kick(id)
	}
	if scope == memory.User {
		return "Asked to remember that for the person. It is sorted in the background, and kept unless it is refused.", nil
	}
	return "Asked to remember that. It is sorted in the background, and kept once a person approves it in Improvements.", nil
}

// queue writes the request, held to the run's cap.
func (t *rememberTool) queue(ctx context.Context, scope memory.Scope, a rememberArgs) (uuid.UUID, error) {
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
		TeamID: t.run.TeamID, RunID: &t.run.ID, SessionID: &t.run.SessionID, AgentID: t.agent, UserID: t.run.UserID,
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
func (t *rememberTool) check(ctx context.Context, a rememberArgs) (memory.Scope, error) {
	scope, ok := memory.ParseScope(a.Scope)
	if !ok {
		return "", notKept("scope is user, conversation, agent or team")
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
	case memory.Team:
	}
	// Refused before it is stored, a secret's shape too: the request keeps
	// its text.
	if err := memory.Screen(a.Text, t.maxChars, a.Correction); err != nil {
		return "", notKept(err)
	}
	return scope, nil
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
