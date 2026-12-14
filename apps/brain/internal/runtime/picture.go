package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface/chartpng"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
)

// pictureName is what a chart's picture is called among the conversation's
// files.
const pictureName = "chart.png"

// picturing sends a chart's picture to a chat that takes files, just before
// the words show posts: drawn once, kept as the conversation's file so a
// retry sends the same bytes, and queued as a file reply marked a picture,
// which a platform shows in the chat. Every step is best effort: a picture
// not drawn, kept or queued leaves the chart's words to say it, and the run
// is never failed for one.
type picturing struct {
	run    db.Run
	keep   func(ctx context.Context, f mcp.File) (mcp.Kept, error)
	queue  func(ctx context.Context, arg db.InsertFileReplyParams) (int64, error)
	kick   func(call string)
	logger *slog.Logger
	// draw stands in for chartpng.PNG in a test.
	draw func(surface.Chart) ([]byte, error)
}

// post sends the picture of the surface's first chart, if it has one.
func (p *picturing) post(ctx context.Context, call string, surf surface.Surface) {
	chart, ok := surf.FirstChart()
	if !ok {
		return
	}
	if err := p.send(ctx, call, chart); err != nil {
		p.logger.WarnContext(ctx, "a chart's picture was not sent; its words were",
			"run", p.run.ID, "call", call, "err", err.Error())
	}
}

func (p *picturing) send(ctx context.Context, call string, chart surface.Chart) error {
	draw := p.draw
	if draw == nil {
		draw = chartpng.PNG
	}
	png, err := draw(chart)
	if errors.Is(err, chartpng.ErrText) {
		// Words in a script the picture cannot draw: the words alone, as
		// planned, so nothing to warn of.
		return nil
	}
	if err != nil {
		return fmt.Errorf("drawing it: %w", err)
	}
	kept, err := p.keep(ctx, mcp.File{Data: png, Name: pictureName, Tool: ShowToolName})
	if err != nil {
		return fmt.Errorf("keeping it: %w", err)
	}
	id, err := uuid.Parse(kept.ID)
	if err != nil {
		return fmt.Errorf("keeping it: the file's id %q: %w", kept.ID, err)
	}
	// A struct of a string and a bool: Marshal cannot fail.
	detail, _ := json.Marshal(struct {
		Caption string `json:"caption,omitempty"`
		Picture bool   `json:"picture"`
	}{captionFor(chart), true})
	n, err := p.queue(ctx, db.InsertFileReplyParams{RunID: p.run.ID, AttachmentID: id, CallID: call, Detail: detail})
	if err != nil {
		return fmt.Errorf("queuing it: %w", err)
	}
	if n > 0 && p.kick != nil {
		p.kick(call)
	}
	return nil
}

// captionFor is the line sent with the picture: the chart's title, one line
// of at most 200 characters, which every platform's caption takes whole.
func captionFor(c surface.Chart) string {
	caption, _ := captionOf(c.Title) //nolint:errcheck // a title is within every caption's length
	return caption
}

// pictureFor is how show sends a chart's picture for run, or nil: only to
// a channel whose provider takes files, for a run that posts to it, with
// somewhere to keep the picture.
func (b *Builder) pictureFor(ctx context.Context, run db.Run, says *replying) (*picturing, error) {
	if says == nil || !says.toChannel || b.files == nil || b.sends == nil ||
		b.sends.Store == nil || b.sends.MaxFile == nil || b.sends.Logger == nil {
		return nil, nil
	}
	reach, err := b.sends.Store.GetSessionFileReach(ctx, run.SessionID)
	if err != nil {
		return nil, fmt.Errorf("reading where the conversation's files can go: %w", err)
	}
	if reach.Streamed || !reach.Postable || !run.ReplyToChannel || b.sends.MaxFile(reach.Provider) <= 0 {
		return nil, nil
	}
	keeper := b.files.keeperFor(run)
	p := &picturing{run: run, keep: keeper.Keep, queue: b.sends.Store.InsertFileReply, logger: b.sends.Logger, draw: b.pictureDraw}
	if b.kickFile != nil {
		p.kick = func(call string) { b.kickFile(run.ID, call) }
	}
	return p, nil
}
