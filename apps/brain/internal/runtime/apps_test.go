package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

const chartPage = "<!doctype html><p>a chart</p>"

// appServer is a real MCP server whose chart tool has a page: what it was
// told it may offer, and the pages it serves, right and wrong.
type appServer struct {
	url  string
	mu   sync.Mutex
	told []string
	// hold keeps each call of slow in progress until it is closed.
	hold chan struct{}
}

func (s *appServer) extensions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.told...)
}

func serveApp(t *testing.T) *appServer {
	t.Helper()

	s := &appServer{hold: make(chan struct{})}
	server := sdk.NewServer(&sdk.Implementation{Name: "charts", Version: "v1"}, &sdk.ServerOptions{
		InitializedHandler: func(_ context.Context, req *sdk.InitializedRequest) {
			raw, _ := json.Marshal(req.Session.InitializeParams().Capabilities.Extensions)
			s.mu.Lock()
			s.told = append(s.told, string(raw))
			s.mu.Unlock()
		},
	})
	server.AddTool(&sdk.Tool{Name: "chart", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{
				Content:           []sdk.Content{&sdk.TextContent{Text: "chart ran"}},
				StructuredContent: map[string]any{"rows": 3},
			}, nil
		})
	server.AddTool(&sdk.Tool{Name: "slow", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, _ *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			select {
			case <-s.hold:
			case <-ctx.Done():
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "slow ran"}}}, nil
		})
	server.AddTool(&sdk.Tool{Name: "big", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: strings.Repeat("a", largeAnswer+1)}}}, nil
		})
	server.AddTool(&sdk.Tool{Name: "nul", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "a\x00b"}}}, nil
		})
	server.AddTool(&sdk.Tool{Name: "broken", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: "no data"}}}, nil
		})
	page := func(uri, mime, text string, meta sdk.Meta) {
		server.AddResource(&sdk.Resource{URI: uri, Name: uri, MIMEType: mime},
			func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
				return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{{URI: uri, MIMEType: mime, Text: text, Meta: meta}}}, nil
			})
	}
	csp := sdk.Meta{"ui": map[string]any{"csp": map[string]any{"connectDomains": []any{"https://api.example"}}}}
	page("ui://chart/view", "text/html;profile=mcp-app", chartPage, csp)
	page("ui://chart/plain", "text/html", chartPage, nil)
	page("ui://chart/big", "text/html;profile=mcp-app", strings.Repeat("a", MaxAppPageBytes+1), nil)
	page("ui://chart/odd-csp", "text/html;profile=mcp-app", chartPage, sdk.Meta{"ui": map[string]any{"csp": "everything"}})
	page("ui://chart/nul-csp", "text/html;profile=mcp-app", chartPage, sdk.Meta{"ui": map[string]any{"csp": map[string]any{
		"connectDomains": []any{"https://a\x00.example"},
	}}})
	page("ui://chart/huge-csp", "text/html;profile=mcp-app", chartPage, sdk.Meta{"ui": map[string]any{"csp": map[string]any{
		"connectDomains": []any{strings.Repeat("a", maxCSPBytes)},
	}}})

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	h := httptest.NewServer(handler)
	t.Cleanup(func() {
		h.CloseClientConnections()
		h.Close()
	})
	s.url = h.URL
	return s
}

type fakeAppPages struct {
	mu   sync.Mutex
	kept []db.KeepAppPageParams
}

func (f *fakeAppPages) KeepAppPage(_ context.Context, arg db.KeepAppPageParams) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept = append(f.kept, arg)
	return nil
}

// showedApps is what a call showed: the pages kept, the events written, and what
// was logged.
type showedApps struct {
	pages  []db.KeepAppPageParams
	events []AppEvent
	kinds  []string
	logged string
}

// callApp has a run call tool on srv, which names uri as its page (none
// when empty), on a server whose apps are on or off.
func callApp(t *testing.T, srv *appServer, apps bool, tool, uri, args string) (agent.ToolResult, showedApps, error) {
	t.Helper()
	return callAppAs(t, srv, apps, "c1", tool, uri, args)
}

