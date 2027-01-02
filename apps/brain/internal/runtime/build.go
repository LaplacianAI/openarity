package runtime

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/harness"
	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/patterns"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
)

const (
	connectTimeout  = 30 * time.Second
	toolCallTimeout = 5 * time.Minute
)

type BuildStore interface {
	GetAgent(ctx context.Context, id uuid.UUID) (db.Agent, error)
	ListGrantedMCPServers(ctx context.Context, agentID uuid.UUID) ([]db.ListGrantedMCPServersRow, error)
	ListGrantedMCPTools(ctx context.Context, agentID uuid.UUID) ([]db.ListGrantedMCPToolsRow, error)
	ListGrantedSkills(ctx context.Context, agentID uuid.UUID) ([]db.Skill, error)
	ListAgentToolNotes(ctx context.Context, agentID uuid.UUID) ([]db.AgentToolNote, error)
	ListSkillFiles(ctx context.Context, skillID uuid.UUID) ([]db.SkillFile, error)
	GetTeamSettings(ctx context.Context, teamID uuid.UUID) (db.TeamSetting, error)
	CountOtherAgents(ctx context.Context, arg db.CountOtherAgentsParams) (int64, error)
	ListPromptMemories(ctx context.Context, arg db.ListPromptMemoriesParams) ([]db.ListPromptMemoriesRow, error)
	ListSearchScopes(ctx context.Context, arg db.ListSearchScopesParams) ([]string, error)
	GetMemorySession(ctx context.Context, arg db.GetMemorySessionParams) (db.GetMemorySessionRow, error)
	AttachmentStore
	HistoryStore
	AccessStore
}

type Objects interface {
	Get(ctx context.Context, teamID uuid.UUID, key string) ([]byte, error)
}

type MCPClients interface {
	// Reach is where a server is called and the client to call it with: its
	// URL, or its room's address when it is a command server.
	Reach(ctx context.Context, s db.McpServer) (string, *http.Client, error)
}

type Builder struct {
	store      BuildStore
	looks      LookStore // what comes back from the computers its runs work
	behind     BehindStore
	logger     *slog.Logger  // of what goes on behind a run
	waitsFor   time.Duration // behindAfter, unless a test shortens it
	objects    Objects
	mcp        MCPClients
	graph      *GraphDeps
	search     *SearchDeps
	fetch      *FetchDeps
	browsers   *BrowserDeps
	workspaces *WorkspaceDeps
	roomFiles  *RoomFiles
	// wsFiles is put_file's: nil offers none.
	wsFiles   *WorkspaceFiles
	delegates *DelegateDeps
	workshop  Workshop
	registry  Registry
	approvals ApprovalStore
	// rules tells a replay who the past run acted for and the team's
	// approval rules; a run reads both from its policy.
	rules          TeamRules
	note           func(ctx context.Context, runID uuid.UUID, worker, kind string, payload any) error
	connectTimeout time.Duration
	// files keeps what a run's MCP tools return; without it a tool's files
	// ride in the transcript, as the SDK passes them with no keeper.
	files *ToolFiles
	// large is the worker's one slot for reading a large MCP answer.
	large chan struct{}
	// sends is where a run's files can go (sendfile.go); without it no run
	// is given send_file. kickFile has a channel's file reply sent now.
	sends    *FileSends
	kickFile func(runID uuid.UUID, callID string)
	// pictureDraw stands in for chartpng.PNG in a test.
	pictureDraw func(context.Context, surface.Chart) ([]byte, error)
	// quiet is when each tree's person last heard from it, which a reply
	// marks (nudge.go); without it nothing is nudged.
	quiet *quietBook
	// replies is how a run tells its person something mid-run (reply.go);
	// without it no run is given reply. noteSeq writes what it said, as
	// note does, and kickEvent has a channel's reply sent now.
	replies ReplyStore
	// questions is how a run asks its person and waits (ask.go); without it
	// no run is given ask.
	questions QuestionStore
	noteSeq   func(ctx context.Context, runID uuid.UUID, worker, kind string, payload any) (int32, error)
	kickEvent func(runID uuid.UUID, seq int32)
	// handovers decides a reply's hand_to (handover.go); without it a
	// reply hands nothing over. kickHandovers has what one handed
	// delivered now, rather than at the hand-over job's sweep.
	handovers     HandoverDecider
	handoverLog   *slog.Logger
	kickHandovers func(runID uuid.UUID, seq int32)
	// scheduling hands a top-level run the schedule and watch tools
	// (scheduling.go); without it no run is given them.
	scheduling Scheduling
	// replay builds a past run again for a replay (replay.go): the tools a
	// run of the agent would hold, those that reach live state as stand-ins.
	replay bool
	// codeMemory is what a code sandbox child holds, the cap of a script's
	// memory: zero when the worker has no sandbox (code.go).
	codeMemory int64
	// memoryRequests is how a run asks to remember something
	// (remembertool.go); without it no run is given remember. kickMemory has
	// the memory job sort a request now, rather than at its sweep.
	memoryRequests MemoryRequestStore
	kickMemory     func(id uuid.UUID)
	// inPlace is how a run in the background asks a person (gate_inplace.go);
	// without it every run asks as a root's tree does.
	inPlace *inPlace
	// apps keeps the pages a run's tools show (apps.go); without it none
	// is read.
	apps *AppPages
}

