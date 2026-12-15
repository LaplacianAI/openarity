package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/discovery"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// AppPages is where a run keeps the pages its tools show (MCP Apps). With it,
// a run's call to a tool with a page, on a server whose apps are on, reads
// the page, keeps it by its SHA-256, and writes an app event naming it, for
// the dashboard to frame.
type AppPages struct {
	Store  AppPageStore
	Logger *slog.Logger
}

// AppPageStore is where a run keeps the pages its tools show.
type AppPageStore interface {
	KeepAppPage(ctx context.Context, arg db.KeepAppPageParams) error
}

// WithApps keeps the pages a run's tools show. Without it, a tool with a
// page is called as any other, and only its words are seen.
func (b *Builder) WithApps(a AppPages) *Builder {
	b.apps = &a
	return b
}

// The most of a page kept, and how long its server has to hand it over;
// and the most of what it asks to reach that is passed on, which always
// fits a stream line with the rest of its event.
const (
	MaxAppPageBytes = 2 << 20
	appPageTimeout  = 10 * time.Second
	maxCSPBytes     = 64 << 10
)

// MaxAppRefBytes is the longest ref the stream names an app by,
// <run id>:<seq> (the API's AppRef), which an event is measured with.
const MaxAppRefBytes = 36 + 1 + 10

// showingApps writes one run's app events.
type showingApps struct {
	pages AppPages
	run   db.Run
	note  func(ctx context.Context, kind string, payload any) (int32, error)
}

// appsFor is how run shows a tool's page: nil where the brain keeps none, or
// the run tells nobody anything (saying is nil), or it is a replay or the
// builder's, whose stream nobody draws.
func (b *Builder) appsFor(run db.Run, saying *replying) *showingApps {
	if b.apps == nil || b.replay || run.Builder || saying == nil || saying.note == nil {
		return nil
	}
	return &showingApps{pages: *b.apps, run: run, note: saying.note}
}

// AppEvent is the app event as it is stored: what the stream carries, and
// the server's id, which an app's call finds its server by whatever it has
// been renamed since. App, the ref, is left empty: the stream names the
// event by where it was written, <run id>:<seq>.
type AppEvent struct {
	stream.App
	ServerID uuid.UUID `json:"server_id"`
}

// callShowing calls a tool that has a page, as a run's call is made, and
// then shows the page. Its answer is the run's whatever becomes of the page.
func (l *lazyServer) callShowing(ctx context.Context, live *mcp.Session, row db.ListGrantedMCPToolsRow, args json.RawMessage) (agent.ToolResult, error) {
	res, err := live.CallTool(ctx, row.Name, args)
	if res.Raw != nil {
		l.run.apps.show(ctx, live, shown{
			server: l.server, tool: row.Name, uri: *row.UiResource, input: args, result: res.Raw,
		})
	}
	return res.Result, err
}

// shown is a run's call to a tool with a page, as the page is shown after
// it: the server and tool, the page's address, and the call's input and
// answer, which the page is handed.
type shown struct {
	server        db.McpServer
	tool, uri     string
	input, result json.RawMessage
}

// show reads the page the call names, keeps it, and writes the app event.
// Best effort, as a chart's picture is: what fails is logged, and the
// person sees the call's words alone.
func (a *showingApps) show(ctx context.Context, live *mcp.Session, c shown) {
	if err := a.write(ctx, live, c); err != nil {
		a.pages.Logger.WarnContext(ctx, "a tool's page was not shown; its words were",
			"run_id", a.run.ID, "server", c.server.Name, "tool", c.tool, "error", err)
	}
}

// write is show's work, its failure returned: the page read and kept, and
// the event written naming it.
func (a *showingApps) write(ctx context.Context, live *mcp.Session, c shown) error {
	call, err := callOf(ctx)
	if err != nil {
		return err
	}
	html, csp, err := readPage(ctx, live, c.uri)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(html))
	page := hex.EncodeToString(sum[:])
	if err := a.pages.Store.KeepAppPage(ctx, db.KeepAppPageParams{TeamID: a.run.TeamID, Sha256: page, Html: html}); err != nil {
		return fmt.Errorf("keeping its page: %w", err)
	}
	input := c.input
	if !isObject(input) {
		input = nil
	}
	// Stored as jsonb, which refuses a NUL in a string: the run's own
	// events clip one to U+FFFD, and so does this, the call's id (the
	// model's) included.
	e := fitFrame(stream.App{
		ToolCallID: withoutNUL(call), Agent: a.run.AgentName, Server: c.server.Name, Tool: c.tool,
		Page: page, CSP: jsonWithoutNUL(csp), Input: jsonWithoutNUL(input), Result: jsonWithoutNUL(c.result),
	})
	if _, err := a.note(ctx, string(stream.KindApp), AppEvent{App: e, ServerID: c.server.ID}); err != nil {
		return fmt.Errorf("writing its event: %w", err)
	}
	return nil
}

