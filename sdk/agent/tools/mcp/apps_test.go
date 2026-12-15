package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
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

// extensionsTold is the extensions a client said it supports when it
// connected to a server with told, as JSON: "" for none.
func extensionsTold(t *testing.T, s *Session) string {
	t.Helper()
	got, err := find(t, s, "s__told")(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var caps struct {
		Extensions json.RawMessage `json:"extensions"`
	}
	if err := json.Unmarshal([]byte(got), &caps); err != nil {
		t.Fatal(err)
	}
	return string(caps.Extensions)
}

// A client says which extensions it supports when it connects, so a server
// offers what one adds, such as a tool's screen, only to a client that can
// show it; naming none says none.
func TestTheExtensionsNamedAreSaidAtConnect(t *testing.T) {
	url := serve(t, told())
	for name, tc := range map[string]struct {
		extensions map[string]map[string]any
		want       string
	}{
		"one": {
			map[string]map[string]any{uiExtension: {"mimeTypes": []string{"text/html;profile=mcp-app"}}},
			`{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}`,
		},
		"one with no settings": {map[string]map[string]any{uiExtension: nil}, `{"io.modelcontextprotocol/ui":{}}`},
		"none":                 {nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := extensionsTold(t, connect(t, Server{Name: "s", URL: url, Extensions: tc.extensions})); got != tc.want {
				t.Errorf("the server was told %s, want %s", got, tc.want)
			}
		})
	}
}

// The settings are copied whole as Connect reads them: a caller changing
// its map afterwards, at any depth, changes nothing sent.
func TestTheExtensionsSettingsAreCopiedWhole(t *testing.T) {
	types := []any{"text/html;profile=mcp-app"}
	settings := map[string]any{"mimeTypes": types}
	s := connect(t, Server{Name: "s", URL: serve(t, told()), Extensions: map[string]map[string]any{uiExtension: settings}})
	types[0] = "text/plain"
	settings["added"] = true
	if got := extensionsTold(t, s); got != `{"io.modelcontextprotocol/ui":{"mimeTypes":["text/html;profile=mcp-app"]}}` {
		t.Errorf("the server was told %s", got)
	}
}

// A number is copied exactly as given, a large integer too, not rounded to
// what a float holds. (A server reading it into a float rounds it itself,
// so this is the copy alone.)
func TestASettingsNumberIsCopiedExactly(t *testing.T) {
	got, err := deepCopy(map[string]any{"n": int64(1)<<53 + 1})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `{"n":9007199254740993}` {
		t.Errorf("copied as %s", raw)
	}
}

// Settings that cannot be sent, as they do not encode as JSON, are refused
// at Connect, naming the extension.
func TestSettingsThatCannotBeSentAreRefused(t *testing.T) {
	_, err := Connect(t.Context(), Server{Name: "s", URL: serve(t, told()), Extensions: map[string]map[string]any{uiExtension: {"f": func() {}}}})
	if err == nil {
		t.Fatal("Connect took settings that cannot be sent")
	}
	if !strings.Contains(err.Error(), uiExtension) {
		t.Errorf("err = %v, want one naming the extension", err)
	}
}

// viewOpts is what viewAnswer answers with: its tool's own error, and how much
// longer its text is.
type viewOpts struct {
	isError bool
	pad     int
}

// viewAnswer is a tool answering with text, structured content and _meta,
// as a tool with a screen does for its view.
func viewAnswer(a viewOpts) sdk.ToolHandler {
	return func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{
			Content:           []sdk.Content{&sdk.TextContent{Text: "3 open" + strings.Repeat(" ", a.pad)}},
			StructuredContent: map[string]any{"open": 3},
			Meta:              sdk.Meta{"trace": "t1"},
			IsError:           a.isError,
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
			s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(viewOpts{})}), Bare: bare})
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
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(viewOpts{isError: true})})})
	c, err := s.CallTool(t.Context(), "count", nil)
	if err == nil {
		t.Fatal("a tool's own error was no error")
	}
	if err.Error() != "3 open" {
		t.Errorf("err = %v, want the tool's text", err)
	}
	var got sentAnswer
	if err := json.Unmarshal(c.Raw, &got); err != nil {
		t.Fatalf("Raw = %s: %v", c.Raw, err)
	}
	if !got.IsError {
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
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "count", handler: viewAnswer(viewOpts{})})})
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
			if c.Raw != nil {
				t.Errorf("handed back %d raw bytes", len(c.Raw))
			}
			if c.Result.Output != "" {
				t.Errorf("handed back %q", c.Result.Output)
			}
		})
	}
}