func NewBuilder(s BuildStore, o Objects, m MCPClients, g *GraphDeps, search *SearchDeps, fetch *FetchDeps) *Builder {
	return &Builder{
		store: s, objects: o, mcp: m, graph: g, search: search, fetch: fetch,
		connectTimeout: connectTimeout, large: make(chan struct{}, 1),
	}
}

// WithToolFiles keeps the files a run's MCP tools return as its
// conversation's attachments, so its transcript names them and never holds
// their bytes.
func (b *Builder) WithToolFiles(f ToolFiles) *Builder {
	b.files = &f
	return b
}

// WithFileSends gives a top-level run send_file, where its conversation can
// be handed a file: the dashboard's, or a channel whose provider posts one.
func (b *Builder) WithFileSends(s FileSends) *Builder {
	b.sends = &s
	return b
}

// keeperFor is what keeps run's tool files, or nil when none are kept: an
// interface holding a nil *keeper would not be nil.
func (b *Builder) keeperFor(run db.Run) mcp.Keeper {
	if b.files == nil {
		return nil
	}
	return b.files.keeperFor(run)
}

// WithRegistry lets builder runs look MCP servers up. Without one, they have
// no find_mcp_servers.
func (b *Builder) WithRegistry(r Registry) *Builder {
	b.registry = r
	return b
}

// WithWorkshop gives builder runs their reach. Without one, a builder run
// fails at its start rather than running with no way to propose.
func (b *Builder) WithWorkshop(ws Workshop) *Builder {
	b.workshop = ws
	return b
}

type Unavailable struct{ Name, Reason string }

type Built struct {
	Spec        agent.Spec
	Agent       string
	Unavailable []Unavailable
	// outside is set once the run calls a tool that reads what someone
	// else wrote, for a confirm to come before (scheduling.go).
	outside *atomic.Bool
	servers *runServers
	browser *runBrowser
	// answerable is every tool a person could be asked about, by the name a
	// request records, as it is before the gate: what a resume makes once
	// the call is approved.
	answerable map[string]agent.Tool
	// live is whether a replay may make a read the team's rules would gate:
	// nil outside a replay.
	live func(at target) bool
	// reads is every tool, by its name in the run, that only reads: a
	// trusted server's read-only tool, the web for a person who is there,
	// the graph, and the conversation's history and files, which a replay's
	// store cuts to before the past run began. A replay runs these live and
	// no other.
	reads map[string]bool
	// saying is how the run tells its person something, root or delegate:
	// what a root's side answer says with (aside.go), and what a tree's
	// nudge counts by (nudge.go). Nil for a replay and a run that answers
	// nobody.
	saying *replying
	// takers is who can take work handed over from the run.
	takers takerSource
	// works is the computer the run may work, nil where it has none.
	works *computer
	// fast is the model that is asked before the agent (fast.go), "" for none.
	fast string
	// behind is what goes on behind the run, nil for one that waits for each call.
	behind *lanes
	// memories is every memory the prompt carries.
	memories []uuid.UUID
	// kept is what the agent holds and its person may not use (toolaccess.go).
	kept keptBack
}

// Close ends the sessions the run's calls opened. Safe to call twice, and on
// a Built that opened none.
func (b Built) Close() {
	if b.servers != nil {
		b.servers.close()
	}
	b.browser.close()
}

func Patterns() []agent.Pattern {
	return []agent.Pattern{patterns.ReAct(), patterns.Plan(), patterns.ReWOO(), patterns.Reflection(reflectionCycles)}
}

// StreamingPatterns are Patterns streaming the model's text as it writes,
// for the runs a person is waiting on.
func StreamingPatterns() []agent.Pattern {
	return []agent.Pattern{
		patterns.ReActStreaming(), patterns.PlanStreaming(), patterns.ReWOOStreaming(), patterns.ReflectionStreaming(reflectionCycles),
	}
}

// reflectionCycles is how many times the Reflection pattern critiques and
// rewrites its answer.
const reflectionCycles = 1

// leastSteps is the fewest steps a pattern of Patterns starts with: one to
// act; Plan's two, to plan and to act; Reflection's one to answer and two a
// cycle, to critique and rewrite. The SDK refuses fewer; a test runs each
// pattern to hold this to it.
func leastSteps(p agent.PatternName) int {
	switch p { //nolint:exhaustive // every other pattern acts in one step
	case agent.PatternPlan:
		return 2
	case agent.PatternReflection:
		return 1 + 2*reflectionCycles
	default:
		return 1
	}
}

func Loops() []string {
	names := make([]string, 0, len(Patterns()))
	for _, p := range Patterns() {
		names = append(names, string(p.Name()))
	}
	slices.Sort(names)
	return names
}

