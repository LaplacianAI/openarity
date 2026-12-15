package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
)

// runServers are the MCP servers a run may call. Each is opened by the first
// call to one of its tools, so a server the run never calls is never
// reached, and one that is down fails the call that needed it rather than
// the run.
type runServers struct {
	b *Builder
	// keeper keeps the files the run's tools return, or is nil.
	keeper mcp.Keeper
	// apps shows the pages the run's tools name, or is nil (apps.go).
	apps   *showingApps
	mu     sync.Mutex
	open   []*mcp.Session
	closed bool
}

func (r *runServers) server(s db.McpServer) *lazyServer {
	return &lazyServer{run: r, server: s}
}

// keep holds a session for Close, or closes it at once when the run is over.
func (r *runServers) keep(s *mcp.Session) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		_ = s.Close()
		return errors.New("the run is over")
	}
	r.open = append(r.open, s)
	return nil
}

func (r *runServers) close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	for _, s := range r.open {
		_ = s.Close()
	}
	r.open = nil
}

type lazyServer struct {
	run    *runServers
	server db.McpServer

	// mu is held only while opening, so calls to a server already open run
	// side by side.
	mu      sync.Mutex
	session *mcp.Session
}

// opened opens the server once. A failure is not remembered: the next call
// tries again, each try bounded by the connect timeout.
func (l *lazyServer) opened(ctx context.Context) (*mcp.Session, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session != nil {
		return l.session, nil
	}

	live, err := l.run.b.connect(ctx, l.server, l.run.keeper)
	if err != nil {
		return nil, err
	}
	if err := l.run.keep(live); err != nil {
		return nil, err
	}
	l.session = live
	return live, nil
}

// shows is whether a call to row shows its page: a tool that names one, on a
// server whose apps the team has turned on, in a run that shows pages.
func (l *lazyServer) shows(row db.ListGrantedMCPToolsRow) bool {
	return l.run.apps != nil && l.server.Apps && row.UiResource != nil
}

// tool is a tool as discovery recorded it, called on the live server under
// the name the run gives it.
func (l *lazyServer) tool(name string, row db.ListGrantedMCPToolsRow) agent.Tool {
	return agent.Tool{
		Name:        name,
		Description: row.Description,
		Schema:      json.RawMessage(row.InputSchema),
		// Result, not Invoke: the live tool answers with the files it
		// returned as well as its text.
		Result: func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
			live, err := l.opened(ctx)
			if err != nil {
				return agent.ToolResult{}, err
			}
			for _, t := range live.Tools() {
				if t.Name == name && l.shows(row) {
					return l.callShowing(ctx, live, row, args)
				}
				if t.Name == name {
					// An MCP session's tools always have Result, so always a call.
					r, _, err := t.Call(ctx, args)
					return r, err
				}
			}
			return agent.ToolResult{}, fmt.Errorf("the MCP server %q no longer offers %s; discover its tools again", l.server.Name, row.Name)
		},
	}
}
