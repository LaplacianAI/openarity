package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const uiExtension = "io.modelcontextprotocol/ui"

// told is a tool that answers with the capabilities the client said it has
// when it connected, as JSON.
func told() tool {
	return tool{name: "told", handler: func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		raw, _ := json.Marshal(req.Session.InitializeParams().Capabilities)
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(raw)}}}, nil
	}}
}

// A client says which extensions it supports when it connects, so a server
// offers what one adds, such as a tool's screen, only to a client that can
// show it. Naming some drops the SDK's default that roots say when they
// change, as this client lists none and the protocol deprecates them;
// naming none says the SDK's default alone.
func TestTheExtensionsNamedAreSaidAtConnect(t *testing.T) {
	url := serve(t, told())
	for name, tc := range map[string]struct {
		extensions map[string]map[string]any
		want       string
	}{
		"one": {
			map[string]map[string]any{uiExtension: {"mimeTypes": []string{"text/html;profile=mcp-app"}}},
			`{"extensions":{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}},"roots":{}}`,
		},
		"one with no settings": {
			map[string]map[string]any{uiExtension: nil},
			`{"extensions":{"io.modelcontextprotocol/ui":{}},"roots":{}}`,
		},
		"none": {nil, `{"roots":{"listChanged":true}}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := find(t, connect(t, Server{Name: "s", URL: url, Extensions: tc.extensions}), "s__told")(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("the server was told\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// The settings are copied as Connect reads them: a caller changing its map
// afterwards changes nothing the session holds or said.
func TestTheExtensionsSettingsAreCopied(t *testing.T) {
	settings := map[string]any{"mimeTypes": []string{"text/html;profile=mcp-app"}}
	s := connect(t, Server{Name: "s", URL: serve(t, told()), Extensions: map[string]map[string]any{uiExtension: settings}})
	settings["mimeTypes"] = []string{"text/plain"}
	got, err := find(t, s, "s__told")(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "text/html;profile=mcp-app") {
		t.Errorf("the server was told %s", got)
	}
}

// viewAnswer is a tool answering with text, structured content and _meta, as
// a tool with a screen does for its view; pad makes its text that long.
func viewAnswer(isError bool, pad int) sdk.ToolHandler {
	return func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{
			Content:           []sdk.Content{&sdk.TextContent{Text: "3 open" + strings.Repeat(" ", pad)}},
			StructuredContent: map[string]any{"open": 3},
			Meta:              sdk.Meta{"trace": "t1"},
			IsError:           isError,
		}, nil
	}
}

type sentAnswer struct {
	Content           []map[string]any `json:"content"`
	StructuredContent map[string]any   `json:"structuredContent"`
	Meta              map[string]any   `json:"_meta"`
	IsError           bool             `json:"isError"`
}

// CallTool calls a tool by the server's own name and hands back its answer
// twice: as a run reads it, and whole as the server sent it, which a view
// needs and a run's text drops.
func TestCallToolAnswersAsARunReadsItAndAsSent(t *testing.T) {
	for name, bare := range map[string]bool{"prefixed": false, "bare": true} {
		t.Run(name, func(t *testing.T) {
			s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(false, 0)}), Bare: bare})
			c, err := s.CallTool(t.Context(), "count", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if c.Result.Output != "3 open" {
				t.Errorf("Result = %+v", c.Result)
			}
			var got sentAnswer
			if err := json.Unmarshal(c.Raw, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Content) != 1 {
				t.Errorf("content = %v", got.Content)
			}
			if got.StructuredContent["open"] != 3.0 {
				t.Errorf("structuredContent = %v", got.StructuredContent)
			}
			if got.Meta["trace"] != "t1" {
				t.Errorf("_meta = %v", got.Meta)
			}
		})
	}
}

// A tool's own error is an error, as for a run, and the server's answer is
// still handed back whole, so a view can show it.
func TestCallToolHandsBackAToolsOwnError(t *testing.T) {
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(true, 0)})})
	c, err := s.CallTool(t.Context(), "count", nil)
	if err == nil || err.Error() != "3 open" {
		t.Errorf("err = %v, want the tool's text", err)
	}
	var got sentAnswer
	if json.Unmarshal(c.Raw, &got) != nil || !got.IsError {
		t.Errorf("Raw = %s, want the error as sent", c.Raw)
	}
	if c.Result.Output != "" {
		t.Errorf("Result = %+v, want none", c.Result)
	}
}

// What cannot be called is refused with nothing handed back: a tool the
// server does not offer (a name given prefixed is one), arguments that are
// not an object, a call whose context has ended.
func TestCallToolRefusesWhatCannotBeCalled(t *testing.T) {
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(false, 0)})})
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	for name, tc := range map[string]struct {
		ctx  context.Context
		tool string
		args string
	}{
		"no such tool":            {t.Context(), "nope", `{}`},
		"a name given prefixed":   {t.Context(), "s__count", `{}`},
		"arguments not an object": {t.Context(), "count", `[1]`},
		"an ended context":        {ended, "count", `{}`},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := s.CallTool(tc.ctx, tc.tool, json.RawMessage(tc.args))
			if err == nil {
				t.Fatal("called")
			}
			if c.Raw != nil || c.Result.Output != "" {
				t.Errorf("handed back %+v", c)
			}
		})
	}
}

// An answer past MaxRawBytes is not handed back, an error's or a success's,
// and none of its files is kept; a run's call of the same tool, which hands
// back no raw answer, is not held to it.
func TestAnAnswerTooLargeIsNotHandedBack(t *testing.T) {
	for name, isError := range map[string]bool{"a success": false, "an error": true} {
		t.Run(name, func(t *testing.T) {
			k := &fakeKeeper{}
			s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "big", handler: viewAnswer(isError, MaxRawBytes)}), Keep: k})
			c, err := s.CallTool(t.Context(), "big", nil)
			if !errors.Is(err, ErrRawTooLarge) {
				t.Errorf("err = %v, want ErrRawTooLarge", err)
			}
			if c.Raw != nil || c.Result.Output != "" || len(k.files) != 0 {
				t.Errorf("handed back %d bytes, %q, kept %d", len(c.Raw), c.Result.Output, len(k.files))
			}
		})
	}
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "big", handler: viewAnswer(false, MaxRawBytes)})})
	got, err := find(t, s, "s__big")(t.Context(), nil)
	if err != nil || !strings.HasPrefix(got, "3 open") {
		t.Errorf("a run's call = %d bytes, %v", len(got), err)
	}
}

// A person's call keeps a tool's files as a run's does, named for the tool
// as a run knows it, with no run in its context.
func TestCallToolKeepsFilesAsARunsCallDoes(t *testing.T) {
	k := &fakeKeeper{}
	image := func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"}}}, nil
	}
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "snap", handler: image}), Keep: k})
	c, err := s.CallTool(t.Context(), "snap", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(k.files) != 1 || k.files[0].Tool != "s__snap" {
		t.Fatalf("kept %+v", k.files)
	}
	if !strings.Contains(c.Result.Output, "file k1") {
		t.Errorf("Output = %q, want the file named by its id", c.Result.Output)
	}
}

// serveResource stands up a server with one resource answering contents.
func serveResource(t *testing.T, uri string, contents ...*sdk.ResourceContents) string {
	t.Helper()
	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "v1"}, nil)
	server.AddResource(&sdk.Resource{URI: uri, Name: "r"}, func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return &sdk.ReadResourceResult{Contents: contents}, nil
	})
	httpServer := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

// A resource is read by its URI, each content with its text or its bytes,
// its type and its _meta as the server gave them: a tool's screen and the
// domains it asks to reach.
func TestAResourceIsReadWithItsMeta(t *testing.T) {
	const uri = "ui://board/view.html"
	url := serveResource(t, uri,
		&sdk.ResourceContents{
			URI: uri, MIMEType: "text/html;profile=mcp-app", Text: "<p>hi</p>",
			Meta: sdk.Meta{"ui": map[string]any{"csp": map[string]any{"connectDomains": []string{"https://api.example.com"}}}},
		},
		&sdk.ResourceContents{URI: uri + "#logo", MIMEType: "image/png", Blob: pngBytes},
	)
	got, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), uri)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("read %d contents, want 2", len(got))
	}
	page, logo := got[0], got[1]
	if page.URI != uri || page.MIMEType != "text/html;profile=mcp-app" || page.Text != "<p>hi</p>" || page.Blob != nil {
		t.Errorf("page = %+v", page)
	}
	if string(page.Meta) != `{"ui":{"csp":{"connectDomains":["https://api.example.com"]}}}` {
		t.Errorf("page _meta = %s", page.Meta)
	}
	if logo.MIMEType != "image/png" || string(logo.Blob) != string(pngBytes) || logo.Text != "" || logo.Meta != nil {
		t.Errorf("logo = %+v", logo)
	}
}

// A resource the server does not have is an error naming it; one past
// MaxResourceBytes is refused.
func TestAResourceNotReadIsAnError(t *testing.T) {
	url := serveResource(t, "ui://a", &sdk.ResourceContents{URI: "ui://a", Text: "x"})
	if _, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), "ui://b"); err == nil || !strings.Contains(err.Error(), "ui://b") {
		t.Errorf("err = %v, want one naming ui://b", err)
	}
	half := strings.Repeat("x", MaxResourceBytes/2+1)
	url = serveResource(t, "ui://big", &sdk.ResourceContents{URI: "ui://big", Text: half}, &sdk.ResourceContents{URI: "ui://big", Text: half})
	if got, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), "ui://big"); !errors.Is(err, ErrResourceTooLarge) || got != nil {
		t.Errorf("ReadResource = %d contents, %v; want ErrResourceTooLarge", len(got), err)
	}
}