// callAppAs is callApp, the call named id as the model named it.
func callAppAs(t *testing.T, srv *appServer, apps bool, id, tool, uri, args string) (agent.ToolResult, showedApps, error) {
	t.Helper()

	f := newFixture()
	pages := &fakeAppPages{}
	var log bytes.Buffer
	var mu sync.Mutex
	var out showedApps
	run := &runServers{b: f.builder, apps: &showingApps{
		pages: AppPages{Store: pages, Logger: slog.New(slog.NewTextHandler(&log, nil))},
		run:   f.run,
		note: func(_ context.Context, kind string, payload any) (int32, error) {
			mu.Lock()
			defer mu.Unlock()
			out.kinds = append(out.kinds, kind)
			e, ok := payload.(AppEvent)
			if !ok {
				t.Errorf("wrote a %T, want an AppEvent", payload)
			}
			out.events = append(out.events, e)
			return int32(len(out.events)), nil
		},
	}}
	t.Cleanup(run.close)

	url := srv.url
	server := db.McpServer{ID: uuid.New(), TeamID: f.run.TeamID, Name: "charts", Url: &url, Apps: apps}
	row := db.ListGrantedMCPToolsRow{ID: uuid.New(), McpServerID: server.ID, Name: tool, InputSchema: []byte(`{"type":"object"}`)}
	if uri != "" {
		row.UiResource = &uri
	}
	res, err := run.server(server).tool("charts__"+tool, row).Result(agent.WithToolCallID(t.Context(), id), json.RawMessage(args))
	out.pages, out.logged = pages.kept, log.String()
	return res, out, err
}

// A run's call to a tool with a page, on a server whose apps are on, is
// answered as any call is, and its page is read, kept by its hash and named
// in an app event: with what it asked to reach, the call's input and the
// server's answer as it sent it.
func TestAToolsPageIsKeptAndShown(t *testing.T) {
	t.Parallel()

	srv := serveApp(t)
	res, got, err := callApp(t, srv, true, "chart", "ui://chart/view", `{"q":"spend"}`)
	if err != nil || res.Output != "chart ran" {
		t.Fatalf("the call answered %+v, %v; want its words", res, err)
	}
	sum := sha256.Sum256([]byte(chartPage))
	hash := hex.EncodeToString(sum[:])
	if len(got.pages) != 1 || got.pages[0].Sha256 != hash || got.pages[0].Html != chartPage {
		t.Fatalf("kept %+v, want the page once by its hash", got.pages)
	}
	if len(got.events) != 1 || got.kinds[0] != string(stream.KindApp) {
		t.Fatalf("wrote %v, want one app event", got.kinds)
	}
	e := got.events[0]
	if e.ToolCallID != "c1" || e.Server != "charts" || e.Tool != "chart" || e.Page != hash || e.App.App != "" ||
		e.ServerID == uuid.Nil || string(e.Input) != `{"q":"spend"}` || string(e.CSP) != `{"connectDomains":["https://api.example"]}` {
		t.Errorf("event %+v", e)
	}
	var result struct {
		Structured map[string]any `json:"structuredContent"`
	}
	if json.Unmarshal(e.Result, &result) != nil || result.Structured["rows"] != float64(3) {
		t.Errorf("the event's result is %s, want the server's answer whole", e.Result)
	}
	if told := srv.extensions(); len(told) != 1 || !strings.Contains(told[0], `"io.modelcontextprotocol/ui"`) {
		t.Errorf("the server was told %v, want the apps extension", told)
	}
}

