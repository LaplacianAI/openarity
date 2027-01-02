package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/access"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
)

// A run is given only the tools its person may use (access): what they may
// not is never the agent's to call, so there is nothing to talk it into and
// nothing to approve. Approvals come after, for the tools that are left.

// AccessStore is who can use what, read as a run is built and again at each
// call.
type AccessStore interface {
	access.Store
	MayUseServerTool(ctx context.Context, arg db.MayUseServerToolParams) (bool, error)
	MayUseWholeServer(ctx context.Context, arg db.MayUseWholeServerParams) (bool, error)
	MayUseSandbox(ctx context.Context, arg db.MayUseSandboxParams) (bool, error)
	NoteHeldLevels(ctx context.Context, runID uuid.UUID) error
}

const notTheirs = "the person this run is for may not use it"

// errNoLonger answers a call to a tool whose person lost it since the run was
// built.
var errNoLonger = errors.New("not made: the person you are working for may no longer use this here. " +
	"Tell them so, and that an admin can change it. Do not try another way")

// usableBy is a server's tools that someone may use.
func usableBy(may access.Held, tools []db.ListGrantedMCPToolsRow) []db.ListGrantedMCPToolsRow {
	var out []db.ListGrantedMCPToolsRow
	for _, t := range tools {
		if may.May(access.Level(t.UsedBy)) {
			out = append(out, t)
		}
	}
	return out
}

// keptBack is what an agent holds and was not given, as its person may not
// use it: the sandbox, whole servers, and tools of servers they have others of.
type keptBack struct {
	sandbox bool
	servers []string
	tools   []string
}

// mostKept is how many tools kept back are named, in a run's trace and to
// its agent.
const mostKept = 12

// leftOut notes what of a server's tools was kept back, and is the trace's
// line of it; nil for nothing.
func (k *keptBack) leftOut(server string, all, theirs []db.ListGrantedMCPToolsRow) *Unavailable {
	switch {
	case len(theirs) == len(all):
		return nil
	case len(theirs) == 0:
		k.servers = append(k.servers, server)
		return &Unavailable{Name: server, Reason: notTheirs}
	}
	given := map[uuid.UUID]bool{}
	for _, t := range theirs {
		given[t.ID] = true
	}
	var names []string
	for _, t := range all {
		if !given[t.ID] {
			names = append(names, t.Name)
			k.tools = append(k.tools, server+"'s "+t.Name)
		}
	}
	return &Unavailable{Name: server, Reason: "the person this run is for may not use " + inShort(names)}
}

// inShort is names in a line, the first of them where they are many.
func inShort(names []string) string {
	if len(names) > mostKept {
		return strings.Join(names[:mostKept], ", ") + fmt.Sprintf(" and %d more", len(names)-mostKept)
	}
	return strings.Join(names, ", ")
}

// told is what the agent hears of it, or "": with the person's message and
// not in the system prompt, which every person's runs share the cache of.
func (k *keptBack) told() string {
	var what []string
	if k.sandbox {
		what = append(what, "the sandbox (running commands, and files of its own)")
	}
	what = append(what, k.servers...)
	what = append(what, k.tools...)
	if len(what) == 0 {
		return ""
	}
	return "[Not for the person you are working for, by their role here: " + inShort(what) + ". You were not given them. " +
		"If they ask for something that needs one, say plainly that their role cannot use it here and that an admin can " +
		"change that, then do what you can without it. Do not try to reach it another way, or hand it to another agent.]"
}

// stillTheirs asks again, at each call, whether the run's person may use a
// server's tool: a role or a level changed while a run works holds from its
// next call, and for one approved meanwhile.
func (b *Builder) stillTheirs(run db.Run, t agent.Tool, server uuid.UUID, tool string) agent.Tool {
	return ifTheyMay(t, func(ctx context.Context) (bool, error) {
		return b.mayUseTool(ctx, run, server, tool)
	})
}

func (b *Builder) mayUseTool(ctx context.Context, run db.Run, server uuid.UUID, tool string) (bool, error) {
	may, err := b.store.MayUseServerTool(ctx, db.MayUseServerToolParams{Person: run.UserID, ServerID: server, Tool: tool})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // The server was deleted.
	}
	return may, err
}

// stillInRoom is stillTheirs for the sandbox.
func (b *Builder) stillInRoom(run db.Run, t agent.Tool) agent.Tool {
	return ifTheyMay(t, func(ctx context.Context) (bool, error) {
		return b.store.MayUseSandbox(ctx, db.MayUseSandboxParams{Person: run.UserID, TeamID: run.TeamID})
	})
}

// mayUseWhole is whether the run's person may use all of a server: it, and
// each tool set apart from it.
func (b *Builder) mayUseWhole(ctx context.Context, run db.Run, server uuid.UUID) (bool, error) {
	may, err := b.store.MayUseWholeServer(ctx, db.MayUseWholeServerParams{Person: run.UserID, ServerID: server})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil // The server was deleted.
	}
	return may, err
}

// mayKeep is what keep_file asks of the room a file is in: the workspace is
// the sandbox's, and a command server's room is the whole server's, as any
// of its tools may have written there.
func (b *Builder) mayKeep(run db.Run) func(context.Context, *db.McpServer) (bool, error) {
	return func(ctx context.Context, server *db.McpServer) (bool, error) {
		if server != nil {
			return b.mayUseWhole(ctx, run, server.ID)
		}
		return b.store.MayUseSandbox(ctx, db.MayUseSandboxParams{Person: run.UserID, TeamID: run.TeamID})
	}
}

// theirs is why a call to tool is not made, from whether its person may make
// it; nil to make it.
func theirs(tool string, ok bool, err error) error {
	if err != nil {
		return fmt.Errorf("not made: whether the person may use %s could not be read: %w", tool, err)
	}
	if !ok {
		return errNoLonger
	}
	return nil
}

// ifTheyMay is t made only if may says so now, answering as t does.
func ifTheyMay(t agent.Tool, may func(ctx context.Context) (bool, error)) agent.Tool {
	name := t.Name
	check := func(ctx context.Context) error {
		ok, err := may(ctx)
		return theirs(name, ok, err)
	}
	if invoke := t.Invoke; invoke != nil {
		t.Invoke = func(ctx context.Context, args json.RawMessage) (string, error) {
			if err := check(ctx); err != nil {
				return "", err
			}
			return invoke(ctx, args)
		}
	}
	if result := t.Result; result != nil {
		t.Result = func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
			if err := check(ctx); err != nil {
				return agent.ToolResult{}, err
			}
			return result(ctx, args)
		}
	}
	return t
}