// readPage is the page a tool names: its server's resource of the extension's
// type, as text, MaxAppPageBytes at most, and the content security policy
// its _meta.ui.csp asks for, when that is an object.
func readPage(ctx context.Context, live *mcp.Session, uri string) (string, json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, appPageTimeout)
	defer cancel()
	contents, err := live.ReadResource(ctx, uri)
	if err != nil {
		return "", nil, err
	}
	c, ok := pageOf(contents, uri)
	if !ok {
		return "", nil, fmt.Errorf("the server answered for %s with no content", uri)
	}
	if !isAppType(c.MIMEType) {
		return "", nil, fmt.Errorf("%s is %q, not %s", uri, c.MIMEType, discovery.AppMIMEType)
	}
	html := c.Text
	if c.Blob != nil {
		html = string(c.Blob)
	}
	switch {
	case len(html) > MaxAppPageBytes:
		return "", nil, fmt.Errorf("%s is %d bytes, more than %d", uri, len(html), MaxAppPageBytes)
	case html == "":
		return "", nil, fmt.Errorf("%s is empty", uri)
	case !utf8.ValidString(html) || strings.ContainsRune(html, 0):
		return "", nil, fmt.Errorf("%s is not text", uri)
	}
	return html, cspOf(c.Meta), nil
}

// pageOf is the content that is the page: the one named by its address, or
// the first when none is.
func pageOf(contents []mcp.ResourceContents, uri string) (mcp.ResourceContents, bool) {
	for _, c := range contents {
		if c.URI == uri {
			return c, true
		}
	}
	if len(contents) == 0 {
		return mcp.ResourceContents{}, false
	}
	return contents[0], true
}

// isAppType is the extension's type, as a server may space or case it.
func isAppType(t string) bool {
	return strings.EqualFold(strings.ReplaceAll(t, " ", ""), discovery.AppMIMEType)
}

// cspOf is a page's _meta.ui.csp when it is an object of maxCSPBytes at
// most, and nothing otherwise: what the stream carries is an object or
// absent, and a page that asks for more is framed as one that asks for
// nothing.
func cspOf(meta json.RawMessage) json.RawMessage {
	var m struct {
		UI struct {
			CSP json.RawMessage `json:"csp"`
		} `json:"ui"`
	}
	if json.Unmarshal(meta, &m) != nil || !isObject(m.UI.CSP) || len(m.UI.CSP) > maxCSPBytes {
		return nil
	}
	return m.UI.CSP
}

// jsonWithoutNUL is raw with every \u0000 in its strings written \ufffd, as clip does
// a run's text. JSON escapes nothing outside a string, so each backslash met
// here begins an escape of two characters, or six for \u.
func jsonWithoutNUL(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(`\u0000`)) {
		return raw
	}
	out := make(json.RawMessage, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' || i+1 >= len(raw) {
			out = append(out, raw[i])
			continue
		}
		if bytes.HasPrefix(raw[i:], []byte(`\u0000`)) {
			out = append(out, `\ufffd`...)
			i += 5
			continue
		}
		out = append(out, raw[i], raw[i+1])
		i++
	}
	return out
}

func isObject(raw json.RawMessage) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(raw, &v) == nil && v != nil
}

// fitFrame is e with as little left out as lets the stream send it in one
// line: whole, or without the result, then the input as well, then the
// content security policy. Measured as the stream will send it, with the
// longest ref and run id it could carry.
func fitFrame(e stream.App) stream.App {
	leaveOut := []func(*stream.App){
		func(*stream.App) {},
		func(e *stream.App) { e.Result = nil },
		func(e *stream.App) { e.Input = nil },
		func(e *stream.App) { e.CSP = nil },
	}
	for _, out := range leaveOut {
		out(&e)
		if fits(e) {
			break
		}
	}
	return e
}

func fits(e stream.App) bool {
	e.App = strings.Repeat("0", MaxAppRefBytes)
	_, err := stream.Frame(stream.Envelope{Seq: math.MaxInt64, RunID: uuid.Max.String(), At: time.Now(), Event: e})
	return !errors.Is(err, stream.ErrFrameTooLong)
}
