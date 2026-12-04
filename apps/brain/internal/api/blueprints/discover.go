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
// it wrote. It is long enough for one command server's room to start and
// list its tools, plus 5 seconds, so a server's own timeout ends first and
// is reported as the server's. A server not discovered by then is reported,
// and discovered again by hand. The answer comes within applyWindow +
// api.WriteBudget, which must stay under oa's cli.SlowTimeout: a test pins
// it.
const applyWindow = discovery.Budget + discovery.Timeout + 5*time.Second

// again ends every reason that needs nothing fixed first, only another
// discover; oa reads it to say what to run, as openapi.yaml documents.
const again = "; discover it again"

// notInTime is a server the apply's window ended before: nothing is known
// of it, so nothing is recorded on it. oa prints it as "not discovered in
// time", so it is fixed too.
const notInTime = "it was not discovered in time" + again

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
		d.Error = "the server changed while it was being discovered" + again
	default:
		logger.ErrorContext(ctx, "failed to discover an applied MCP server", "server", row.ID, "error", err)
		d.Error = "the brain could not discover it" + again
	}
	return d
}