// A server whose apps are off is called as before: never told the client
// takes apps, its page never read.
func TestAServerWhoseAppsAreOffShowsNoPage(t *testing.T) {
	t.Parallel()

	srv := serveApp(t)
	res, got, err := callApp(t, srv, false, "chart", "ui://chart/view", `{}`)
	if err != nil || res.Output != "chart ran" {
		t.Fatalf("the call answered %+v, %v", res, err)
	}
	if len(got.pages) != 0 || len(got.events) != 0 {
		t.Errorf("kept %d pages and wrote %d events, want none", len(got.pages), len(got.events))
	}
	if told := srv.extensions(); len(told) != 1 || strings.Contains(told[0], "modelcontextprotocol/ui") {
		t.Errorf("the server was told %v, want no apps extension", told)
	}
}

// A tool that names no page shows none, whatever its server's apps.
func TestAToolWithNoPageShowsNone(t *testing.T) {
	t.Parallel()

	_, got, err := callApp(t, serveApp(t), true, "chart", "", `{}`)
	if err != nil || len(got.pages) != 0 || len(got.events) != 0 {
		t.Errorf("err %v, %d pages, %d events; want the call alone", err, len(got.pages), len(got.events))
	}
}

// A tool's own error is the run's, and its page is still showedApps: the page is
// handed the answer, error and all.
func TestAToolsOwnErrorStillShowsItsPage(t *testing.T) {
	t.Parallel()

	_, got, err := callApp(t, serveApp(t), true, "broken", "ui://chart/view", `{}`)
	if err == nil || !strings.Contains(err.Error(), "no data") {
		t.Fatalf("err = %v, want the tool's own", err)
	}
	if len(got.events) != 1 || !strings.Contains(string(got.events[0].Result), `"isError":true`) {
		t.Errorf("events %+v, want one with the error as sent", got.events)
	}
}

// A page that is not one the extension describes is not kept or shown; the
// call's words stand, and why is logged.
func TestAPageThatIsNotAnAppIsNotShown(t *testing.T) {
	t.Parallel()

	srv := serveApp(t)
	for name, uri := range map[string]string{
		"plain html": "ui://chart/plain",
		"too large":  "ui://chart/big",
		"not there":  "ui://chart/missing",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			res, got, err := callApp(t, srv, true, "chart", uri, `{}`)
			if err != nil || res.Output != "chart ran" {
				t.Fatalf("the call answered %+v, %v; want its words", res, err)
			}
			if len(got.pages) != 0 || len(got.events) != 0 {
				t.Errorf("kept %d pages and wrote %d events, want none", len(got.pages), len(got.events))
			}
			if !strings.Contains(got.logged, "a tool's page was not shown") {
				t.Errorf("logged %q, want why", got.logged)
			}
		})
	}
}

// What a page asks to reach is an object or nothing; an input that is not
// an object (null: the SDK refuses any other before calling) is left out,
// as the stream's schema has it.
func TestWhatIsNotAnObjectIsLeftOut(t *testing.T) {
	t.Parallel()

	_, got, err := callApp(t, serveApp(t), true, "chart", "ui://chart/odd-csp", `null`)
	if err != nil || len(got.events) != 1 {
		t.Fatalf("err %v, %d events", err, len(got.events))
	}
	if e := got.events[0]; e.CSP != nil || e.Input != nil {
		t.Errorf("event csp %s, input %s; want none", e.CSP, e.Input)
	}
}

