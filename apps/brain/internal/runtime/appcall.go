package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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

// What an app's call ends with when it is not answered: refused before its
// server is asked (all but ErrAppCallFailed), or not answered by it.
var (
	// ErrAppGone is a ref that names no app in the conversation, or one
	// whose server has since been deleted.
	ErrAppGone = errors.New("no such app in this conversation")
	// ErrAppsOff is a server whose apps the team has turned off.
	ErrAppsOff = errors.New("this server's apps are turned off")
	// ErrNotForApps is a tool its server did not offer to its pages, or no
	// longer offers at all.
	ErrNotForApps = errors.New("the server does not let its pages call this tool")
	// ErrAppNotTheirs is a call to a tool the person who made it may not use.
	ErrAppNotTheirs = errors.New("your role here may not use this tool; an admin can change that")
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

// AppBusyError is a call past its conversation's pace: one too many in
// progress, or too many lately; and how long until the next would be
// within it.
type AppBusyError struct {
	Wait       time.Duration
	InProgress bool
}

func (e *AppBusyError) Error() string {
	if e.InProgress {
		return fmt.Sprintf("this conversation's apps have %d calls in progress; wait for one to end", appCallsInProgress)
	}
	return "this conversation's apps are calling too often"
}

// A conversation's apps' pace, kept by each process serving the API: up to
// appCallBurst calls in a burst, then one every appCallEvery, and never
// more than appCallsInProgress unanswered. A page that loops is slowed
// rather than its server flooded, and a slow server holds few calls open.
const (
	appCallEvery       = time.Second
	appCallBurst       = 20
	appCallsInProgress = 4
	// paceIdle is how long a conversation's pace is kept unused, once
	// paceKept conversations are; they are looked over at most every
	// paceSweep.
	paceIdle  = 10 * time.Minute
	paceKept  = 1024
	paceSweep = time.Minute
)

// AppCallWindow is the longest an app's call waits on its server, all of
// it together: the server reached (a command server's room started), the
// connection opened, then the tool called. The API holds its answer open
// this long (AppCaller.Window). Reaching and opening the server past
// connectTimeout comes out of the tool's time, so a slow room start leaves
// the tool less; a tool still running when the window ends is a failed
// call, answered as one (and recorded, unless its record fails too),
// though its server may yet finish it.
const AppCallWindow = connectTimeout + toolCallTimeout

// AppRecordTime is how long a call's record may take: inside the budget
// the API gives its answer once the call is over (api.WriteBudget, which
// cmd/brain pins it below).
const AppRecordTime = 5 * time.Second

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

// AppCallStore is what an app's call reads and writes: the app's event, its
// server and tool, the team's settings and rules, the person's yes, and the
// call's own record.
type AppCallStore interface {
	TeamRules
	TxStore
	MayUseServerTool(ctx context.Context, arg db.MayUseServerToolParams) (bool, error)
	GetAppEvent(ctx context.Context, arg db.GetAppEventParams) (db.GetAppEventRow, error)
	GetMCPServer(ctx context.Context, id uuid.UUID) (db.McpServer, error)
	GetMCPToolByName(ctx context.Context, arg db.GetMCPToolByNameParams) (db.McpTool, error)
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	HasAppGrant(ctx context.Context, arg db.HasAppGrantParams) (bool, error)
	GrantApp(ctx context.Context, arg db.GrantAppParams) error
}

// AppCaller makes an app's calls: each through the brain, on a connection
// of its own, never the page's. A call is the person's, not a run's, so it
// may come after the run has ended.
type AppCaller struct {
	store  AppCallStore
	logger *slog.Logger
	// callTimeout is how long a call may take once its server is open.
	callTimeout time.Duration
	// window is how long a call may take in all, its server's reaching
	// included: AppCallWindow outside tests. A smaller one cuts the tool
	// short of callTimeout.
	window time.Duration
	// recordTime is how long its record may take.
	recordTime time.Duration
	// dial has the API's own slot for reading a large answer, apart from a
	// worker's runs' (a process serving both has two): what bounds the
	// memory a decoded answer takes, so a large answer waits while another
	// is read, and two are never decoded at once.
	dial dialer
	pace *paces
}

// NewAppCaller makes the calls of apps' pages on servers reached through m.
func NewAppCaller(s AppCallStore, m MCPClients, logger *slog.Logger) *AppCaller {
	return &AppCaller{
		store: s, logger: logger, callTimeout: toolCallTimeout, window: AppCallWindow, recordTime: AppRecordTime,
		dial: dialer{mcp: m, large: make(chan struct{}, 1), timeout: connectTimeout},
		pace: newPaces(time.Now),
	}
}

// Window is the longest a call takes: what its answer is to be held open
// for.
func (c *AppCaller) Window() time.Duration { return c.window }

// Call makes the call, once everything the page may not decide holds: the
// conversation's apps are within their pace (checked first, so a page past
// it costs nothing), the app is the conversation's, its server's apps are
// on, the tool is offered to pages, the team's rules allow it and the
// person has said yes. Its answer is the server's CallToolResult as sent,
// a tool's own error included. Refusals are the errors above,
// ErrConsentRequired among them; the call's own failure is
// ErrAppCallFailed. A call made is answered even when it could not be
// recorded: a person who retried it would make it twice.
func (c *AppCaller) Call(ctx context.Context, call AppCall) (json.RawMessage, error) {
	done, busy := c.pace.take(call.SessionID)
	if busy != nil {
		return nil, busy
	}
	defer done()
	server, tool, err := c.find(ctx, call)
	if err != nil {
		return nil, err
	}
	if err := c.authorize(ctx, call, server, tool); err != nil {
		return nil, err
	}
	// Held to the window in all: reaching a command server has no bound
	// of its own, and an answer cut after the call is made invites a retry
	// that makes it twice.
	held, cancel := context.WithTimeout(ctx, c.window)
	raw, callErr := c.callServer(held, server, call)
	// Ended now, not deferred: the record below is no part of the window.
	cancel()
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
	server, err := c.findServer(ctx, call)
	if err != nil {
		return db.McpServer{}, db.McpTool{}, err
	}
	tool, err := c.findTool(ctx, server, call.Tool)
	if err != nil {
		return db.McpServer{}, db.McpTool{}, err
	}
	return server, tool, nil
}

// findServer is the server of the app the call names, if the app is the
// conversation's, the server the team's, and its apps on.
func (c *AppCaller) findServer(ctx context.Context, call AppCall) (db.McpServer, error) {
	row, err := c.store.GetAppEvent(ctx, db.GetAppEventParams{RunID: call.RunID, Seq: call.Seq, SessionID: call.SessionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.McpServer{}, ErrAppGone
	}
	if err != nil {
		return db.McpServer{}, fmt.Errorf("reading the app's event: %w", err)
	}
	var e AppEvent
	if err := json.Unmarshal(row.Payload, &e); err != nil {
		return db.McpServer{}, fmt.Errorf("decoding the app's event: %w", err)
	}
	server, err := c.store.GetMCPServer(ctx, e.ServerID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && server.TeamID != call.TeamID) {
		return db.McpServer{}, ErrAppGone
	}
	if err != nil {
		return db.McpServer{}, fmt.Errorf("reading the app's server: %w", err)
	}
	if !server.Apps {
		return db.McpServer{}, ErrAppsOff
	}
	return server, nil
}

// findTool is the server's tool by name, if it offers it to its pages.
func (c *AppCaller) findTool(ctx context.Context, server db.McpServer, name string) (db.McpTool, error) {
	tool, err := c.store.GetMCPToolByName(ctx, db.GetMCPToolByNameParams{McpServerID: server.ID, Name: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.McpTool{}, ErrNotForApps
	}
	if err != nil {
		return db.McpTool{}, fmt.Errorf("reading the tool: %w", err)
	}
	if !discovery.OfferedToApp(tool.UiVisibility) {
		return db.McpTool{}, ErrNotForApps
	}
	return tool, nil
}

// authorize is whether the person may use the tool at all, the team's rules, then the person's yes, kept when it is for
// the conversation. A tool the rules allow asks once per conversation, or
// every call where they ask.
func (c *AppCaller) authorize(ctx context.Context, call AppCall, server db.McpServer, tool db.McpTool) error {
	may, err := c.store.MayUseServerTool(ctx, db.MayUseServerToolParams{Person: &call.By, ServerID: server.ID, Tool: tool.Name})
	if err != nil {
		return fmt.Errorf("reading whether the person may use the tool: %w", err)
	}
	if !may {
		return ErrAppNotTheirs
	}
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
	if !mode.Gated() {
		return approval.Decision{Verdict: approval.Allow, Why: approval.ByMode}, nil
	}
	team, err := readTeamApprovals(ctx, c.store, call.TeamID, &call.By)
	if err != nil {
		return approval.Decision{}, err
	}
	return decide(mode, team.rules, approval.Actor{CanSelf: team.canSelf}, mcpTarget(server, tool.Name, tool.Annotations)), nil
}

// callServer calls the tool on a connection of its own, which keeps no file:
// what the page is handed is the answer as sent.
func (c *AppCaller) callServer(ctx context.Context, s db.McpServer, call AppCall) (json.RawMessage, error) {
	live, err := c.dial.connect(ctx, s, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = live.Close() }()

	ctx, cancel := context.WithTimeout(ctx, c.callTimeout)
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
	// Made, so recorded, even when the person has gone; but within its
	// time, so a slow database does not cut the answer it is written for.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.recordTime)
	defer cancel()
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

// paces is how often each conversation's apps have called, and how many
// of their calls are in progress, kept for those used in the last
// paceIdle once more than paceKept are.
type paces struct {
	mu        sync.Mutex
	now       func() time.Time
	bySession map[uuid.UUID]*pace
	swept     time.Time
}

// A pace is one conversation's: its limiter, when it was last asked, and
// its calls in progress.
type pace struct {
	limit *rate.Limiter
	used  time.Time
	calls int
}

func newPaces(now func() time.Time) *paces {
	return &paces{now: now, bySession: map[uuid.UUID]*pace{}}
}

// take begins a call of session's apps now, and returns its end; or, past
// the pace, why and how long until the next call would be within it.
func (p *paces) take(session uuid.UUID) (done func(), busy *AppBusyError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.forget(now)
	q, ok := p.bySession[session]
	if !ok {
		q = &pace{limit: rate.NewLimiter(rate.Every(appCallEvery), appCallBurst)}
		p.bySession[session] = q
	}
	q.used = now
	if q.calls >= appCallsInProgress {
		// A place frees when a call ends, which may be minutes: asked
		// again each appCallEvery, at no cost but the pace's own lock.
		return nil, &AppBusyError{Wait: appCallEvery, InProgress: true}
	}
	r := q.limit.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return nil, &AppBusyError{Wait: d}
	}
	q.calls++
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		q.calls--
	}, nil
}

// forget drops the paces idle for paceIdle with no call in progress,
// once paceKept are kept, looking at most every paceSweep.
func (p *paces) forget(now time.Time) {
	if len(p.bySession) < paceKept || now.Sub(p.swept) < paceSweep {
		return
	}
	p.swept = now
	for id, q := range p.bySession {
		if q.calls == 0 && now.Sub(q.used) > paceIdle {
			delete(p.bySession, id)
		}
	}
}