func (b *Builder) Build(ctx context.Context, run db.Run, session agent.Session, l Lineage) (Built, error) {
	a, err := b.agentFor(ctx, run)
	if err != nil {
		return Built{}, err
	}

	settings, err := b.teamSettings(ctx, run.TeamID)
	if err != nil {
		return Built{}, err
	}
	built := Built{Spec: specOf(a), Agent: a.Name, servers: &runServers{b: b, keeper: b.keeperFor(run)}, answerable: map[string]agent.Tool{}, reads: map[string]bool{}}
	built.Spec.Session = session
	// A turn is kept while its calls run, so a resume finds the calls a
	// stopped worker left open (closeCalls closes them, carryOn takes up the
	// children they started) rather than asking again.
	built.Spec.SaveCalls = true
	if run.DeviceID != nil {
		// What it writes for a computer is done as it is written, so it is
		// written once: Reflection would write its answer again, and ReWOO plans
		// all its calls before it has seen what a step brought.
		built.Spec.Pattern = agent.PatternReAct
	}
	waits, err := b.backgroundOf(ctx, run)
	if err != nil {
		return Built{}, err
	}
	gates, err := b.policyFor(ctx, run, settings, built.Spec.Pattern, l, waits)
	if err != nil {
		return Built{}, err
	}
	built.Spec.Compaction = compactionFor(settings, harness.BudgetOf(run.TokenBudget))
	// Who the run acts for: a call's class, and a replay's reads, turn on it.
	actor, err := b.actorFor(ctx, run, gates)
	if err != nil {
		return Built{}, err
	}
	if built.live, err = b.replayRules(ctx, run, settings, actor); err != nil {
		return Built{}, err
	}

	// Before a tool of it is given: what its agent holds may be others' by the
	// time its work is read on.
	if !b.replay {
		if err := b.store.NoteHeldLevels(ctx, run.ID); err != nil {
			return Built{}, fmt.Errorf("note what run %s is built with: %w", run.ID, err)
		}
	}
	// Whose tools they are: a run is given only what its person may use.
	may, err := access.Of(ctx, b.store, run.TeamID, run.UserID)
	if err != nil {
		return Built{}, err
	}

	// The builder reads the web for servers' docs and a skill's source.
	web := run.Hub || a.Web || run.Builder
	// A browser runs a page's scripts and acts on it, so it is a grant of its
	// own. The builder is never the hub and has no agent, so it has none.
	browse := (run.Hub || a.Browser) && settings.BrowserProvider != noBrowserProvider
	// A workspace is the agent's own grant. A hub the team chose from its
	// agents holds it as any agent does, since a hub may act on its own as
	// well as hand work on; the built-in hub and the builder are no agent,
	// so neither has one.
	work := a.Workspace && (b.workspaces != nil || b.replay) &&
		settings.SandboxProvider != string(sandbox.None)
	built.kept.sandbox = work && !may.May(access.Level(settings.SandboxUsedBy))
	work = work && !built.kept.sandbox
	// A run, or a delegate of one, answering a person tells them things as
	// it works, and one that reaches its person, an automation's too, asks
	// them. Known before the MCP tools, as a server's reply or ask then
	// yields.
	reach, err := b.reachOf(ctx, run)
	if err != nil {
		return Built{}, err
	}
	say, says, saying := b.replyFor(run, l, reach)
	built.saying = saying
	built.takers = b.takersFor(run, saying)
	built.servers.apps = b.appsFor(run, saying)
	files := b.fileReachFor(ctx, run)
	show, shows := b.showFor(ctx, run, saying, files)
	question, asks, cannotAsk := b.askFor(run, l, reach, time.Duration(settings.ApprovalTtlMinutes)*time.Minute, built.Spec.Pattern, waits != nil, saying)
	if cannotAsk != nil {
		built.Unavailable = append(built.Unavailable, *cannotAsk)
	}
	var held catalogue
	if a.ID != uuid.Nil {
		held, err = b.tools(ctx, run, a.ID, may, l.Narrow,
			reservedFor{hub: run.Hub, web: web, browse: browse, work: work, reply: says, ask: asks, show: shows, remember: b.remembers(run, settings), look: run.DeviceID != nil}, gates, &built)
		if err != nil {
			built.Close()
			return Built{}, err
		}
	}
	sess, err := b.memorySession(ctx, run, settings)
	if err != nil {
		built.Close()
		return Built{}, err
	}
	owners := memoryOwnersOf(run, a, sess, settings)
	// The MCP tools are found with graph rather than sent, when the SDK
	// judges them too many to send. With no graph there is nothing to find
	// them with, so they are sent.
	if b.graph == nil {
		built.Unavailable = append(built.Unavailable, Unavailable{
			Name: GraphToolName, Reason: "no embedding model is configured, so the team's graph is not built",
		})
		built.Spec.Tools = append(built.Spec.Tools, held.tools...)
	} else {
		reach := b.reach(run, a)
		built.reads[GraphToolName] = true
		built.Spec.Tools = append(built.Spec.Tools, GraphTool(*b.graph, run.TeamID, reach, owners, held, built.takers))
		if len(held.tools) > 0 {
			built.Spec.Discovery = &agent.Discovery{
				Search: GraphToolName, Tools: held.tools, Groups: held.groups,
				Select: SelectTools(*b.graph, run.TeamID, reach, held),
			}
		}
	}

	delegate, ok, err := b.delegateFor(ctx, a, run, l)
	if err != nil {
		built.Close()
		return Built{}, err
	}
	if ok {
		built.Spec.Tools = append(built.Spec.Tools, delegate)
	}
	if run.Builder {
		built.Spec.Tools = append(built.Spec.Tools, b.builderTools(run, l)...)
		built.Spec.System = agent.System(BuilderPrompt)
	}
	if run.Hub {
		built.Spec.System = hubSystem(a, b.alone(ok))
		if b.note != nil {
			built.Spec.Tools = append(built.Spec.Tools, PlanTool(func(ctx context.Context, kind string, p any) error {
				return b.note(ctx, run.ID, l.Worker, kind, p)
			}))
		}
	}
	// A delegate that can tell its person things may be written to while it
	// works: a message to its tree is steered to the run doing the work.
	if says && !isTopLevel(run) {
		built.Spec.System = append(slices.Clip(built.Spec.System), agent.Content{Type: agent.ContentText, Text: delegateSteers})
	}
	// A top-level run's input opens with its catch-up; this says to read it.
	if isTopLevel(run) {
		built.Spec.System = withCatchUpRule(built.Spec.System)
	}
	if err := b.remember(ctx, run, owners, &built); err != nil {
		built.Close()
		return Built{}, err
	}
	// Not gated: what it asks for is sorted by the memory job, and only a
	// person's own memory, asked for in their own chat, and what is said of
	// someone in a group chat, for that chat, are kept without a person
	// approving them.
	if t, ok := b.rememberFor(run, a, sess, settings, built.takers); ok {
		built.Spec.Tools = append(built.Spec.Tools, t)
	}

	// Bound only where there is something to read, or may be: a run whose
	// MCP tools' files are kept, or that holds keep_file, can be handed its
	// first file mid-run, and the tool list is fixed for the run. The builder
	// too: the tools read and write nothing.
	// A run that can put a file in its workspace finds it the same way.
	readable := (b.files != nil && len(held.tools) > 0) || b.keepsRoomFiles(work, held.commands) ||
		b.putsFiles(work)
	if !readable {
		files, err := b.store.ListAttachmentsBySession(ctx, db.ListAttachmentsBySessionParams{SessionID: run.SessionID, Reader: &run.ID, PageSize: 1})
		if err != nil {
			built.Close()
			return Built{}, fmt.Errorf("reading whether the conversation holds files: %w", err)
		}
		readable = len(files) > 0
	}
	if readable {
		for _, t := range attachmentTools(b.store, run) {
			built.reads[t.Name] = true
			built.Spec.Tools = append(built.Spec.Tools, t)
		}
		// A file can be sent only where there is one to send, as read.
		send, ok, err := b.sendFileFor(ctx, run, l, files)
		if err != nil {
			built.Close()
			return Built{}, err
		}
		if ok {
			// Judged like the web: a read for a person present, a write for
			// a guest or a run nobody watches; a rule can ask or deny.
			built.answerable[send.Name] = send
			gated, refused := gates.gate(send, target{name: send.Name, class: approval.ClassFor(approval.Shares, actor)})
			if refused != nil {
				built.Unavailable = append(built.Unavailable, *refused)
			} else {
				built.Spec.Tools = append(built.Spec.Tools, gated)
			}
		}
	}

	// Only the person the run answers reads what it says or asks, as they
	// read its answer, so each is a read.
	for _, t := range []struct {
		tool agent.Tool
		held bool
	}{{say, says}, {show, shows}, {question, asks}} {
		if !t.held {
			continue
		}
		built.answerable[t.tool.Name] = t.tool
		gated, refused := gates.gate(t.tool, target{name: t.tool.Name, class: approval.ClassFor(approval.Looks, actor)})
		if refused != nil {
			built.Unavailable = append(built.Unavailable, *refused)
		} else {
			built.Spec.Tools = append(built.Spec.Tools, gated)
		}
	}

	// Not gated: it reads what its person let agents see, and what is done
	// there waits for their yes on that computer.
	if built.works = computerOf(b.looks, run); built.works != nil {
		if built.fast, err = b.fastModel(ctx, run.ID); err != nil {
			built.Close()
			return Built{}, err
		}
		built.Spec.Tools = append(built.Spec.Tools, built.works.tool(func(ctx context.Context, p devicePayload) error {
			return b.note(ctx, run.ID, l.Worker, kindDevice, p)
		}))
		// Not a breakpoint of its own (withOpeningLine). It names this one chat's
		// mark, so it comes after what every chat of the agent shares.
		built.Spec.System = append(slices.Clip(built.Spec.System), built.works.rules())
	}

	// The conversation is the top-level run's: a delegated agent is sent a
	// task. Only when there is more than the run's own message to read.
	if isTopLevel(run) {
		said, err := b.store.ListSessionHistory(ctx, db.ListSessionHistoryParams{
			SessionID: run.SessionID, Before: math.MaxInt64, PageSize: 2,
		})
		if err != nil {
			built.Close()
			return Built{}, fmt.Errorf("reading whether the conversation has history: %w", err)
		}
		posted := 0
		if len(said) <= 1 {
			// A thread whose first message replies to a schedule's post has
			// that post to read, if nothing else.
			rows, err := b.store.ListPostedTriggerAnswers(ctx, db.ListPostedTriggerAnswersParams{
				SessionID: run.SessionID, After: time.Time{}, Before: time.Now().Add(time.Minute), PageSize: 1,
			})
			if err != nil {
				built.Close()
				return Built{}, fmt.Errorf("reading whether schedules posted in the conversation: %w", err)
			}
			posted = len(rows)
		}
		if len(said) > 1 || posted > 0 {
			// Its own posts are "you" by its id; an agent since deleted has none.
			self := uuid.Nil
			if run.AgentID != nil {
				self = *run.AgentID
			}
			h := historyTool(b.store, run.SessionID, self)
			built.reads[h.Name] = true
			built.Spec.Tools = append(built.Spec.Tools, h)
		}
	}

	// Not gated: what they make is a proposal the person confirms by
	// replying with its code, and what they ask of one that runs waits for
	// the same yes; only a pause acts at once.
	if err := b.schedulingFor(ctx, run, a, &built); err != nil {
		built.Close()
		return Built{}, err
	}

	if web {
		// Reaching the internet is a read for a person who is there, and a
		// write for a guest or a run nobody is present for.
		egress := approval.ClassFor(approval.Egress, actor)
		tools, unavailable := b.webTools(ctx, run.TeamID, settings)
		built.Unavailable = append(built.Unavailable, unavailable...)
		for _, t := range tools {
			built.answerable[t.Name] = t
			built.reads[t.Name] = egress == approval.Read && built.allows(target{name: t.Name, class: egress})
			gated, refused := gates.gate(t, target{name: t.Name, class: egress})
			if refused != nil {
				built.Unavailable = append(built.Unavailable, *refused)
				continue
			}
			built.Spec.Tools = append(built.Spec.Tools, gated)
		}
	}

	if browse && b.replay {
		// A page has moved on since: the replay's browser tools are stand-ins.
		built.Spec.Tools = append(built.Spec.Tools, browserStandIns()...)
	} else if browse {
		r, tools, unavailable := b.browserFor(ctx, run.TeamID, settings)
		built.browser = r
		built.Unavailable = append(built.Unavailable, unavailable...)
		for _, t := range tools {
			built.answerable[t.Name] = t
		}
		gated, refused, asks := gates.gateBrowser(tools)
		if r != nil {
			r.bound = asks
		}
		built.Unavailable = append(built.Unavailable, refused...)
		built.Spec.Tools = append(built.Spec.Tools, gated...)
	}

	var ws *runWorkspace
	switch {
	case work && b.replay:
		// The workspace has moved on since: the replay's are stand-ins.
		built.Spec.Tools = append(built.Spec.Tools, (&runWorkspace{}).tools()...)
	case work:
		ws = &runWorkspace{deps: *b.workspaces, team: run.TeamID, session: run.SessionID, run: run.ID, root: run.RootRunID}
		for _, t := range ws.tools() {
			t = b.stillInRoom(run, t)
			built.answerable[t.Name] = t
			gated, refused := gates.gate(t, target{name: t.Name, class: workspaceClass(t.Name)})
			if refused != nil {
				built.Unavailable = append(built.Unavailable, *refused)
				continue
			}
			built.Spec.Tools = append(built.Spec.Tools, gated)
		}
	case built.kept.sandbox:
		for _, n := range WorkspaceToolNames {
			built.Unavailable = append(built.Unavailable, Unavailable{Name: n, Reason: notTheirs})
		}
	case a.Workspace:
		reason := "the team has no sandbox, so its agents have no workspace: choose one in Settings"
		if b.workspaces == nil {
			reason = "this brain's secret store is read-only, so it keeps no sandbox room's token and its agents have no workspace"
		}
		for _, n := range WorkspaceToolNames {
			built.Unavailable = append(built.Unavailable, Unavailable{Name: n, Reason: reason})
		}
	}

	// A file a tool wrote in a room, kept as the conversation's. The
	// workspace is the session's own room: a read, as its other reads are. A
	// command server's room is the server's, shared by the team's sessions,
	// so a run that can reach one is judged as send_file is: a read for a
	// person present, a write for a guest or a run nobody watches.
	keep, ok, err := b.keepFileFor(ctx, run, ws, work, held.commands)
	if err != nil {
		built.Close()
		return Built{}, err
	}
	if ok {
		built.answerable[keep.Name] = keep
		class := approval.ClassFor(approval.Room, actor)
		if len(held.commands) > 0 && (b.replay || len(b.serverRooms(held.commands)) > 0) {
			class = approval.ClassFor(approval.Shares, actor)
		}
		gated, refused := gates.gate(keep, target{name: keep.Name, class: class})
		if refused != nil {
			built.Unavailable = append(built.Unavailable, *refused)
		} else {
			built.Spec.Tools = append(built.Spec.Tools, gated)
		}
	}

	// A file of the conversation, put into the workspace for its programs:
	// it writes only the session's own room, as Write does.
	if put, ok := b.putFileFor(run, ws, work); ok {
		put = b.stillInRoom(run, put)
		built.answerable[put.Name] = put
		gated, refused := gates.gate(put, target{name: put.Name, class: approval.ClassFor(approval.Room, actor)})
		if refused != nil {
			built.Unavailable = append(built.Unavailable, *refused)
		} else {
			built.Spec.Tools = append(built.Spec.Tools, gated)
		}
	}

	if a.ID != uuid.Nil {
		built.Spec.Skills, err = b.skills(ctx, run.TeamID, a.ID, l.Narrow)
		if err != nil {
			built.Close()
			return Built{}, err
		}
	}
	if built.Spec.Code, err = b.codeFor(a); err != nil {
		built.Close()
		return Built{}, err
	}
	built.noteReads()
	if built.behind = lanesOf(b.behind, b.logger, run, built.reads, func(ctx context.Context, kind string, p any) error {
		return b.note(ctx, run.ID, l.Worker, kind, p)
	}); built.behind != nil {
		built.behind.after = cmp.Or(b.waitsFor, behindAfter)
		built.Spec.Tools = append(built.Spec.Tools, built.behind.tool())
		built.Spec.Around = built.behind.around
	}
	return built, nil
}