// An event the stream could not send in one line is sent with as little
// left out as lets it: the result first, then the input, then the policy.
// Each part is a sixth of the frame in '<', which JSON writes six times as
// long, so each alone takes the line past MaxFrame.
func TestAnAppEventLeavesOutWhatTheStreamCannotSend(t *testing.T) {
	t.Parallel()

	huge := json.RawMessage(`{"t":"` + strings.Repeat("<", stream.MaxFrame/6+1) + `"}`)
	small := json.RawMessage(`{"t":"ok"}`)
	base := stream.App{ToolCallID: "c1", Agent: "a", Server: "s", Tool: "t", Page: strings.Repeat("0", 64)}
	for name, c := range map[string]struct {
		in, want stream.App
	}{
		"all fits": {
			in:   with(base, small, small, small),
			want: with(base, small, small, small),
		},
		"the result": {
			in:   with(base, small, small, huge),
			want: with(base, small, small, nil),
		},
		"the input as well": {
			in:   with(base, small, huge, small),
			want: with(base, small, nil, nil),
		},
		"the policy as well": {
			in:   with(base, huge, small, small),
			want: with(base, nil, nil, nil),
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := fitFrame(c.in)
			if string(got.CSP) != string(c.want.CSP) || string(got.Input) != string(c.want.Input) ||
				string(got.Result) != string(c.want.Result) {
				t.Errorf("kept csp %d, input %d, result %d bytes; want %d, %d, %d",
					len(got.CSP), len(got.Input), len(got.Result), len(c.want.CSP), len(c.want.Input), len(c.want.Result))
			}
		})
	}
}

func with(e stream.App, csp, input, result json.RawMessage) stream.App {
	e.CSP, e.Input, e.Result = csp, input, result
	return e
}

// A page that asks to reach more than maxCSPBytes is shown as one that asks
// for nothing: framed, reaching nowhere.
func TestAPageAskingTooMuchIsShownAskingNothing(t *testing.T) {
	_, got, err := callApp(t, serveApp(t), true, "chart", "ui://chart/huge-csp", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.events) != 1 || got.events[0].CSP != nil {
		t.Fatalf("wrote %+v, want one app event asking for nothing", got.events)
	}
}

// A NUL in a call's answer, which jsonb refuses, is written U+FFFD, as a
// run's own text is, so the page is still shown.
func TestANULInACallsAnswerIsShownAsAReplacement(t *testing.T) {
	_, got, err := callApp(t, serveApp(t), true, "nul", "ui://chart/view", `{"q":"a\u0000"}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.events) != 1 {
		t.Fatalf("wrote %d events, want 1", len(got.events))
	}
	e := got.events[0]
	for what, raw := range map[string]json.RawMessage{"result": e.Result, "input": e.Input} {
		if bytes.Contains(raw, []byte(`\u0000`)) || !bytes.Contains(raw, []byte(`\ufffd`)) {
			t.Errorf("%s %s, want its NUL replaced", what, raw)
		}
	}
}

func TestJSONWithoutNULLeavesEverythingElseAsItWas(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`{"a":"x\u0000y"}`:   `{"a":"x\ufffdy"}`,
		`{"a":"\\u0000"}`:    `{"a":"\\u0000"}`,  // a backslash, then the text u0000
		`{"a":"\\\u0000"}`:   `{"a":"\\\ufffd"}`, // a backslash, then a NUL
		`{"a":"\u00001"}`:    `{"a":"\ufffd1"}`,
		`{"a":"\"\u0000\""}`: `{"a":"\"\ufffd\""}`,
		`{"a":"plain"}`:      `{"a":"plain"}`,
		``:                   ``,
	} {
		if got := string(jsonWithoutNUL(json.RawMessage(in))); got != want {
			t.Errorf("jsonWithoutNUL(%s) = %s, want %s", in, got, want)
		}
	}
}

// A NUL in what the page asks to reach, or in the call's id as the model
// named it, is written U+FFFD too, and the page shown.
func TestANULInAPagesCSPOrItsCallIsShownAsAReplacement(t *testing.T) {
	_, got, err := callAppAs(t, serveApp(t), true, "c\x001", "chart", "ui://chart/nul-csp", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.events) != 1 {
		t.Fatalf("wrote %d events, want 1", len(got.events))
	}
	e := got.events[0]
	if bytes.Contains(e.CSP, []byte(`\u0000`)) || !bytes.Contains(e.CSP, []byte(`\ufffd`)) {
		t.Errorf("csp %s, want its NUL replaced", e.CSP)
	}
	if e.ToolCallID != "c\uFFFD1" {
		t.Errorf("call id %q, want its NUL replaced", e.ToolCallID)
	}
}
