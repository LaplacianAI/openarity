package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/blueprints"
	"github.com/LaplacianAI/openarity/apps/brain/internal/codebox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/config"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mcpregistry"
	"github.com/LaplacianAI/openarity/apps/brain/internal/objects"
	"github.com/LaplacianAI/openarity/apps/brain/internal/runtime"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox/keeper"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
	"github.com/LaplacianAI/openarity/apps/brain/internal/websearch"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/models/openaicompat"
	"github.com/LaplacianAI/openarity/sdk/agent/stores/postgres"
)

// runDeps are what a run is built and run with, made once a worker: the
// runs and the replays share them, and so one keeper of the team's rooms.
type runDeps struct {
	attachments *objects.Encrypted
	clients     agent.ClientFactory
	runner      *agent.Runner
	search      *runtime.SearchDeps
	fetch       *runtime.FetchDeps
	searchHTTP  *http.Client
	discoverer  *discovery.Discoverer
	rooms       *keeper.Keeper
	endpoint    agent.Endpoint
	// code is the worker's code sandbox: nil when the worker has too little
	// memory for one, and its agents in code mode fail at their start.
	code *codebox.Pool
}

// codeMemory is what a code sandbox child holds, or zero with none.
func (d *runDeps) codeMemory() int64 {
	if d.code == nil {
		return 0
	}
	return d.code.Memory()
}

// close stops what the deps started: the code sandbox's children.
func (d *runDeps) close() {
	if d.code != nil {
		_ = d.code.Close()
	}
}

func newRunDeps(cfg *config.Config, logger *slog.Logger, dbStore *store.Store, secretStore secrets.Store) (*runDeps, error) {
	attachments, err := newAttachmentStore(cfg, secretStore, logger)
	if err != nil {
		return nil, err
	}
	// Each request carries the bytes of the files its transcript names.
	// A run at a computer asks its channel's fast model first.
	clients := runtime.FastFirst(runtime.Resolving(openaicompat.Factory(), dbStore, attachments))
	// Whoever runs it seals the error it hands back with runpanic.Seal, and
	// recovers with runpanic.Recover on any goroutine it starts beside a run.
	runner, err := agent.New(clients, runtime.Patterns()...)
	if err != nil {
		return nil, fmt.Errorf("building the agent runner: %w", err)
	}
	searchClient := websearch.NewClient(reachable(cfg.MCPPrivateNetworks))
	discoverer := newDiscoverer(cfg, secretStore, dbStore)
	// The sandbox starts last: its children outlive this function, so
	// nothing that can fail may come after it.
	code, err := newCodeSandbox(logger)
	if err != nil {
		return nil, err
	}
	if code != nil {
		runner.WithCode(code)
	}
	return &runDeps{
		attachments: attachments, clients: clients, runner: runner,
		search:     &runtime.SearchDeps{Secrets: secretStore, New: newSearchers(searchClient)},
		fetch:      newFetch(searchClient, net.DefaultResolver),
		searchHTTP: searchClient, discoverer: discoverer,
		rooms:    runCommandsInRooms(discoverer, cfg, logger, dbStore, secretStore),
		endpoint: agent.Endpoint{BaseURL: cfg.LLMBaseURL, APIKey: cfg.LLMAPIKey},
		code:     code,
	}, nil
}

// newCodeSandbox starts the worker's code sandbox: children of this binary,
// sized to half of what the worker may use. A worker with too little memory,
// or whose memory cannot be read, runs without one and says so once: most of
// its agents never use code mode. Any other failure stops the worker.
func newCodeSandbox(logger *slog.Logger) (*codebox.Pool, error) {
	pool, err := codebox.New(codebox.Config{Logger: logger})
	switch {
	case runsWithoutSandbox(err):
		logger.Warn("this worker runs no agent in code mode", "why", err.Error())
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("starting the code sandbox: %w", err)
	}
	return pool, nil
}

// runsWithoutSandbox is whether the worker starts anyway when its sandbox
// could not: it could not be sized, not that it broke.
func runsWithoutSandbox(err error) bool {
	return errors.Is(err, codebox.ErrTooSmall) || errors.Is(err, codebox.ErrUnknownMemory)
}

