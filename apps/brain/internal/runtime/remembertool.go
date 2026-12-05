package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"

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
}

// WithMemoryRequests gives runs remember, where the team has memory on.
// Without it no run is given remember.
func (b *Builder) WithMemoryRequests(s MemoryRequestStore) *Builder {
	b.memoryRequests = s
	return b
}

// requesting holds a run's count and its next request together, so parallel
// calls of one run cannot both pass at nine. A run runs in one process, so a
// lock in the process is the run's; runs share a stripe only by chance.
var requesting [64]sync.Mutex

func requestingFor(run uuid.UUID) *sync.Mutex { return &requesting[run[15]%byte(len(requesting))] }

// rememberTool is the tool. With no store, as in a replay, it is a stand-in
// that queues nothing.
type rememberTool struct {
	store MemoryRequestStore
	run   db.Run
	// agent is the run's agent; nil for the built-in hub, which has no row.
	agent *uuid.UUID
	// sess is the run's conversation, for a top-level run; nil for a
	// delegate, which asks only for its agent's or the team's memory.
	sess     *db.GetMemorySessionRow
	maxChars int
	user     bool
	hasModel bool
	kick     func(id uuid.UUID)
}

// rememberFor is the tool for a run of a team with memory on: never the
// builder's. A replay holds a stand-in.
func (b *Builder) rememberFor(run db.Run, a db.Agent, sess *db.GetMemorySessionRow, set db.TeamSetting) (agent.Tool, bool) {
	if run.Builder || !set.Memory {
		return agent.Tool{}, false
	}
	if b.replay {
		return (&rememberTool{run: run}).tool(), true
	}
	if b.memoryRequests == nil {
		return agent.Tool{}, false
	}
	t := &rememberTool{
		store: b.memoryRequests, run: run, sess: sess,
		maxChars: int(set.MemoryMaxChars), user: set.MemoryUser,
		hasModel: (set.ModelName != nil && set.ModelMaxTokens != nil) ||
			(set.JudgeModelName != nil && set.JudgeModelMaxTokens != nil),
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
			"every agent's. A person's own memory is kept at once; every other is kept once a person approves it. " +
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
		return "", errors.New("nothing was kept: this run is a replay of a past one")
	}
	scope, err := t.check(a)
	if err != nil {
		return "", err
	}

	mu := requestingFor(t.run.ID)
	mu.Lock()
	defer mu.Unlock()
	asked, err := t.store.CountRunMemoryRequests(ctx, t.run.ID)
	if err != nil {
		return "", fmt.Errorf("nothing was kept: %w", err)
	}
	if asked >= requestsPerRun {
		return "", fmt.Errorf("nothing was kept: this run has asked to remember %d things, the most a run asks", requestsPerRun)
	}
	outsider, err := t.store.SessionHasOutsider(ctx, db.SessionHasOutsiderParams{SessionID: t.run.SessionID, TeamID: t.run.TeamID})
	if err != nil {
		return "", fmt.Errorf("nothing was kept: %w", err)
	}
	id, err := t.store.InsertMemoryRequest(ctx, db.InsertMemoryRequestParams{
		TeamID: t.run.TeamID, RunID: &t.run.ID, SessionID: &t.run.SessionID, AgentID: t.agent, UserID: t.run.UserID,
		Scope: string(scope), Text: a.Text, Always: a.Always, Correction: a.Correction, Outsider: outsider,
	})
	if err != nil {
		return "", fmt.Errorf("nothing was kept: %w", err)
	}
	if t.kick != nil {
		t.kick(id)
	}
	if scope == memory.User {
		return "Noted. I will remember that for you.", nil
	}
	return "Noted. It is kept once a person approves it in Improvements.", nil
}

// check is whether the run may ask for this, said as one sentence the agent
// can tell the person when it may not.
func (t *rememberTool) check(a rememberArgs) (memory.Scope, error) {
	scope, ok := memory.ParseScope(a.Scope)
	if !ok {
		return "", errors.New("nothing was kept: scope is user, conversation, agent or team")
	}
	if !t.hasModel {
		return "", errors.New("nothing was kept: the team has no model to sort memories with; a person can set one in the team's settings")
	}
	switch scope {
	case memory.User:
		if err := t.forThePerson(); err != nil {
			return "", err
		}
	case memory.Conversation:
		if t.sess == nil || !memory.GroupKind(t.sess.Kind) {
			return "", errors.New("nothing was kept: there is no group conversation here to remember it for")
		}
	case memory.Agent:
		if t.agent == nil {
			return "", errors.New("nothing was kept: the built-in hub has no memory of its own; ask for the team's")
		}
	case memory.Team:
	}
	if a.Correction && a.Text == "" {
		return scope, nil
	}
	if _, err := memory.CheckText(a.Text, t.maxChars); err != nil {
		return "", fmt.Errorf("nothing was kept: %w", err)
	}
	return scope, nil
}

// forThePerson is whether the run is the person's alone, as their own
// memory is read: a top-level run in their direct chat, which no schedule or
// watcher runs in.
func (t *rememberTool) forThePerson() error {
	if !t.user {
		return errors.New("nothing was kept: people's own memory is off for this team")
	}
	s := t.sess
	if s == nil || !memory.DirectKind(s.Kind) || s.Automated ||
		s.UserID == nil || t.run.UserID == nil || *s.UserID != *t.run.UserID {
		return errors.New("nothing was kept: only the person can ask for their own memory, in their own chat")
	}
	return nil
}