// An answer past MaxRawBytes is not handed back, an error's or a success's,
// and none of its files is kept.
func TestAnAnswerTooLargeIsNotHandedBack(t *testing.T) {
	for name, isError := range map[string]bool{"a success": false, "an error": true} {
		t.Run(name, func(t *testing.T) {
			k := &fakeKeeper{}
			s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "big", handler: viewAnswer(viewOpts{isError: isError, pad: MaxRawBytes})}), Keep: k})
			c, err := s.CallTool(t.Context(), "big", nil)
			if !errors.Is(err, ErrRawTooLarge) {
				t.Errorf("err = %v, want ErrRawTooLarge", err)
			}
			if c.Raw != nil {
				t.Errorf("handed back %d raw bytes", len(c.Raw))
			}
			if c.Result.Output != "" {
				t.Errorf("handed back %q", c.Result.Output)
			}
			if len(k.files) != 0 {
				t.Errorf("kept %d files", len(k.files))
			}
		})
	}
}

// A run's call hands back no raw answer, so it is not held to MaxRawBytes.
func TestARunsCallIsNotHeldToTheRawCap(t *testing.T) {
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "big", handler: viewAnswer(viewOpts{pad: MaxRawBytes})})})
	got, err := find(t, s, "s__big")(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "3 open") {
		t.Errorf("a run's call = %d bytes", len(got))
	}
}

// All a run's call passes on of a tool's files, BytesPerCall of them, is
// handed back whole to CallTool too: the cap is above it once base64 has
// grown it.
func TestWhatARunsCallPassesOnIsHandedBackWhole(t *testing.T) {
	images := func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{
			&sdk.ImageContent{Data: sized(pngBytes, BytesPerCall/2), MIMEType: "image/png"},
			&sdk.ImageContent{Data: sized(pngBytes, BytesPerCall/2), MIMEType: "image/png"},
		}}, nil
	}
	s := connect(t, Server{Name: "s", URL: serve(t, tool{name: "snap", handler: images})})
	c, err := s.CallTool(t.Context(), "snap", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Result.Attach) != 2 {
		t.Errorf("attached %d, want both images", len(c.Result.Attach))
	}
	if len(c.Raw) < BytesPerCall {
		t.Errorf("Raw is %d bytes, under the images", len(c.Raw))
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
	if len(k.files) != 1 {
		t.Fatalf("kept %d files, want the image", len(k.files))
	}
	if k.files[0].Tool != "s__snap" {
		t.Errorf("kept under %q, want the run's name s__snap", k.files[0].Tool)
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
	want := []ResourceContents{
		{URI: uri, MIMEType: "text/html;profile=mcp-app", Text: "<p>hi</p>", Meta: json.RawMessage(`{"ui":{"csp":{"connectDomains":["https://api.example.com"]}}}`)},
		{URI: uri + "#logo", MIMEType: "image/png", Blob: pngBytes},
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Errorf("content %d = %+v (meta %s)\nwant %+v", i, got[i], got[i].Meta, want[i])
		}
	}
}

// A content the server sends as null is skipped, not read as an empty one.
func TestANullContentIsSkipped(t *testing.T) {
	got, err := connect(t, raw(t, "plain")).ReadResource(t.Context(), "ui://a")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("read %d contents, want the one that is not null", len(got))
	}
	if got[0].Text != "x" {
		t.Errorf("Text = %q, want x", got[0].Text)
	}
}

// A resource the server does not have is an error naming it.
func TestAResourceThatIsNotThereIsAnError(t *testing.T) {
	url := serveResource(t, "ui://a", &sdk.ResourceContents{URI: "ui://a", Text: "x"})
	_, err := connect(t, Server{Name: "s", URL: url}).ReadResource(t.Context(), "ui://b")
	if err == nil {
		t.Fatal("read a resource that is not there")
	}
	if !strings.Contains(err.Error(), "ui://b") {
		t.Errorf("err = %v, want one naming ui://b", err)
	}
}

// MaxResourceBytes counts every content's text, bytes and _meta together:
// a resource of exactly that many is read, and one byte more of any of
// them is refused.
func TestAResourceIsReadToItsCap(t *testing.T) {
	const meta = `{"k":"v"}`
	contents := func(extra int) []*sdk.ResourceContents {
		blob := 1 << 20
		text := MaxResourceBytes - blob - len(meta) + extra
		return []*sdk.ResourceContents{
			{URI: "ui://big", Text: strings.Repeat("x", text)},
			{URI: "ui://big#b", Blob: make([]byte, blob), Meta: sdk.Meta{"k": "v"}},
		}
	}
	got, err := connect(t, Server{Name: "s", URL: serveResource(t, "ui://big", contents(0)...)}).ReadResource(t.Context(), "ui://big")
	if err != nil {
		t.Fatalf("at the cap: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("at the cap: %d contents, want 2", len(got))
	}
	got, err = connect(t, Server{Name: "s", URL: serveResource(t, "ui://big", contents(1)...)}).ReadResource(t.Context(), "ui://big")
	if !errors.Is(err, ErrResourceTooLarge) {
		t.Errorf("a byte past it: %v, want ErrResourceTooLarge", err)
	}
	if got != nil {
		t.Errorf("a byte past it: handed back %d contents", len(got))
	}
}