func (b *Builder) delegateTool(ctx context.Context, a db.Agent, run db.Run, l Lineage) (agent.Tool, bool, error) {
	if b.replay {
		// A replay hands no work on: the tool is offered as the agent would
		// hold it, as a stand-in, and a call is matched or not made.
		if run.Depth < maxDepth && (a.Delegation == "team" || a.Delegation == "listed") {
			return DelegateTool(DelegateDeps{}, a, run, l), true, nil
		}
		return agent.Tool{}, false, nil
	}
	if b.delegates == nil || run.Depth >= maxDepth {
		return agent.Tool{}, false, nil
	}

	switch a.Delegation {
	case "team":
	case "listed":
		ids, err := b.delegates.Store.ListAgentDelegates(ctx, a.ID)
		if err != nil {
			return agent.Tool{}, false, fmt.Errorf("reading whom %q may delegate to: %w", a.Name, err)
		}
		if len(ids) == 0 {
			return agent.Tool{}, false, nil
		}
	default:
		return agent.Tool{}, false, nil
	}
	return DelegateTool(*b.delegates, a, run, l), true, nil
}

func (b *Builder) agent(ctx context.Context, run db.Run) (db.Agent, error) {
	gone := fmt.Errorf("the agent %q was deleted before the run started", run.AgentName)
	if run.AgentID == nil {
		return db.Agent{}, gone
	}

	a, err := b.store.GetAgent(ctx, *run.AgentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.Agent{}, gone
	}
	if err != nil {
		return db.Agent{}, fmt.Errorf("reading the agent %q: %w", run.AgentName, err)
	}
	return a, nil
}

