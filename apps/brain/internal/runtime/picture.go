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

// picturing sends a chart's picture to a chat that shows pictures, just before
// the words show posts: drawn once, kept as the conversation's file so a
// retry sends the same bytes, and queued as a file reply marked a picture,
// which a platform shows in the chat. Every step is best effort: a picture
// not drawn, kept or queued leaves the chart's words to say it, and the run
// is never failed for one.
type picturing struct {
	run    db.Run
	keep   func(ctx context.Context, f mcp.File) (mcp.Kept, error)
	queue  func(ctx context.Context, arg db.InsertFileReplyParams) (int64, error)
	sent   func(ctx context.Context, id uuid.UUID) error
	kick   func(call string)
	logger *slog.Logger
	// draw is chartpng.PNG, or what a test puts in its place.
	draw func(context.Context, surface.Chart) ([]byte, error)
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
	png, err := p.draw(ctx, chart)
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
	if err := p.sent(ctx, id); err != nil {
		p.logger.WarnContext(ctx, "a sent picture was not marked as the conversation's", "run", p.run.ID, "file", id, "err", err.Error())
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
// a channel whose chat shows pictures, for a run that posts files to it,
// with somewhere to keep the picture. Where the files can go not being read
// leaves the words alone, logged: a picture is never worth a run.
func (b *Builder) pictureFor(ctx context.Context, run db.Run, says *replying, files fileReach) *picturing {
	if says == nil || !says.toChannel || files == nil || b.files == nil ||
		b.sends.MaxFile == nil || b.sends.Pictures == nil || b.sends.Logger == nil {
		return nil
	}
	reach, err := files()
	if err != nil {
		b.sends.Logger.WarnContext(ctx, "a run's charts will be sent as words alone: where its files go was not read",
			"run", run.ID, "err", err.Error())
		return nil
	}
	if reach.Streamed || !b.sends.Pictures(reach.Provider) || !postsFiles(run, reach, b.sends.MaxFile(reach.Provider)) {
		return nil
	}
	draw := chartpng.PNG
	if b.pictureDraw != nil {
		draw = b.pictureDraw
	}
	keeper := b.files.keeperFor(run)
	p := &picturing{
		run: run, keep: keeper.keepQuietly, queue: b.sends.Store.InsertFileReply,
		sent: b.sends.Store.MarkAttachmentSent, logger: b.sends.Logger, draw: draw,
	}
	if b.kickFile != nil {
		p.kick = func(call string) { b.kickFile(run.ID, call) }
	}
	return p
}
