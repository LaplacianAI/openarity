package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const uiExtension = "io.modelcontextprotocol/ui"

// told is a tool that answers with the extensions the client said it
// supports when it connected, as JSON.
func told() tool {
	return tool{name: "told", handler: func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		caps := req.Session.InitializeParams().Capabilities
		raw, _ := json.Marshal(caps.Extensions)
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(raw)}}}, nil
	}}
}

// A client says which extensions it supports when it connects, so a server
// offers what one adds, such as a tool's screen, only to a client that can
// show it; with none named, it says none.
func TestTheExtensionsNamedAreSaidAtConnect(t *testing.T) {
	url := serve(t, told())
	ui := map[string]map[string]any{uiExtension: {"mimeTypes": []string{"text/html;profile=mcp-app"}}}
	got, err := find(t, connect(t, Server{Name: "s", URL: url, Extensions: ui}), "s__told")(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}` {
		t.Errorf("the server was told %s", got)
	}
	got, err = find(t, connect(t, Server{Name: "s", URL: url}), "s__told")(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != "null" {
		t.Errorf("with none named, the server was told %s", got)
	}
}

// structured answers with text, structured content and _meta, as a tool
// with a screen does for its view.
func structured(isError bool) sdk.ToolHandler {
	return func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{
			Content:           []sdk.Content{&sdk.TextContent{Text: "3 open"}},
			StructuredContent: map[string]any{"open": 3},
			Meta:              sdk.Meta{"trace": "t1"},
			IsError:           isError,
		}, nil
	}
}

// CallTool calls a tool by the server's own name and hands back its answer
// twice: as a run reads it, and whole as the server sent it, which a view
// needs and a run's text drops.
func TestCallToolAnswersAsARunReadsItAndAsSent(t *testing.T) {
	for name, bare := range map[string]bool{"prefixed": false, "bare": true} {
		t.Run(name, func(t *testing.T) {
			s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: structured(false)}), Bare: bare})
			c, err := s.CallTool(t.Context(), "count", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if c.Result.Output != "3 open" {
				t.Errorf("Result = %+v", c.Result)
			}
			var raw struct {
				Content           []map[string]any `json:"content"`
				StructuredContent map[string]any   `json:"structuredContent"`
				Meta              map[string]any   `json:"_meta"`
			}
			if err := json.Unmarshal(c.Raw, &raw); err != nil {
				t.Fatal(err)
			}
			if len(raw.Content) != 1 || raw.StructuredContent["open"] != 3.0 || raw.Meta["trace"] != "t1" {
				t.Errorf("Raw = %s", c.Raw)
			}
		})
	}
}

// A tool's own error is an error, as for a run, and the server's answer is
// still handed back whole, so a view can show it.
func TestCallToolHandsBackAToolsOwnError(t *testing.T) {
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: structured(true)})})
	c, err := s.CallTool(t.Context(), "count", nil)
	if err == nil || err.Error() != "3 open" {
		t.Errorf("err = %v, want the tool's text", err)
	}
	if !strings.Contains(string(c.Raw), `"isError":true`) || c.Result.Output != "" {
		t.Errorf("Called = %+v, Raw %s", c.Result, c.Raw)
	}
}

// A tool the server does not offer, or arguments that are not an object,
// are refused with nothing handed back.
func TestCallToolRefusesWhatCannotBeCalled(t *testing.T) {
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: structured(false)})})
	for name, tc := range map[string]struct {
		tool string
		args string
	}{"no such tool": {"nope", `{}`}, "arguments not an object": {"count", `[1]`}} {
		t.Run(name, func(t *testing.T) {
			c, err := s.CallTool(t.Context(), tc.tool, json.RawMessage(tc.args))
			if err == nil || c.Raw != nil {
				t.Errorf("CallTool = %+v, %v; want refused", c, err)
			}
		})
	}
}

// serveResource stands up a server with one resource and returns its URL.
func serveResource(t *testing.T, r *sdk.Resource, contents *sdk.ResourceContents) string {
	t.Helper()
	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "v1"}, nil)
	server.AddResource(r, func(context.Context, *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
		return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{contents}}, nil
	})
	httpServer := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

// A resource is read by its URI with its text, its type and its _meta as
// the server gave them: a tool's screen and the domains it may reach.
func TestAResourceIsReadWithItsMeta(t *testing.T) {
	const uri = "ui://board/view.html"
	url := serveResource(t, &sdk.Resource{URI: uri, Name: "view", MIMEType: "text/html;profile=mcp-app"}, &sdk.ResourceContents{
		URI: uri, MIMEType: "text/html;profile=mcp-app", Text: "<p>hi</p>",
		Meta: sdk.Meta{"ui": map[string]any{"csp": map[string]any{"connectDomains": []string{"https://api.example.com"}}}},
	})
	got, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), uri)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].URI != uri || got[0].MIMEType != "text/html;profile=mcp-app" || got[0].Text != "<p>hi</p>" ||
		string(got[0].Meta) != `{"ui":{"csp":{"connectDomains":["https://api.example.com"]}}}` {
		t.Errorf("ReadResource = %+v (meta %s)", got, got[0].Meta)
	}
}

// A resource the server does not have is an error naming it.
func TestAResourceThatIsNotThereIsAnError(t *testing.T) {
	url := serveResource(t, &sdk.Resource{URI: "ui://a", Name: "a"}, &sdk.ResourceContents{URI: "ui://a", Text: "x"})
	if _, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), "ui://b"); err == nil || !strings.Contains(err.Error(), "ui://b") {
		t.Errorf("err = %v, want one naming ui://b", err)
	}
}