func specOf(a db.Agent) agent.Spec {
	spec := agent.Spec{
		Model:              agent.ModelRef{Name: a.ModelName, MaxTokens: int(a.MaxTokens), Temperature: a.Temperature},
		Pattern:            agent.PatternName(a.Pattern),
		MaxSteps:           int(a.MaxSteps),
		SteerContinuations: int(a.SteerContinuations),
		Parser:             a.Parser,
	}
	if a.Instructions != "" {
		spec.System = agent.System(a.Instructions)
	}
	if a.OutputSchema != nil {
		spec.OutputSchema = &agent.OutputSchema{Name: "output", JSON: a.OutputSchema}
	}
	if a.ParserModelName != nil {
		spec.ParserModel = agent.ModelRef{
			Name: *a.ParserModelName, MaxTokens: int(a.MaxTokens), Temperature: a.ParserTemperature,
		}
		if a.ParserMaxTokens != nil {
			spec.ParserModel.MaxTokens = int(*a.ParserMaxTokens)
		}
	}
	return spec
}

// A catalogue is the MCP tools a run holds: the tools, grouped by server for
// the prompt, and the names the run calls them by, by their id in the graph.
type catalogue struct {
	tools    []agent.Tool
	groups   []agent.Group
	names    map[uuid.UUID]string
	byServer map[string][]uuid.UUID
	// commands are the command servers the run holds tools of, by name:
	// those whose rooms keep_file may read.
	commands map[string]db.McpServer
}