func newRunJob(
	cfg *config.Config, logger *slog.Logger,
	dbStore *store.Store, secretStore secrets.Store, graphDeps *runtime.GraphDeps, d *runDeps,
) (*runtime.Job, error) {
	registry, err := newRegistry()
	if err != nil {
		return nil, err
	}
	// What is asked of a channel's platform, as its bot: a direct
	// conversation, a channel to post in, whether a bot is in a chat.
	chats := gateway.NewChats(secretStore, registry, gateway.HTTPPoster(replyClient(reachable(cfg.MCPPrivateNetworks))))
	builder := runtime.NewBuilder(dbStore, d.attachments, d.discoverer, graphDeps, d.search, d.fetch).
		WithWorkshop(workshop{blueprints.NewWorkshop(blueprintStore{dbStore}, d.discoverer, runtime.Loops())}).
		WithApprovals(dbStore).
		// A tool's file is kept as its conversation's attachment, sealed
		// as a person's is, so a transcript never holds its bytes.
		WithToolFiles(runtime.ToolFiles{Store: dbStore, Objects: d.attachments, Logger: logger}).
		// A top-level run hands its person a file where its conversation can
		// take one: the dashboard's, or a channel whose provider sends files.
		WithFileSends(runtime.FileSends{Store: dbStore, MaxFile: registry.MaxFile, Pictures: registry.Pictures, Logger: logger}).
		// A tool's own page (MCP Apps), on a server whose apps are on, is
		// kept and named in an app event for the dashboard to frame.
		WithApps(runtime.AppPages{Store: dbStore, Logger: logger}).
		// A run answering a person's message tells them things as it works,
		// on the dashboard or the channel; a schedule's or watcher's never.
		// Any run that reaches its person, an automation's too, asks them.
		WithReplies(dbStore).
		// A reply hands work to another agent of the team in its
		// conversation, by each channel's own rule.
		WithHandovers(gateway.NewHandoverDecider(logger, decideStore{dbStore}, registry, chats), logger).
		WithQuestions(dbStore).
		// A run asks to remember something: queued, and sorted by the memory
		// job.
		WithMemoryRequests(dbStore).
		WithBrowsers(newBrowsers(secretStore, d.searchHTTP, reachable(cfg.MCPPrivateNetworks), net.DefaultResolver)).
		WithCode(d.codeMemory())
	if reg := newMCPRegistry(cfg); reg != nil {
		builder.WithRegistry(reg)
	}
	if ws := newWorkspaces(d.rooms, cfg, dbStore, logger); ws != nil {
		builder.WithWorkspaces(ws)
	}
	// A file a tool wrote in its room, kept as F2 keeps a returned one.
	builder.WithRoomFiles(newRoomFiles(d.rooms, cfg, dbStore, secretStore))
	// The other way: a file of the conversation, put into the workspace.
	builder.WithWorkspaceFiles(runtime.WorkspaceFiles{Opener: d.attachments, Logger: logger})
	// Whoever runs it seals the error it hands back with runpanic.Seal, and
	// recovers with runpanic.Recover on any goroutine it starts beside a run.
	streamer, err := agent.New(d.clients, runtime.StreamingPatterns()...)
	if err != nil {
		return nil, fmt.Errorf("building the streaming agent runner: %w", err)
	}
	if d.code != nil {
		streamer.WithCode(d.code)
	}
	// A root busy in a long call answers what its person writes meanwhile
	// with one request of its own, on the clients its runs use.
	executor := runtime.NewExecutor(dbStore, builder, d.runner, d.endpoint, postgres.New(dbStore.Pool()), logger).
		WithStreaming(streamer).WithAsides(d.clients)
	// A run's schedule and watch tools keep the rules the routes keep; a
	// schedule run now from a chat goes to the workers through this
	// executor, and a direct conversation is opened on its platform as the
	// routes open one.
	builder.WithScheduling(scheduling{
		service:   triggers.NewService(dbStore, executor, logger).WithChats(chats),
		dashboard: cfg.PublicURL,
	})

	return runtime.RunJob(executor, dbStore, logger), nil
}

// scheduling is the triggers' tools as the runtime takes them: the runtime
// does not learn the rules' types.
type scheduling struct {
	service   *triggers.Service
	dashboard string
}

func (s scheduling) Tools(ctx context.Context, r runtime.SchedulingRun) ([]agent.Tool, string, error) {
	return s.service.Tools(ctx, s.toolRun(r))
}

func (s scheduling) TakeYes(ctx context.Context, r runtime.SchedulingRun) (string, error) {
	return s.service.TakeYes(ctx, s.toolRun(r))
}

func (s scheduling) toolRun(r runtime.SchedulingRun) triggers.ToolRun {
	return triggers.ToolRun{
		Team: r.Team, User: r.User, Run: r.Run, Session: r.Session, Self: r.Self, Device: r.Device,
		Agent: func(ctx context.Context, name string) (uuid.UUID, error) {
			id, err := r.Agent(ctx, name)
			return id, agentRefusal(err)
		},
		ReadOutside: r.ReadOutside, NoteRead: r.NoteRead, Dashboard: s.dashboard,
		Ungranted: r.Ungranted,
	}
}

func (s scheduling) StandIns() []agent.Tool { return s.service.StandIns() }

// agentRefusal is an agent the run may not name said to the model, as the
// rules' own refusals are; any other error stays a failure.
func agentRefusal(err error) error {
	if ns, ok := errors.AsType[*runtime.NotSchedulable](err); ok {
		return &triggers.Error{Kind: triggers.Invalid, Msg: ns.Msg}
	}
	return err
}

// workshop is the blueprints' Workshop as the runtime takes it: the runtime
// does not learn the API's types.
type workshop struct{ ws *blueprints.Workshop }

func (w workshop) Team(ctx context.Context, teamID uuid.UUID) (string, error) {
	return w.ws.Team(ctx, teamID)
}

func (w workshop) ToolsOf(ctx context.Context, teamID uuid.UUID, url string, authSecret *string) ([]runtime.ServerTool, error) {
	tools, err := w.ws.ToolsOf(ctx, teamID, url, authSecret)
	out := make([]runtime.ServerTool, len(tools))
	for i, t := range tools {
		out[i] = runtime.ServerTool{Name: t.Name, Description: t.Description}
	}
	return out, err
}

// newMCPRegistry is where the builder looks MCP servers up, reached over the
// same public-only dial as web search; nil when the operator turned it off.
func newMCPRegistry(cfg *config.Config) *mcpregistry.Client {
	if cfg.MCPRegistryURL == config.NoMCPRegistry {
		return nil
	}
	return mcpregistry.New(cfg.MCPRegistryURL, &http.Client{
		Timeout:   registryTimeout,
		Transport: websearch.Transport(reachable(cfg.MCPPrivateNetworks), "the MCP registry"),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("the MCP registry may not redirect")
		},
	})
}

const registryTimeout = 15 * time.Second

func (w workshop) Propose(ctx context.Context, run db.Run, bp json.RawMessage, summary string) (runtime.Proposal, error) {
	p, err := w.ws.Propose(ctx, run, bp, summary)
	return runtime.Proposal{ID: p.ID, Report: p.Report, Changes: p.Changes, Refusals: p.Refusals}, err
}
