package discovery

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// A discovery tells the server it takes MCP Apps, as a run's connection
// will: a server lists its tools' pages only to a client that does.
func TestADiscoveryTellsTheServerItTakesApps(t *testing.T) {
	t.Parallel()

	told := make(chan string, 1)
	srv := newMCPServer(t, false, &sdk.ServerOptions{
		InitializedHandler: func(_ context.Context, req *sdk.InitializedRequest) {
			raw, _ := json.Marshal(req.Session.InitializeParams().Capabilities.Extensions)
			told <- string(raw)
		},
	}, served{name: "search"})

	if _, err := New(&fakeSecrets{}, srv.policy(), 5*time.Second).Discover(t.Context(), urlRow(srv.URL)); err != nil {
		t.Fatalf("discover: %v", err)
	}
	select {
	case got := <-told:
		if want := `{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}`; got != want {
			t.Errorf("the server was told %s, want %s", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server was never told what the client takes")
	}
}

// A tool's page and who may call it are read apart: a tool only an app
// calls often has no page of its own. What is not as the extension says is
// not guessed at.
func TestAToolsPageAndVisibilityAreRead(t *testing.T) {
	t.Parallel()

	long := "ui://x/" + strings.Repeat("a", maxResourceURIBytes)
	cases := []struct {
		name string
		meta sdk.Meta
		want *ToolUI
	}{
		{"no _meta", nil, nil},
		{"no ui", sdk.Meta{"other": 1}, nil},
		{
			"a page, seen by both",
			sdk.Meta{"ui": map[string]any{"resourceUri": "ui://chart/view"}},
			&ToolUI{ResourceURI: "ui://chart/view"},
		},
		{
			"a page the model may not call",
			sdk.Meta{"ui": map[string]any{
				"resourceUri": "ui://chart/view", "visibility": []any{"app"},
			}},
			&ToolUI{ResourceURI: "ui://chart/view", Visibility: []string{"app"}},
		},
		{
			"no page, only an app calls it",
			sdk.Meta{"ui": map[string]any{"visibility": []any{"app"}}},
			&ToolUI{Visibility: []string{"app"}},
		},
		{
			"one named twice",
			sdk.Meta{"ui": map[string]any{"visibility": []any{"model", "app", "model"}}},
			&ToolUI{Visibility: []string{"model", "app"}},
		},
		{"a page not ui://", sdk.Meta{"ui": map[string]any{"resourceUri": "https://evil.example/page"}}, nil},
		{"a page too long", sdk.Meta{"ui": map[string]any{"resourceUri": long}}, nil},
		{
			"someone unknown is left out",
			sdk.Meta{"ui": map[string]any{
				"resourceUri": "ui://a", "visibility": []any{"app", "everyone"},
			}},
			&ToolUI{ResourceURI: "ui://a", Visibility: []string{"app"}},
		},
		{
			"a known one with another case is nobody",
			sdk.Meta{"ui": map[string]any{"resourceUri": "ui://a", "visibility": []any{"App"}}},
			&ToolUI{ResourceURI: "ui://a", Visibility: []string{}},
		},
		{
			"an empty list is nobody",
			sdk.Meta{"ui": map[string]any{"visibility": []any{}}},
			&ToolUI{Visibility: []string{}},
		},
		{
			"the model and someone unknown is the model alone",
			sdk.Meta{"ui": map[string]any{"visibility": []any{"model", "bogus"}}},
			&ToolUI{Visibility: []string{"model"}},
		},
		{
			"a visibility not a list is nobody",
			sdk.Meta{"ui": map[string]any{"resourceUri": "ui://a", "visibility": "app"}},
			&ToolUI{ResourceURI: "ui://a", Visibility: []string{}},
		},
		{
			"a null visibility is the default",
			sdk.Meta{"ui": map[string]any{"resourceUri": "ui://a", "visibility": nil}},
			&ToolUI{ResourceURI: "ui://a"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, err := collect(toolsOf(&sdk.Tool{Name: "view", Meta: c.meta}))
			if err != nil || len(got) != 1 {
				t.Fatalf("got %+v, %v", got, err)
			}
			if !reflect.DeepEqual(got[0].UI, c.want) {
				t.Errorf("UI = %+v, want %+v", got[0].UI, c.want)
			}
		})
	}
}