func (b *Builder) tools(ctx context.Context, run db.Run, agentID uuid.UUID, may access.Held, n *Narrowing, r reservedFor, gates *policy, built *Built) (catalogue, error) {
	grants, err := b.store.ListGrantedMCPServers(ctx, agentID)
	if err != nil {
		return catalogue{}, fmt.Errorf("reading the agent's MCP servers: %w", err)
	}
	// The allow-list is applied by the query.
	rows, err := b.store.ListGrantedMCPTools(ctx, agentID)
	if err != nil {
		return catalogue{}, fmt.Errorf("reading the agent's MCP tools: %w", err)
	}
	// A note an approved improvement left on a tool is told with the tool,
	// to this agent only.
	notes, err := b.store.ListAgentToolNotes(ctx, agentID)
	if err != nil {
		return catalogue{}, fmt.Errorf("reading the agent's tool notes: %w", err)
	}
	noted := map[uuid.UUID]map[string]string{}
	for _, n := range notes {
		if noted[n.McpServerID] == nil {
			noted[n.McpServerID] = map[string]string{}
		}
		noted[n.McpServerID][n.Tool] = n.Note
	}

	offered := map[uuid.UUID][]db.ListGrantedMCPToolsRow{}
	for _, r := range rows {
		if note, ok := noted[r.McpServerID][r.Name]; ok {
			r.Description = withNote(r.Description, note)
		}
		offered[r.McpServerID] = append(offered[r.McpServerID], r)
	}

	out := catalogue{names: map[uuid.UUID]string{}, byServer: map[string][]uuid.UUID{}, commands: map[string]db.McpServer{}}
	owner := map[string]string{}
	for _, g := range grants {
		// A command server is offered like a URL server: its room in the
		// team's sandbox is started by the first call to one of its tools.
		s := g.McpServer
		// One that needs signing in again keeps its tools: a call to one
		// fails saying so, and the agent can tell the person why.
		if s.AuthKind == "oauth" && g.OauthStatus == nil {
			built.Unavailable = append(built.Unavailable, Unavailable{
				Name: s.Name, Reason: "it needs signing in on the dashboard",
			})
			continue
		}
		if len(offered[s.ID]) == 0 {
			built.Unavailable = append(built.Unavailable, Unavailable{
				Name: s.Name, Reason: "no tools of it have been discovered",
			})
			continue
		}

		theirs := usableBy(may, offered[s.ID])
		if kept := built.kept.leftOut(s.Name, offered[s.ID], theirs); kept != nil {
			built.Unavailable = append(built.Unavailable, *kept)
		}
		if len(theirs) == 0 {
			continue
		}

		server := built.servers.server(s)
		group := agent.Group{Name: s.Name}
		for _, row := range theirs {
			name := row.Name
			if !s.Bare {
				name = s.Name + "__" + row.Name
			}
			if !toolNameShape.MatchString(name) {
				built.Unavailable = append(built.Unavailable, Unavailable{
					Name:   name,
					Reason: fmt.Sprintf("the MCP server %q offers %q, which is not a usable tool name", s.Name, row.Name),
				})
				continue
			}
			if !n.keepsTool(name) {
				continue
			}
			if reserved(name, r) {
				built.Unavailable = append(built.Unavailable, Unavailable{
					Name:   name,
					Reason: fmt.Sprintf("the MCP server %q offers a tool named %s, which is the brain's own", s.Name, name),
				})
				continue
			}
			if first, taken := owner[name]; taken {
				return catalogue{}, fmt.Errorf("the MCP servers %q and %q both offer %q", first, s.Name, name)
			}
			owner[name] = s.Name
			raw, at := b.stillTheirs(run, limited(server.tool(name, row)), s.ID, row.Name), mcpTarget(s, row.Name, row.Annotations)
			built.answerable[at.name] = raw
			built.reads[name] = at.class == approval.Read && built.allows(at)
			t, refused := gates.gate(raw, at)
			if refused != nil {
				built.Unavailable = append(built.Unavailable, *refused)
				continue
			}
			out.tools = append(out.tools, t)
			out.names[row.ID] = name
			out.byServer[s.Name] = append(out.byServer[s.Name], row.ID)
			group.Tools = append(group.Tools, name)
		}
		if len(group.Tools) > 0 {
			out.groups = append(out.groups, group)
			// Its room's files are the whole server's: not for someone with
			// only some of its tools.
			if s.Url == nil {
				whole, err := b.mayUseWhole(ctx, run, s.ID)
				if err != nil {
					return catalogue{}, fmt.Errorf("reading whether the run's person may use all of %s: %w", s.Name, err)
				}
				if whole {
					out.commands[s.Name] = s
				}
			}
		}
	}
	return out, nil
}

