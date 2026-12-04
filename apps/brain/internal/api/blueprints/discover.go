package blueprints

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/mcpservers"
	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// discoverAtOnce bounds the servers asked for their tools at the same time
// after an apply: each holds its place until it answers or the window ends.
const discoverAtOnce = 4

// applyWindow bounds all the discovery an apply does, however many servers
// it wrote: long enough for one command server's room to start and list,
// and a little over, so a server's own timeout ends before the window does
// and is said as the server's. The apply's answer then has a fixed bound
// its caller can wait for. A server not discovered by then is said, and
// discovered again by hand. Keep the answer, applyWindow and
// mcpservers.WriteBudget, under oa's cli.SlowTimeout.
const applyWindow = discovery.Budget + discovery.Timeout + 5*time.Second

// notInTime is a server the apply's window ended before: nothing is known
// of it, so nothing is recorded on it.
const notInTime = "it was not discovered in time; discover it again"

// Refresher asks a server for its tools and records them: the MCP servers'
// discover, run for each server an apply wrote.
type Refresher interface {
	Refresh(ctx context.Context, row db.McpServer) ([]discovery.Tool, error)
}

// Discovered is what asking a written server for its tools came to: the
// tools by name, or why there are none yet.
type Discovered struct {
	Server string   `json:"server"`
	Tools  []string `json:"tools"`
	Error  string   `json:"error,omitempty"`
}

// discoverWritten asks every server the apply wrote for its tools, so an
// agent granted them can use them at once rather than after someone presses
// discover, all within window. The apply has committed: a failure here is
// reported, never undone.
func discoverWritten(ctx context.Context, logger *slog.Logger, rf Refresher, rows []db.McpServer, window time.Duration) []Discovered {
	out := make([]Discovered, len(rows))
	// The write is done; a caller who leaves should not cut discovery short,
	// but the window does, so the answer comes when it was promised.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), window)
	defer cancel()
	var g errgroup.Group
	g.SetLimit(discoverAtOnce)
	for i, row := range rows {
		g.Go(func() error {
			out[i] = discoverOne(ctx, logger, rf, row)
			return nil
		})
	}
	_ = g.Wait()
	return out
}

func discoverOne(ctx context.Context, logger *slog.Logger, rf Refresher, row db.McpServer) Discovered {
	d := Discovered{Server: row.Name, Tools: []string{}}
	// A server that waited for its turn past the window is not asked.
	if ctx.Err() != nil {
		d.Error = notInTime
		return d
	}
	tools, err := rf.Refresh(ctx, row)
	var f *mcpservers.Failure
	switch {
	case mcpservers.GaveUp(ctx, err):
		// The window ended, which says nothing about the server; Refresh
		// recorded nothing for the same reason.
		d.Error = notInTime
	case err == nil:
		for _, t := range tools {
			d.Tools = append(d.Tools, t.Name)
		}
	case errors.As(err, &f):
		d.Error = f.Message
	case errors.Is(err, mcpservers.ErrChanged):
		d.Error = "the server changed while it was being discovered; discover it again"
	default:
		logger.ErrorContext(ctx, "failed to discover an applied MCP server", "server", row.ID, "error", err)
		d.Error = "the brain could not discover it; discover it again"
	}
	return d
}
