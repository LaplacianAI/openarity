package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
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
	timeout time.Duration
	connect time.Duration
}

func NewAppCaller(s AppCallStore, m MCPClients) *AppCaller {
	return &AppCaller{store: s, mcp: m, timeout: toolCallTimeout, connect: connectTimeout}
}

// Call makes the call, once everything the page may not decide holds: the
// app is the conversation's, its server's apps are on, the tool is offered
// to pages, the team's rules allow it and the person has said yes. Its
// answer is the server's CallToolResult as sent, a tool's own error
// included. Refusals are the errors above, ErrConsentRequired among them;
// the call's own failure is ErrAppCallFailed.
func (c *AppCaller) Call(ctx context.Context, call AppCall) (json.RawMessage, error) {
	server, tool, err := c.find(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := c.allowed(ctx, call, server, tool); err != nil {
		return nil, err
	}
	raw, callErr := c.callServer(ctx, server, call)
	status := stream.AppDone
	if callErr != nil {
		status = stream.AppFailed
	}
	if err := c.record(ctx, call, status); err != nil {
		return nil, errors.Join(callErr, err)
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
	d, err := c.decide(ctx, call, server, tool)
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
	grant := db.HasAppGrantParams{SessionID: call.SessionID, McpServerID: server.ID, Tool: tool.Name}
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
	granted, err := c.store.HasAppGrant(ctx, grant)
	if err != nil {
		return fmt.Errorf("reading the yes: %w", err)
	}
	if !granted {
		return ErrConsentRequired
	}
	return nil
}

// decide is what the team's approvals make of the call, as they would of a
// run's call to the same tool for the same person, who is there.
func (c *AppCaller) decide(ctx context.Context, call AppCall, server db.McpServer, tool db.McpTool) (approval.Decision, error) {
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
	rows, err := c.store.ListApprovalRules(ctx, call.TeamID)
	if err != nil {
		return approval.Decision{}, fmt.Errorf("reading the team's approval rules: %w", err)
	}
	by := call.By
	canSelf, err := canApproveOwn(ctx, c.store, db.Run{TeamID: call.TeamID, UserID: &by})
	if err != nil {
		return approval.Decision{}, err
	}
	return decide(mode, rulesOf(rows), approval.Actor{CanSelf: canSelf}, target{
		name: server.Name + "__" + tool.Name, server: server.Name, class: approval.ClassOf(tool.Annotations, server.TrustHints),
	}), nil
}

// callServer calls the tool on a connection of its own, which keeps no file: what
// the page is handed is the answer as sent.
func (c *AppCaller) callServer(ctx context.Context, s db.McpServer, call AppCall) (json.RawMessage, error) {
	address, client, err := c.mcp.Reach(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("the MCP server %q: %w", s.Name, err)
	}
	if client == nil {
		client = &http.Client{}
	}
	connecting, cancel := context.WithTimeout(ctx, c.connect)
	live, err := mcp.Connect(connecting, mcp.Server{
		Name: s.Name, URL: address, HTTPClient: client, Bare: s.Bare, Extensions: discovery.AppsSettings(),
	})
	cancel()
	if err != nil {
		return nil, &serverDown{name: s.Name, err: err}
	}
	defer func() { _ = live.Close() }()

	ctx, cancel = context.WithTimeout(ctx, c.timeout)
	defer cancel()
	res, err := live.CallTool(ctx, call.Tool, call.Arguments)
	if res.Raw != nil {
		// A tool's own error is an answer the page is handed.
		return res.Raw, nil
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