// toolNameShape is what a provider accepts as a tool's name, as the SDK's MCP
// client checks it.
var toolNameShape = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// reservedFor is which of the brain's own tools a run holds, whose names an
// MCP server's tool may not take.
type reservedFor struct{ hub, web, browse, work, reply, ask, show, remember, look bool }

func reserved(name string, r reservedFor) bool {
	switch name {
	// Every run compacts, and the SDK refuses a second read_output.
	case GraphToolName, DelegateToolName, agent.ReadOutputToolName, AttachmentsToolName, ReadAttachmentToolName,
		SendFileToolName, KeepFileToolName, PutFileToolName:
		return true
	// The names the SDK gives the tools that find, describe and run the rest,
	// and open skills: a server's tool under one would stop the run.
	case agent.DescribeToolsName, agent.CallToolName, agent.SkillToolName, agent.SkillResourceToolName:
		return true
	case PlanToolName:
		return r.hub
	case WebSearchToolName, WebFetchToolName:
		return r.web
	// Only where the run holds the brain's: an email server's reply is
	// that server's everywhere else.
	case ReplyToolName:
		return r.reply
	case AskToolName:
		return r.ask
	case ShowToolName:
		return r.show
	case RememberToolName:
		return r.remember
	case BehindToolName:
		return r.look
	case LookToolName:
		return r.look
	}
	if slices.Contains(BrowserToolNames, name) {
		return r.browse
	}
	if slices.Contains(WorkspaceToolNames, name) {
		return r.work
	}
	return false
}

