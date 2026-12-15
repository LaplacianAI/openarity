package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/time/rate"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// What an app's call is refused with, before its server is called.
var (
	// ErrAppGone is a ref that names no app in the conversation, or one
	// whose server has since been deleted.
	ErrAppGone = errors.New("no such app in this conversation")
	// ErrAppsOff is a server whose apps the team has turned off.
	ErrAppsOff = errors.New("this server's apps are turned off")
	// ErrNotForApps is a tool its server did not offer to its pages, or no
	// longer offers at all.
	ErrNotForApps = errors.New("the server does not let its pages call this tool")
	// ErrAppDenied is a call the team's approval rules deny.
	ErrAppDenied = errors.New("the team's approval rules deny this tool")
	// ErrAppNeedsOther is a call the team's rules want someone else to
	// approve, which an app's call, its person's own, cannot be.
	ErrAppNeedsOther = errors.New("the team's rules want someone other than you to approve this tool, so an app may not call it")
	// ErrConsentRequired is a call its person has not said yes to: the
	// first of the tool in the conversation, or one the team's rules ask
	// about every time.
	ErrConsentRequired = errors.New("consent_required")
	// ErrAppCallFailed is a call the server did not answer.
	ErrAppCallFailed = errors.New("the server did not answer the call")
	// ErrAppBusy is a call past the conversation's pace: a page may call
	// its server appCallBurst times at once, then once every appCallEvery.
	ErrAppBusy = errors.New("this conversation's apps are calling too often")
)

// How often a conversation's apps may call their servers, in each process
// that serves the API: a page that loops is slowed, not its server flooded.
const (
	appCallEvery = time.Second
	appCallBurst = 20
	// appPaceIdle is how long a conversation's pace is kept unused, once
	// paceKept conversations are.
	appPaceIdle = 10 * time.Minute
	paceKept    = 1024
)

// Consent is a person's yes to an app's call.
type Consent string

const (
	// ConsentOnce is a yes to this call alone.
	ConsentOnce Consent = "once"
	// ConsentConversation is a yes to this tool for the rest of the
	// conversation, kept.
	ConsentConversation Consent = "conversation"
)

// An AppCall is a call an app's page makes, for its conversation's person.
type AppCall struct {
	TeamID, SessionID uuid.UUID
	// RunID and Seq are the app event the page was shown by.
	RunID uuid.UUID
	Seq   int32
	// Ref is the app's ref, as the stream named it, for the event recorded.
	Ref string
	// By is the person, the one the conversation is with: who may call is
	// the caller's to have checked.
	By        uuid.UUID
	Tool      string
	Arguments json.RawMessage
	// Consent is empty until the person has said yes to this call.
	Consent Consent
}

type AppCallStore interface {
	MemberRoles
	TxStore
	GetAppEvent(ctx context.Context, arg db.GetAppEventParams) (db.GetAppEventRow, error)
	GetMCPServer(ctx context.Context, id uuid.UUID) (db.McpServer, error)
	GetMCPToolByName(ctx context.Context, arg db.GetMCPToolByNameParams) (db.McpTool, error)
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	ListApprovalRules(ctx context.Context, teamID uuid.UUID) ([]db.ApprovalRule, error)
	HasAppGrant(ctx context.Context, arg db.HasAppGrantParams) (bool, error)
	GrantApp(ctx context.Context, arg db.GrantAppParams) error
}

// AppCaller makes an app's calls: each through the brain, on a connection
// of its own, never the page's. A call is the person's, not a run's, so it
// may come after the run has ended.
type AppCaller struct {
	store   AppCallStore
	mcp     MCPClients
	logger  *slog.Logger
	timeout time.Duration
	connect time.Duration
	// large is this process's one slot for reading a large answer, as a
	// worker's run has its own.
	large chan struct{}
	pace  *paces
}

func NewAppCaller(s AppCallStore, m MCPClients, logger *slog.Logger) *AppCaller {
	return &AppCaller{
		store: s, mcp: m, logger: logger, timeout: toolCallTimeout, connect: connectTimeout,
		large: make(chan struct{}, 1), pace: newPaces(time.Now),
	}
}

// Call makes the call, once everything the page may not decide holds: the
// app is the conversation's, its server's apps are on, the tool is offered
// to pages, the team's rules allow it, the person has said yes, and the
// conversation's apps are within their pace. Its answer is the server's
// CallToolResult as sent, a tool's own error included. Refusals are the
// errors above, ErrConsentRequired among them; the call's own failure is
// ErrAppCallFailed. A call made is answered even when it could not be
// recorded: a person who retried it would make it twice.
func (c *AppCaller) Call(ctx context.Context, call AppCall) (json.RawMessage, error) {
	server, tool, err := c.find(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := c.allowed(ctx, call, server, tool); err != nil {
		return nil, err
	}
	if !c.pace.allow(call.SessionID) {
		return nil, ErrAppBusy
	}
	raw, callErr := c.callServer(ctx, server, call)
	status := stream.AppDone
	if callErr != nil {
		status = stream.AppFailed
	}
	if err := c.record(ctx, call, status); err != nil {
		c.logger.ErrorContext(ctx, "An app's call was made but not recorded",
			"run_id", call.RunID, "session_id", call.SessionID, "tool", call.Tool, "status", status, "error", err)
	}
	if callErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrAppCallFailed, callErr)
	}
	return raw, nil
}

// find is the app's server and the tool called, both as they are now.
func (c *AppCaller) find(ctx context.Context, call AppCall) (db.McpServer, db.McpTool, error) {
	row, err := c.store.GetAppEvent(ctx, db.GetAppEventParams{RunID: call.RunID, Seq: call.Seq, SessionID: call.SessionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.McpServer{}, db.McpTool{}, ErrAppGone
	}
	if err != nil {
		return db.McpServer{}, db.McpTool{}, fmt.Errorf("reading the app: %w", err)
	}
	var e AppEvent
	if err := json.Unmarshal(row.Payload, &e); err != nil {
		return db.McpServer{}, db.McpTool{}, fmt.Errorf("reading the app: %w", err)
	}
	server, err := c.store.GetMCPServer(ctx, e.ServerID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && server.TeamID != call.TeamID) {
		return db.McpServer{}, db.McpTool{}, ErrAppGone
	}
	if err != nil {
		return db.McpServer{}, db.McpTool{}, fmt.Errorf("reading the app's server: %w", err)
	}
	if !server.Apps {
		return db.McpServer{}, db.McpTool{}, ErrAppsOff
	}
	tool, err := c.store.GetMCPToolByName(ctx, db.GetMCPToolByNameParams{McpServerID: server.ID, Name: call.Tool})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.McpServer{}, db.McpTool{}, ErrNotForApps
	}
	if err != nil {
		return db.McpServer{}, db.McpTool{}, fmt.Errorf("reading the tool: %w", err)
	}
	if tool.UiVisibility != nil && !slices.Contains(tool.UiVisibility, discovery.VisibleToApp) {
		return db.McpServer{}, db.McpTool{}, ErrNotForApps
	}
	return server, tool, nil
}

// allowed is the team's rules, then the person's yes. A tool the rules
// allow asks once per conversation, or every call where they ask.
func (c *AppCaller) allowed(ctx context.Context, call AppCall, server db.McpServer, tool db.McpTool) error {
	d, err := c.verdict(ctx, call, server, tool)
	if err != nil {
		return err
	}
	switch {
	case d.Verdict == approval.Deny:
		return ErrAppDenied
	case d.Verdict == approval.Ask && d.RequireOther:
		return ErrAppNeedsOther
	case d.Verdict == approval.Ask:
		// Asked every time: a yes is never kept.
		if call.Consent == "" {
			return ErrConsentRequired
		}
		return nil
	}
	switch call.Consent {
	case ConsentOnce:
		return nil
	case ConsentConversation:
		if err := c.store.GrantApp(ctx, db.GrantAppParams{
			SessionID: call.SessionID, McpServerID: server.ID, Tool: tool.Name,
		}); err != nil {
			return fmt.Errorf("keeping the yes: %w", err)
		}
		return nil
	}
	granted, err := c.store.HasAppGrant(ctx, db.HasAppGrantParams{SessionID: call.SessionID, McpServerID: server.ID, Tool: tool.Name})
	if err != nil {
		return fmt.Errorf("reading the yes: %w", err)
	}
	if !granted {
		return ErrConsentRequired
	}
	return nil
}