func (b *Builder) connect(ctx context.Context, s db.McpServer, keep mcp.Keeper) (*mcp.Session, error) {
	return dialer{mcp: b.mcp, large: b.large, timeout: b.connectTimeout}.connect(ctx, s, keep)
}

// A dialer opens MCP servers: through what may reach each, its answers
// capped and a large one read in large, its owner's one slot for it (the
// worker's runs and the API's apps each have their own), each connection
// given timeout to open once its server is reached.
type dialer struct {
	mcp     MCPClients
	large   chan struct{}
	timeout time.Duration
}

// connect opens s, keeping its files with keep (nil for none). It is told
// of MCP Apps only where the team has turned the server's apps on: a server
// that knows its host frames a page may say less in words.
func (d dialer) connect(ctx context.Context, s db.McpServer, keep mcp.Keeper) (*mcp.Session, error) {
	address, client, err := d.mcp.Reach(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("the MCP server %q: %w", s.Name, err)
	}
	if client == nil {
		client = &http.Client{}
	}

	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()

	server := mcp.Server{
		Name: s.Name, URL: address, HTTPClient: cappedClient(client, d.large), Bare: s.Bare, Keep: keep,
	}
	if s.Apps {
		server.Extensions = discovery.AppsSettings()
	}
	live, err := mcp.Connect(ctx, server)
	if err != nil {
		return nil, &serverDown{name: s.Name, err: err}
	}
	return live, nil
}

// A serverDown is an MCP server a call could not open. Its message names the
// server and leaves out the address, which can carry a key: the call's error
// is read by the model and by everyone in the session.
type serverDown struct {
	name string
	err  error
}

func (s *serverDown) Error() string {
	cause := s.err
	var dial *url.Error
	if errors.As(cause, &dial) {
		// The address can carry a key, and the run's error is read by the whole session.
		cause = dial.Err
	}
	return fmt.Sprintf("the MCP server %q could not be reached: %v", s.name, cause)
}

func (s *serverDown) Unwrap() error { return s.err }

// limited is t held to toolCallTimeout, through Call, so a tool that answers
// with files as well as text keeps them.
func limited(t agent.Tool) agent.Tool {
	call := t.Call
	t.Invoke = nil
	t.Result = func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
		ctx, cancel := context.WithTimeout(ctx, toolCallTimeout)
		defer cancel()
		r, callable, err := call(ctx, args)
		if !callable {
			return agent.ToolResult{}, fmt.Errorf("%s cannot be called", t.Name)
		}
		return r, err
	}
	return t
}

// delegateSteers is a delegate's system line for what its person writes
// while it works, which reaches it as "The user sent this while you were
// working". Static, so a cached prefix before it still matches.
const delegateSteers = "Your person may write to you while you work: their message arrives as \"The user sent " +
	"this while you were working\". If it is about your work, act on it and answer them with reply. If it " +
	"is for the run that gave you this work, finish and say it in your report."

// withNote is a tool's description with this agent's note on it after. The
// note is model-written, so it is one line of printable text: it cannot open
// a section of its own inside the description.
func withNote(description, note string) string {
	// The same cleaning the improvements API applies before it stores a note.
	note = strings.Join(strings.FieldsFunc(note, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r) || unicode.Is(unicode.Cf, r)
	}), " ")
	if note == "" {
		return description
	}
	if description == "" {
		return "Note for this agent: " + note
	}
	return description + "\n\nNote for this agent: " + note
}

func (b *Builder) skills(ctx context.Context, teamID, agentID uuid.UUID, n *Narrowing) ([]agent.Skill, error) {
	rows, err := b.store.ListGrantedSkills(ctx, agentID)
	if err != nil {
		return nil, fmt.Errorf("reading the agent's skills: %w", err)
	}

	out := make([]agent.Skill, 0, len(rows))
	for _, row := range rows {
		if !n.keepsSkill(row.ID) {
			continue
		}

		files, err := b.store.ListSkillFiles(ctx, row.ID)
		if err != nil {
			return nil, fmt.Errorf("reading the files of skill %q: %w", row.Name, err)
		}

		body := row.Body
		skill := agent.Skill{
			Name:        row.Name,
			Description: row.Description,
			Body:        func(context.Context) (string, error) { return body, nil },
		}
		for _, f := range files {
			skill.Resources = append(skill.Resources, b.resource(teamID, f))
		}
		out = append(out, skill)
	}
	return out, nil
}

func (b *Builder) resource(teamID uuid.UUID, f db.SkillFile) agent.Resource {
	return agent.Resource{
		Name: f.Path,
		Read: func(ctx context.Context) (string, error) {
			if !strings.HasPrefix(f.MediaType, "text/") {
				return "", fmt.Errorf("%s is %s, which cannot be read as text", f.Path, f.MediaType)
			}
			data, err := b.objects.Get(ctx, teamID, f.ObjectKey)
			if err != nil {
				return "", fmt.Errorf("reading %s: %w", f.Path, err)
			}
			return string(data), nil
		},
	}
}