// verdict is what the team's approvals make of the call, as they would of a
// run's call to the same tool for the same person, who is there.
func (c *AppCaller) verdict(ctx context.Context, call AppCall, server db.McpServer, tool db.McpTool) (approval.Decision, error) {
	settings, err := c.store.GetTeamSettings(ctx, call.TeamID)
	if errors.Is(err, pgx.ErrNoRows) {
		settings = defaultTeamSettings()
	} else if err != nil {
		return approval.Decision{}, fmt.Errorf("reading the team's settings: %w", err)
	}
	mode := approval.Mode(settings.ApprovalMode)
	if mode == "" || mode == approval.Off {
		return approval.Decision{Verdict: approval.Allow, Why: approval.ByMode}, nil
	}
	by := call.By
	team, err := readTeamApprovals(ctx, c.store, db.Run{TeamID: call.TeamID, UserID: &by})
	if err != nil {
		return approval.Decision{}, err
	}
	return decide(mode, team.rules, approval.Actor{CanSelf: team.canSelf}, target{
		name: server.Name + "__" + tool.Name, server: server.Name, class: approval.ClassOf(tool.Annotations, server.TrustHints),
	}), nil
}

// callServer calls the tool on a connection of its own, which keeps no file:
// what the page is handed is the answer as sent.
func (c *AppCaller) callServer(ctx context.Context, s db.McpServer, call AppCall) (json.RawMessage, error) {
	live, err := connectServer(ctx, c.mcp, s, nil, c.large, c.connect)
	if err != nil {
		return nil, err
	}
	defer func() { _ = live.Close() }()

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := live.CallTool(ctx, call.Tool, call.Arguments)
	if res.Raw != nil {
		// A tool's own error is an answer the page is handed.
		return res.Raw, nil
	}
	if err == nil {
		err = fmt.Errorf("%s answered with nothing", call.Tool)
	}
	return nil, err
}

// record writes the call on the run that showed the app, which may have
// ended: one of the brain's own events, the run's session taken first, as
// every writer of its events does.
func (c *AppCaller) record(ctx context.Context, call AppCall, status stream.AppStatus) error {
	payload, err := json.Marshal(stream.AppCalled{App: call.Ref, Tool: call.Tool, By: call.By.String(), Status: status})
	if err != nil {
		return fmt.Errorf("encoding the call: %w", err)
	}
	// Made, so recorded, even when the person has gone.
	ctx = context.WithoutCancel(ctx)
	return c.store.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.LockRunSession(ctx, call.RunID); err != nil {
			return fmt.Errorf("lock the session of run %s: %w", call.RunID, err)
		}
		if _, err := q.AppendBrainRunEvent(ctx, db.AppendBrainRunEventParams{
			RunID: call.RunID, Kind: string(stream.KindAppCalled), Payload: payload,
		}); err != nil {
			return fmt.Errorf("record the call on run %s: %w", call.RunID, err)
		}
		return nil
	})
}

// paces is how often each conversation's apps have called, kept for those
// called in the last appPaceIdle once more than paceKept are.
type paces struct {
	mu   sync.Mutex
	now  func() time.Time
	pace map[uuid.UUID]*pace
}

type pace struct {
	limit *rate.Limiter
	used  time.Time
}

func newPaces(now func() time.Time) *paces {
	return &paces{now: now, pace: map[uuid.UUID]*pace{}}
}

// allow is whether session's apps may call now, which counts the call.
func (p *paces) allow(session uuid.UUID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if len(p.pace) >= paceKept {
		for id, q := range p.pace {
			if now.Sub(q.used) > appPaceIdle {
				delete(p.pace, id)
			}
		}
	}
	q, ok := p.pace[session]
	if !ok {
		q = &pace{limit: rate.NewLimiter(rate.Every(appCallEvery), appCallBurst)}
		p.pace[session] = q
	}
	q.used = now
	return q.limit.AllowN(now, 1)
}
