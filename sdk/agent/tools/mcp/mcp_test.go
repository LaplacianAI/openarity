package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/sdk/agent"
)

// tool is one tool a test server offers: what it declares, and what it answers.
type tool struct {
	name    string
	desc    string
	schema  any
	handler sdk.ToolHandler
}

// text is the handler most tests want — one text block, ignoring the arguments.
func text(s string) sdk.ToolHandler {
	return func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: s}}}, nil
	}
}

// serve stands up a real MCP server over streamable HTTP and returns its URL.
// A real server rather than a hand-written fake, because the thing under test
// is a protocol conversation: a fake would agree with whatever this package
// happens to send.
func serve(t *testing.T, tools ...tool) string {
	t.Helper()

	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "v1"}, nil)
	for _, tl := range tools {
		schema := tl.schema
		if schema == nil {
			schema = json.RawMessage(`{"type":"object"}`)
		}
		server.AddTool(&sdk.Tool{
			Name:        tl.name,
			Description: tl.desc,
			InputSchema: schema,
		}, tl.handler)
	}

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)
	return httpServer.URL
}

// connect opens a session against a test server and closes it with the test.
func connect(t *testing.T, s Server) *Session {
	t.Helper()

	session, err := Connect(t.Context(), s)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func names(session *Session) []string {
	out := make([]string, 0, len(session.Tools()))
	for _, tl := range session.Tools() {
		out = append(out, tl.Name)
	}
	return out
}

func find(t *testing.T, session *Session, name string) func(context.Context, json.RawMessage) (string, error) {
	t.Helper()

	call := result(t, session, name)
	return func(ctx context.Context, args json.RawMessage) (string, error) {
		r, err := call(ctx, args)
		return r.Output, err
	}
}

// result is the named tool's whole answer: its text and the files it attached.
func result(t *testing.T, session *Session, name string) func(context.Context, json.RawMessage) (agent.ToolResult, error) {
	t.Helper()

	for _, tl := range session.Tools() {
		if tl.Name == name {
			return func(ctx context.Context, args json.RawMessage) (agent.ToolResult, error) {
				r, ok, err := tl.Call(ctx, args)
				if !ok {
					t.Fatalf("%s cannot be called", name)
				}
				return r, err
			}
		}
	}
	t.Fatalf("no tool named %q; the session offered %v", name, names(session))
	return nil
}

// A server's name prefixes its tools, because the names come from somebody
// else and two servers calling something "search" is the normal case.
func TestToolsArriveNamespacedByTheirServer(t *testing.T) {
	t.Parallel()

	url := serve(t,
		tool{name: "search", handler: text("found")},
		tool{name: "create_issue", handler: text("created")},
	)

	session := connect(t, Server{Name: "github", URL: url})

	got := names(session)
	want := map[string]bool{"github__search": true, "github__create_issue": true}
	if len(got) != len(want) {
		t.Fatalf("offered %v, want %d tools", got, len(want))
	}
	for _, name := range got {
		if !want[name] {
			t.Errorf("offered %q, which is not namespaced by its server", name)
		}
	}
}

func TestBareOffersTheServersOwnNames(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: "search", handler: text("found")})
	session := connect(t, Server{Name: "github", URL: url, Bare: true})

	if got := names(session); len(got) != 1 || got[0] != "search" {
		t.Errorf("offered %v, want [search]", got)
	}
}

// The gateway would refuse this on the first call, naming neither the server
// nor the tool. Refusing at connect is the difference between a debuggable
// error and a puzzling one.
func TestANameNoProviderWouldAcceptIsRefusedAtConnect(t *testing.T) {
	t.Parallel()

	long := strings.Repeat("a", 60)
	url := serve(t, tool{name: long, handler: text("ok")})

	_, err := Connect(t.Context(), Server{Name: "github", URL: url})
	if err == nil {
		t.Fatal("Connect accepted a tool whose prefixed name is 67 characters")
	}
	for _, want := range []string{"github", long} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %q: %v", want, err)
		}
	}
}

// Bare is the escape hatch, and the same 64-character ceiling still applies to
// what comes back — a long name is not made legal by declining to prefix it.
func TestBareStillRefusesAnUnusableName(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: strings.Repeat("b", 65), handler: text("ok")})

	if _, err := Connect(t.Context(), Server{Name: "github", URL: url, Bare: true}); err == nil {
		t.Fatal("Connect accepted a 65-character tool name")
	}
}

func TestTheServersSchemaTravelsAsGiven(t *testing.T) {
	t.Parallel()

	declared := json.RawMessage(`{"type":"object","properties":{"repo":{"type":"string"}},"required":["repo"]}`)
	url := serve(t, tool{name: "search", schema: declared, handler: text("found")})

	session := connect(t, Server{Name: "github", URL: url})

	var got map[string]any
	if err := json.Unmarshal(session.Tools()[0].Schema, &got); err != nil {
		t.Fatalf("the schema is not JSON: %v", err)
	}

	props, ok := got["properties"].(map[string]any)
	if !ok {
		t.Fatalf("the schema lost its properties: %s", session.Tools()[0].Schema)
	}
	if _, ok := props["repo"]; !ok {
		t.Errorf("the schema lost the repo property: %s", session.Tools()[0].Schema)
	}
	if req, ok := got["required"].([]any); !ok || len(req) != 1 {
		t.Errorf("the schema lost its required list: %s", session.Tools()[0].Schema)
	}
}

func TestADescriptionTravels(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: "search", desc: "Search the issues.", handler: text("found")})
	session := connect(t, Server{Name: "github", URL: url})

	if got := session.Tools()[0].Description; got != "Search the issues." {
		t.Errorf("Description = %q, want the server's", got)
	}
}

func TestAToolsTextReachesTheCaller(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: "search", handler: text("three open issues")})
	session := connect(t, Server{Name: "github", URL: url})

	out, err := find(t, session, "github__search")(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out != "three open issues" {
		t.Errorf("Invoke = %q, want the server's text", out)
	}
}

// The arguments the model produced have to arrive as the server declared them,
// or every tool call is a silent no-op with the fields zeroed.
func TestTheArgumentsReachTheServer(t *testing.T) {
	t.Parallel()

	var seen string
	url := serve(t, tool{
		name: "search",
		handler: func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			seen = string(req.Params.Arguments)
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "ok"}}}, nil
		},
	})

	session := connect(t, Server{Name: "github", URL: url})
	if _, err := find(t, session, "github__search")(t.Context(), json.RawMessage(`{"repo":"openarity"}`)); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	if !strings.Contains(seen, `"repo"`) || !strings.Contains(seen, `"openarity"`) {
		t.Errorf("the server saw %s, which is not what was sent", seen)
	}
}

// A tool that takes no arguments is called with an object, not with null.
// json.Unmarshal accepts null silently, so the mistake would look like a tool
// that runs with every field empty.
func TestNoArgumentsBecomeAnEmptyObject(t *testing.T) {
	t.Parallel()

	var seen string
	url := serve(t, tool{
		name: "now",
		handler: func(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			seen = string(req.Params.Arguments)
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "ok"}}}, nil
		},
	})

	session := connect(t, Server{Name: "clock", URL: url})
	if _, err := find(t, session, "clock__now")(t.Context(), nil); err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	if seen == "null" {
		t.Errorf("the server was sent null rather than an object")
	}
}

func TestArgumentsThatAreNotAnObjectAreRefused(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: "search", handler: text("found")})
	session := connect(t, Server{Name: "github", URL: url})

	_, err := find(t, session, "github__search")(t.Context(), json.RawMessage(`"not an object"`))
	if err == nil {
		t.Fatal("Invoke accepted arguments that are not a JSON object")
	}
}

// A tool reporting failure is not the run failing. The text comes back as the
// error so the loop puts it in the conversation and the model can correct
// itself — which is the whole reason MCP has IsError rather than a transport
// error for this.
func TestAToolsOwnErrorComesBackAsText(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{
		name: "search",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{
				IsError: true,
				Content: []sdk.Content{&sdk.TextContent{Text: "repository not found"}},
			}, nil
		},
	})

	session := connect(t, Server{Name: "github", URL: url})
	_, err := find(t, session, "github__search")(t.Context(), json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("a tool that reported an error was treated as success")
	}
	if !strings.Contains(err.Error(), "repository not found") {
		t.Errorf("the tool's own message was lost: %v", err)
	}
}

func TestAToolThatFailsAndSaysNothingStillSaysSomething(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{
		name: "search",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{IsError: true}, nil
		},
	})

	session := connect(t, Server{Name: "github", URL: url})
	_, err := find(t, session, "github__search")(t.Context(), json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("a tool that reported an error was treated as success")
	}
	if err.Error() == "" {
		t.Error("the error is empty, so the model would see nothing")
	}
}

// An empty string reads to a model as a tool that does nothing, and it will
// call it again. Saying so is not decoration.
func TestASilentSuccessSaysItReturnedNothing(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{
		name: "ping",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{}, nil
		},
	})

	session := connect(t, Server{Name: "net", URL: url})
	out, err := find(t, session, "net__ping")(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out == "" {
		t.Error("an empty answer reached the model as an empty string")
	}
}

// answer is a server whose one tool returns blocks, and that tool's whole
// answer.
func answer(t *testing.T, isError bool, blocks ...sdk.Content) (agent.ToolResult, error) {
	t.Helper()
	url := serve(t, tool{
		name: "get",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: blocks, IsError: isError}, nil
		},
	})
	return result(t, connect(t, Server{Name: "s", URL: url}), "s__get")(t.Context(), json.RawMessage(`{}`))
}

// Real signatures: a file is attached only when its bytes are what it says.
var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")
	pdfBytes  = []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
)

// sized is signature padded to n bytes.
func sized(signature []byte, n int) []byte {
	b := make([]byte, n)
	copy(b, signature)
	return b
}

// An image a tool returns reaches the model as one, named in the text too.
func TestAnImageIsAttachedAndNamed(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.TextContent{Text: "here it is"},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 1 {
		t.Fatalf("attached %d, want the image", len(r.Attach))
	}
	got := r.Attach[0]
	if got.Type != agent.ContentImage || got.Blob == nil || got.Blob.MediaType != "image/png" ||
		got.Blob.Name != "image-1.png" || string(got.Blob.Data) != string(pngBytes) {
		t.Errorf("attached %+v, want the image's bytes as image-1.png", got)
	}
	if r.Output != "here it is\n[attached image-1.png: image/png, 16 bytes]" {
		t.Errorf("Output = %q, want the text, then the image named", r.Output)
	}
}

// A PDF a tool embeds is attached under its URI's name, never its query; an
// image embedded as a blob is an image; text embedded is shown under a line
// naming it, as a text file is.
func TestAnEmbeddedDocumentIsAttachedUnderItsName(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "repo://o/r/main.go", MIMEType: "text/x-go", Text: "package main"}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "https://files.example/lease.pdf?token=s3cret#p2", MIMEType: "application/pdf", Blob: pdfBytes}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "repo://o/r/logo", MIMEType: "image/jpeg; q=1", Blob: jpegBytes}},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 2 {
		t.Fatalf("attached %+v, want the PDF and the logo", r.Attach)
	}
	if pdf := r.Attach[0]; pdf.Type != agent.ContentFile || pdf.Blob.Name != "lease.pdf" || pdf.Blob.MediaType != "application/pdf" {
		t.Errorf("first attached %+v, want lease.pdf as a file", pdf)
	}
	if logo := r.Attach[1]; logo.Type != agent.ContentImage || logo.Blob.Name != "logo.jpg" || logo.Blob.MediaType != "image/jpeg" {
		t.Errorf("second attached %+v, want logo.jpg as an image, its type bare", logo)
	}
	if !strings.HasPrefix(r.Output, "[main.go: text/x-go, 12 bytes]\npackage main\n[attached lease.pdf: application/pdf") || strings.Contains(r.Output, "s3cret") {
		t.Errorf("Output = %q, want the text first, then each file named, and no query", r.Output)
	}
}

// SVG, JSON, CSV, plain text and the like are text, and reach the model in
// the tool's own text, each under a line naming it; nothing is attached.
func TestATextLikeBlobIsPassedAsText(t *testing.T) {
	t.Parallel()

	// One byte ahead of two-byte characters, so the cut at MaxTextBytes falls
	// inside one and must step back to its start.
	long := "x" + strings.Repeat("é", MaxTextBytes)
	for name, tc := range map[string]struct {
		block sdk.Content
		want  string
	}{
		"an SVG image": {&sdk.ImageContent{Data: []byte("<svg/>"), MIMEType: "image/svg+xml"}, "[image-1: image/svg+xml, 6 bytes]\n<svg/>"},
		"plain text":   {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://notes.txt", MIMEType: "text/plain", Blob: []byte("hi")}}, "[notes.txt: text/plain, 2 bytes]\nhi"},
		"a JSON blob":  {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://r.json", MIMEType: "application/json", Blob: []byte(`{"a":1}`)}}, "[r.json: application/json, 7 bytes]\n{\"a\":1}"},
		"a CSV blob":   {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://r.csv", MIMEType: "text/csv; charset=utf-8", Blob: []byte("a,b\n1,2")}}, "[r.csv: text/csv, 7 bytes]\na,b\n1,2"},
		"a +json type": {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://p.json", MIMEType: "application/problem+json", Blob: []byte("{}")}}, "[p.json: application/problem+json, 2 bytes]\n{}"},
		"not UTF-8":    {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://b.csv", MIMEType: "text/csv", Blob: []byte{0xff, 0xfe}}}, "[b.csv: text/csv, 2 bytes, which is not UTF-8 text]"},
		"over 100 KiB": {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://big.txt", MIMEType: "text/plain", Blob: []byte(long)}}, "[big.txt: text/plain, 200 KiB, the first 100 KiB]\n" + long[:MaxTextBytes-1]},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := answer(t, false, tc.block)
			if err != nil {
				t.Fatalf("Call: %v", err)
			}
			if len(r.Attach) != 0 || r.Output != tc.want {
				t.Errorf("attached %d, Output %.120q; want none, and %.120q", len(r.Attach), r.Output, tc.want)
			}
		})
	}
}

// What a model cannot be passed is never attached, and the text says what
// it was and why.
func TestWhatCannotBePassedIsNamedNotAttached(t *testing.T) {
	t.Parallel()

	size, negative := int64(2048), int64(-5)
	for name, tc := range map[string]struct {
		block sdk.Content
		want  string
	}{
		"an image over 5 MiB":     {&sdk.ImageContent{Data: sized(pngBytes, MaxImageBytes+1), MIMEType: "image/png"}, "[image-1.png: image/png, 5242881 bytes, more than the 5.0 MiB an image is passed up to]"},
		"a PDF over 10 MiB":       {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://big.pdf", MIMEType: "application/pdf", Blob: sized(pdfBytes, MaxDocBytes+1)}}, "[big.pdf: application/pdf, 10485761 bytes, more than the 10.0 MiB a PDF is passed up to]"},
		"an empty image":          {&sdk.ImageContent{Data: nil, MIMEType: "image/png"}, "[image-1: image/png, empty]"},
		"bytes not as declared":   {&sdk.ImageContent{Data: []byte("<html>"), MIMEType: "image/png"}, "[image-1: said to be image/png, but its bytes are text/html]"},
		"a PDF that is not one":   {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a.pdf", MIMEType: "application/pdf", Blob: pngBytes}}, "[a.pdf: said to be application/pdf, but its bytes are image/png]"},
		"a TIFF":                  {&sdk.ImageContent{Data: []byte("II*\x00"), MIMEType: "image/tiff"}, "[image-1: image/tiff, 4 bytes, an image type a model is not passed]"},
		"an image block of a PDF": {&sdk.ImageContent{Data: pdfBytes, MIMEType: "application/pdf"}, "[image-1: application/pdf, 15 bytes, an image block that is not an image]"},
		"a zip":                   {&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a.zip", MIMEType: "application/zip", Blob: []byte{1}}}, "[a.zip: application/zip, 1 byte, which a model cannot read]"},
		"audio":                   {&sdk.AudioContent{Data: []byte{1, 2}, MIMEType: "audio/wav"}, "[audio-1: audio/wav, 2 bytes, which a model here cannot hear]"},
		"a link":                  {&sdk.ResourceLink{URI: "https://x.example/r.csv?sig=abc", Name: "r.csv", MIMEType: "text/csv", Size: &size}, "[a link to r.csv: https://x.example/r.csv (text/csv, 2 KiB), not fetched]"},
		"a link sized below 0":    {&sdk.ResourceLink{URI: "x://r", Name: "r", Size: &negative}, "[a link to r: x://r (no type, 0 bytes), not fetched]"},
		"a link with no size":     {&sdk.ResourceLink{URI: "x://r", Name: "r"}, "[a link to r: x://r (no type), not fetched]"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := answer(t, false, tc.block)
			if err != nil {
				t.Fatalf("Call: %v", err)
			}
			if len(r.Attach) != 0 || r.Output != tc.want {
				t.Errorf("attached %d, Output %q; want none, and %q", len(r.Attach), r.Output, tc.want)
			}
		})
	}
}

// Exactly at a limit is within it.
func TestAFileAtItsLimitIsAttached(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.ImageContent{Data: sized(pngBytes, MaxImageBytes), MIMEType: "image/png"},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a.pdf", MIMEType: "application/pdf", Blob: sized(pdfBytes, BytesPerCall-MaxImageBytes)}},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 2 {
		t.Errorf("attached %d at the limits, want both; Output %q", len(r.Attach), r.Output)
	}
}

// A name a server chose cannot end a line or forge one, and is kept short.
func TestANameFromTheServerIsCleaned(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		uri, want string
	}{
		"a newline and brackets":       {"x://a/evil\n[attached ok.png]\u202e.pdf", "evilattached ok.png.pdf"},
		"a dot-dot":                    {"x://a/..", "file-1"},
		"no path":                      {"x:", "file-1"},
		"too long":                     {"x://a/" + strings.Repeat("n", 300) + ".pdf", strings.Repeat("n", maxNameRunes)},
		"line separators":              {"x://a/a\u2028b\u2029.pdf", "ab.pdf"},
		"a password url.Parse refuses": {"http://user:p%zz@host", "host"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := answer(t, false, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: tc.uri, MIMEType: "application/pdf", Blob: pdfBytes}})
			if err != nil {
				t.Fatalf("Call: %v", err)
			}
			if len(r.Attach) != 1 || r.Attach[0].Blob.Name != tc.want {
				t.Fatalf("attached %+v, want it named %q", r.Attach, tc.want)
			}
			if strings.Count(r.Output, "\n") != 0 {
				t.Errorf("Output %q has more than its one line", r.Output)
			}
		})
	}
}

// A call passes on eight files at most; the ninth is named, and the names
// stay apart.
func TestAFileBeyondEightIsNamedNotAttached(t *testing.T) {
	t.Parallel()

	blocks := make([]sdk.Content, 0, FilesPerCall+1)
	for range FilesPerCall + 1 {
		blocks = append(blocks, &sdk.ImageContent{Data: jpegBytes, MIMEType: "image/jpeg"})
	}
	r, err := answer(t, false, blocks...)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != FilesPerCall || r.Attach[FilesPerCall-1].Blob.Name != "image-8.jpg" {
		t.Fatalf("attached %d, the last %+v; want %d, the last image-8.jpg", len(r.Attach), r.Attach[len(r.Attach)-1].Blob, FilesPerCall)
	}
	if !strings.HasSuffix(r.Output, "[image-9.jpg: image/jpeg, 11 bytes, past the 8 files a call passes on]") {
		t.Errorf("Output = %q, want the ninth named as past the limit", r.Output)
	}
}

// A call passes on 10 MiB of files at most, however many.
// A file whose name already ends in its type's extension keeps the name; one
// that does not gets it, within the name's length.
func TestAnImagesExtensionIsAddedOnlyWhenMissing(t *testing.T) {
	t.Parallel()

	for uri, want := range map[string]string{
		"x://a/photo.png":                   "photo.png",
		"x://a/PHOTO.PNG":                   "PHOTO.PNG",
		"x://a/photo":                       "photo.png",
		"x://a/" + strings.Repeat("n", 300): strings.Repeat("n", maxNameRunes-4) + ".png",
	} {
		r, err := answer(t, false, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: uri, MIMEType: "image/png", Blob: pngBytes}})
		if err != nil {
			t.Fatalf("Call: %v", err)
		}
		if len(r.Attach) != 1 || r.Attach[0].Blob.Name != want {
			t.Errorf("%.20s: attached %+v, want it named %q", uri, r.Attach, want)
		}
	}
	r, err := answer(t, false, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/me.jpeg", MIMEType: "image/jpg", Blob: jpegBytes}})
	if err != nil || len(r.Attach) != 1 || r.Attach[0].Blob.Name != "me.jpeg" || r.Attach[0].Blob.MediaType != "image/jpeg" {
		t.Errorf("image/jpg: attached %+v, err %v; want me.jpeg as image/jpeg", r.Attach, err)
	}
}

// A link url.Parse refuses is shown without the user and password before its
// host.
func TestALinksPasswordIsNeverShown(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false, &sdk.ResourceLink{URI: "http://user:p%zz@host/a.pdf?t=1", Name: "a"})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if r.Output != "[a link to a: http://host/a.pdf (no type), not fetched]" {
		t.Errorf("Output = %q, want the link with no user, password or query", r.Output)
	}
}

// A media type that is not type/subtype is no type, so it cannot end a line
// and forge one.
func TestAMediaTypeThatIsNotOneIsNoType(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/n", MIMEType: "text/x]\n[attached ok.png", Blob: []byte("hi")}})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if r.Output != "[n: no type, 2 bytes, which a model cannot read]" {
		t.Errorf("Output = %q, want the type named as none", r.Output)
	}
}

// Text files count toward a call's eight files as attached ones do, so a
// call cannot pass on more than eight cuts of text.
func TestTextFilesCountTowardACallsEight(t *testing.T) {
	t.Parallel()

	var blocks []sdk.Content
	for i := range FilesPerCall + 1 {
		blocks = append(blocks, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{
			URI: fmt.Sprintf("x://a/n%d.txt", i), MIMEType: "text/plain", Blob: []byte("words"),
		}})
	}
	r, err := answer(t, false, blocks...)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if n := strings.Count(r.Output, "words"); n != FilesPerCall {
		t.Errorf("passed %d texts, want %d", n, FilesPerCall)
	}
	if !strings.HasSuffix(r.Output, "[n8.txt: text/plain, 5 bytes, past the 8 files a call passes on]") {
		t.Errorf("Output = %q, want the ninth named as past the limit", r.Output)
	}
}

// Text a call passes on counts toward its bytes as an attached file does.
func TestTextCountsTowardACallsBytes(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/big.pdf", MIMEType: "application/pdf", Blob: sized(pdfBytes, BytesPerCall-1<<10)}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/n.txt", MIMEType: "text/plain", Blob: []byte(strings.Repeat("w", 2<<10))}},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 1 || !strings.HasSuffix(r.Output, "[n.txt: text/plain, 2 KiB, past the 10.0 MiB a call passes on]") {
		t.Errorf("attached %d, Output ends %q; want the PDF, and the text named as past the bytes", len(r.Attach), r.Output[max(0, len(r.Output)-80):])
	}
}

// Text a server embeds as text is a file like one embedded as bytes: named,
// cut at MaxTextBytes, a NUL in it replaced.
func TestEmbeddedTextIsCutAndNamed(t *testing.T) {
	t.Parallel()

	long := "a\x00" + strings.Repeat("x", MaxTextBytes)
	r, err := answer(t, false, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/log", Text: long}})
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	head, body, _ := strings.Cut(r.Output, "\n")
	if head != "[log: no type, 100 KiB, the first 100 KiB]" {
		t.Errorf("head = %q, want the file named and cut", head)
	}
	if want := "a\uFFFD" + strings.Repeat("x", MaxTextBytes-2); body != want {
		t.Errorf("body is %d bytes, starting %q; want the first %d bytes, the NUL replaced", len(body), body[:min(8, len(body))], MaxTextBytes)
	}
}

func TestFilesPastTheCallsBytesAreNamedNotAttached(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.ImageContent{Data: sized(pngBytes, MaxImageBytes), MIMEType: "image/png"},
		&sdk.ImageContent{Data: sized(pngBytes, MaxImageBytes), MIMEType: "image/png"},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 2 || !strings.HasSuffix(r.Output, "[image-3.png: image/png, 16 bytes, past the 10.0 MiB a call passes on]") {
		t.Errorf("attached %d, Output %q; want two, and the third past the call's bytes", len(r.Attach), r.Output)
	}
}

// A file left out keeps its place in the numbering, so the next one is not
// given its name.
func TestAFileLeftOutKeepsItsNumber(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.ImageContent{Data: sized(pngBytes, MaxImageBytes+1), MIMEType: "image/png"},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 1 || r.Attach[0].Blob.Name != "image-2.png" {
		t.Fatalf("attached %+v, want the second image as image-2.png", r.Attach)
	}
}

// An error is its text: a file that came with it is named, never attached.
func TestAnErrorAttachesNothing(t *testing.T) {
	t.Parallel()

	r, err := answer(t, true,
		&sdk.TextContent{Text: "render failed"},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
	)
	if err == nil || err.Error() != "render failed\n[image-1: image/png, 16 bytes, not shown with an error]" {
		t.Errorf("err = %v, want the error's text with the image named", err)
	}
	if len(r.Attach) != 0 {
		t.Errorf("attached %d with an error, want none", len(r.Attach))
	}
}

// A tool that answers with an image and no text has answered; an embedded
// resource with nothing in it is named as empty, never dropped unsaid.
func TestAnImageAloneIsAnAnswer(t *testing.T) {
	t.Parallel()

	r, err := answer(t, false,
		&sdk.EmbeddedResource{},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://empty"}},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
	)
	want := "[file-1: empty]\n[empty: no type, empty]\n[attached image-3.png: image/png, 16 bytes]"
	if err != nil || len(r.Attach) != 1 || r.Output != want {
		t.Errorf("Output %q, %d attached, err %v; want %q", r.Output, len(r.Attach), err, want)
	}
}

func TestSeveralTextBlocksAreJoined(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{
		name: "read",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{
				&sdk.TextContent{Text: "first"},
				&sdk.TextContent{Text: "second"},
			}}, nil
		},
	})

	session := connect(t, Server{Name: "fs", URL: url})
	out, err := find(t, session, "fs__read")(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if out != "first\nsecond" {
		t.Errorf("Invoke = %q, want both blocks joined", out)
	}
}

// A server with more tools than fit in one page is ordinary. Stopping at the
// first page loses the rest and looks like a server that offers less.
func TestEveryPageOfToolsIsRead(t *testing.T) {
	t.Parallel()

	const many = 60

	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "v1"}, nil)
	for i := range many {
		server.AddTool(&sdk.Tool{
			Name:        "tool_" + string(rune('a'+i/26)) + string(rune('a'+i%26)),
			InputSchema: json.RawMessage(`{"type":"object"}`),
		}, text("ok"))
	}

	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)

	session := connect(t, Server{Name: "big", URL: httpServer.URL})
	if got := len(session.Tools()); got != many {
		t.Errorf("read %d tools, want %d — a page was dropped", got, many)
	}
}

func TestAServerWithNoNameIsRefused(t *testing.T) {
	t.Parallel()

	if _, err := Connect(t.Context(), Server{URL: "http://example.invalid"}); err == nil {
		t.Fatal("Connect accepted a server with no name")
	}
}

func TestNeitherCommandNorURLIsRefused(t *testing.T) {
	t.Parallel()

	_, err := Connect(t.Context(), Server{Name: "github"})
	if err == nil {
		t.Fatal("Connect accepted a server with no transport")
	}
	if !strings.Contains(err.Error(), "exactly one") {
		t.Errorf("the error does not say what is wrong: %v", err)
	}
}

func TestBothCommandAndURLIsRefused(t *testing.T) {
	t.Parallel()

	_, err := Connect(t.Context(), Server{
		Name:    "github",
		Command: []string{"true"},
		URL:     "http://example.invalid",
	})
	if err == nil {
		t.Fatal("Connect accepted a server with two transports")
	}
}

func TestAnUnreachableServerNamesItself(t *testing.T) {
	t.Parallel()

	// A port nothing listens on. Connect has to fail rather than hand back a
	// session whose every tool call fails later.
	_, err := Connect(t.Context(), Server{Name: "github", URL: "http://127.0.0.1:1/mcp"})
	if err == nil {
		t.Fatal("Connect succeeded against a closed port")
	}
	if !strings.Contains(err.Error(), "github") {
		t.Errorf("the error does not name the server: %v", err)
	}
}

func TestGatherRefusesTwoServersClaimingOneName(t *testing.T) {
	t.Parallel()

	first := connect(t, Server{Name: "a", URL: serve(t, tool{name: "search", handler: text("x")}), Bare: true})
	second := connect(t, Server{Name: "b", URL: serve(t, tool{name: "search", handler: text("y")}), Bare: true})

	_, err := Gather(first, second)
	if err == nil {
		t.Fatal("Gather accepted two servers offering the same tool name")
	}
	for _, want := range []string{"a", "b", "search"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not mention %q: %v", want, err)
		}
	}
}

func TestGatherKeepsEveryToolWhenNamesDiffer(t *testing.T) {
	t.Parallel()

	first := connect(t, Server{Name: "github", URL: serve(t, tool{name: "search", handler: text("x")})})
	second := connect(t, Server{Name: "jira", URL: serve(t, tool{name: "search", handler: text("y")})})

	tools, err := Gather(first, second)
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(tools) != 2 {
		t.Fatalf("Gather returned %d tools, want 2", len(tools))
	}
}

func TestGatherOfNothingIsEmptyRatherThanAnError(t *testing.T) {
	t.Parallel()

	tools, err := Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	if len(tools) != 0 {
		t.Errorf("Gather() returned %d tools", len(tools))
	}
}

func TestNameIsTheNameItWasGiven(t *testing.T) {
	t.Parallel()

	session := connect(t, Server{Name: "github", URL: serve(t, tool{name: "search", handler: text("x")})})
	if got := session.Name(); got != "github" {
		t.Errorf("Name() = %q, want github", got)
	}
}

// After Close, the connection is gone and a call has to fail rather than hang
// or answer from somewhere.
func TestCallingAfterCloseFails(t *testing.T) {
	t.Parallel()

	url := serve(t, tool{name: "search", handler: text("found")})
	session, err := Connect(t.Context(), Server{Name: "github", URL: url})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}

	invoke := find(t, session, "github__search")
	if err := session.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := invoke(t.Context(), json.RawMessage(`{}`)); err == nil {
		t.Error("a tool call succeeded after the session was closed")
	}
}

// The stdio path, over a real child process. This is the transport the
// security note is about, so it is worth the re-exec rather than trusting the
// HTTP tests to cover the same code.
func TestAStdioServerIsReachedOverAChildProcess(t *testing.T) {
	t.Parallel()

	session := connect(t, Server{
		Name:    "child",
		Command: []string{os.Args[0], "-test.run=TestHelperServer"},
		Env:     []string{"MCP_HELPER=1"},
	})

	out, err := find(t, session, "child__echo")(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if !strings.Contains(out, "from the child") {
		t.Errorf("Invoke = %q, want the child's answer", out)
	}
}

// exec gives a nil Env the parent's whole environment, which would hand a
// third-party server every credential this process holds. The child reports
// what it can see, and it must not see this.
func TestAChildDoesNotInheritTheParentsEnvironment(t *testing.T) {
	t.Setenv("OPENARITY_SECRET_UNDER_TEST", "leaked")

	session := connect(t, Server{
		Name:    "child",
		Command: []string{os.Args[0], "-test.run=TestHelperServer"},
		Env:     []string{"MCP_HELPER=1"},
	})

	out, err := find(t, session, "child__env")(t.Context(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if strings.Contains(out, "leaked") {
		t.Errorf("the child inherited the parent's environment: %q", out)
	}
}

// TestHelperServer is not a test. Re-executed as a child process by the two
// tests above, it serves MCP over stdin and stdout; run directly it does
// nothing, so `go test` sees a test that passes.
func TestHelperServer(t *testing.T) {
	if os.Getenv("MCP_HELPER") != "1" {
		t.Skip("run only as a child process")
	}

	server := sdk.NewServer(&sdk.Implementation{Name: "helper", Version: "v1"}, nil)
	server.AddTool(&sdk.Tool{Name: "echo", InputSchema: json.RawMessage(`{"type":"object"}`)},
		text("from the child"))
	server.AddTool(&sdk.Tool{Name: "env", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{
				&sdk.TextContent{Text: strings.Join(os.Environ(), "\n")},
			}}, nil
		})

	if err := server.Run(context.Background(), &sdk.StdioTransport{}); err != nil {
		t.Fatalf("the helper server stopped: %v", err)
	}
}

// A command that is not an MCP server at all. The transport starts, the
// handshake fails, and Connect has to say so rather than returning a session
// with no tools.
func TestACommandThatIsNotAServerIsRefused(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("true"); err != nil {
		t.Skip("no true(1) on this machine")
	}

	if _, err := Connect(t.Context(), Server{Name: "broken", Command: []string{"true"}}); err == nil {
		t.Fatal("Connect succeeded against a command that speaks no MCP")
	}
}

// The tests below need a server that misbehaves in ways the SDK's own server
// will not: a tool with no schema, a page that fails, two tools with one name.
// So this one is raw JSON-RPC over stdin and stdout, answering with exactly
// the bytes each case needs.

type request struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method"`
	Params struct {
		ProtocolVersion string `json:"protocolVersion"`
		Cursor          string `json:"cursor"`
	} `json:"params"`
}

// TestHelperRawServer is not a test. MCP_RAW selects which malformation to
// exhibit; run directly it does nothing.
func TestHelperRawServer(t *testing.T) {
	quirk := os.Getenv("MCP_RAW")
	if quirk == "" {
		t.Skip("run only as a child process")
	}

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	out := bufio.NewWriter(os.Stdout)

	reply := func(id json.RawMessage, result string) {
		fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", id, result)
		_ = out.Flush()
	}

	pages := 0
	for in.Scan() {
		var req request
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			continue
		}

		switch req.Method {
		case "initialize":
			// Echo the version the client asked for; disagreeing here ends the
			// conversation before the case under test is reached.
			reply(req.ID, fmt.Sprintf(
				`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"raw","version":"v1"}}`,
				req.Params.ProtocolVersion))

		case "tools/list":
			pages++
			reply(req.ID, listing(quirk, pages))

		case "tools/call":
			reply(req.ID, `{"content":[{"type":"text","text":"ok"}]}`)

		case "resources/read":
			// A null content beside a real one, which the SDK's own server
			// will not send.
			reply(req.ID, `{"contents":[null,{"uri":"ui://a","text":"x"}]}`)

		default:
			// Anything else gets method-not-found. The client opens with
			// server/discover from protocol 2026-07-28 and falls back to
			// initialize when that is refused; staying silent instead leaves
			// it waiting for a reply that never comes.
			if len(req.ID) > 0 {
				fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"no such method"}}`+"\n", req.ID)
				_ = out.Flush()
			}
		}
	}
}

func listing(quirk string, page int) string {
	switch quirk {
	case "noschema":
		// inputSchema omitted entirely, which the spec allows a client to meet.
		return `{"tools":[{"name":"bare","description":"no schema at all"}]}`

	case "dupes":
		return `{"tools":[
			{"name":"same","inputSchema":{"type":"object"}},
			{"name":"same","inputSchema":{"type":"object"}}
		]}`

	case "badpage":
		if page == 1 {
			return `{"tools":[{"name":"first","inputSchema":{"type":"object"}}],"nextCursor":"more"}`
		}
		// A second page that is not a listing at all. The client asked for
		// more and got something it cannot read.
		return `{"tools":"not an array"}`
	}
	return `{"tools":[]}`
}

func raw(t *testing.T, quirk string) Server {
	t.Helper()
	return Server{
		Name:    "raw",
		Command: []string{os.Args[0], "-test.run=TestHelperRawServer"},
		Env:     []string{"MCP_RAW=" + quirk},
	}
}

// A server may leave inputSchema out. An empty Schema would reach the gateway
// as a tool with no parameters block, which some refuse outright.
func TestAToolWithNoSchemaGetsAnObjectOne(t *testing.T) {
	t.Parallel()

	session := connect(t, raw(t, "noschema"))
	if len(session.Tools()) != 1 {
		t.Fatalf("offered %v, want one tool", names(session))
	}

	var got map[string]any
	if err := json.Unmarshal(session.Tools()[0].Schema, &got); err != nil {
		t.Fatalf("the schema is not JSON: %q", session.Tools()[0].Schema)
	}
	if got["type"] != "object" {
		t.Errorf("Schema = %q, want an object schema", session.Tools()[0].Schema)
	}
}

// One server offering the same name twice would otherwise silently lose one,
// and which one it lost would depend on map ordering.
func TestAServerOfferingOneNameTwiceIsRefused(t *testing.T) {
	t.Parallel()

	_, err := Connect(t.Context(), raw(t, "dupes"))
	if err == nil {
		t.Fatal("Connect accepted a server offering the same tool twice")
	}
	if !strings.Contains(err.Error(), "twice") {
		t.Errorf("the error does not say what happened: %v", err)
	}
}

// The failure has to surface. A pagination loop that gave up quietly would
// return the first page and look like a smaller server.
func TestAPageThatFailsIsNotSilentlyTruncated(t *testing.T) {
	t.Parallel()

	_, err := Connect(t.Context(), raw(t, "badpage"))
	if err == nil {
		t.Fatal("Connect returned a truncated tool list as though it were whole")
	}
	if !strings.Contains(err.Error(), "raw") {
		t.Errorf("the error does not name the server: %v", err)
	}
}

// fakeKeeper keeps every file it is handed, as k1, k2 and on, or refuses
// each with err.
type fakeKeeper struct {
	mu    sync.Mutex
	files []File
	calls []string
	err   error
}

func (k *fakeKeeper) Keep(ctx context.Context, f File) (Kept, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return Kept{}, k.err
	}
	k.files = append(k.files, f)
	k.calls = append(k.calls, agent.ToolCallID(ctx))
	id := fmt.Sprintf("k%d", len(k.files))
	return Kept{ID: id, Ref: "kept:" + id}, nil
}

// answerKept is the tool's answer of blocks, through a server whose files go
// to keep.
func answerKept(t *testing.T, keep Keeper, blocks ...sdk.Content) (agent.ToolResult, error) {
	t.Helper()
	url := serve(t, tool{
		name: "get",
		handler: func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			return &sdk.CallToolResult{Content: blocks}, nil
		},
	})
	ctx := agent.WithToolCallID(t.Context(), "call-1")
	return result(t, connect(t, Server{Name: "s", URL: url, Keep: keep}), "s__get")(ctx, json.RawMessage(`{}`))
}

// With a keeper, every file is kept, readable or not, and named by its id;
// what the model is shown holds the keeper's Ref and never the bytes.
func TestWithAKeeperEveryFileIsKeptAndNamedByItsID(t *testing.T) {
	t.Parallel()

	k := &fakeKeeper{}
	r, err := answerKept(t, k,
		&sdk.TextContent{Text: "done"},
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/lease.pdf", MIMEType: "application/pdf", Blob: pdfBytes}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/bundle.zip", MIMEType: "application/zip", Blob: []byte("PK\x03\x04zip")}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/n.csv", MIMEType: "text/csv", Blob: []byte("a,b")}},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/log", Text: "embedded"}},
		&sdk.AudioContent{Data: []byte("ID3x"), MIMEType: "audio/mpeg"},
		&sdk.ResourceLink{URI: "x://a/far", Name: "far"},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	want := strings.Join([]string{
		"done",
		"[attached image-1.png: image/png, 16 bytes, file k1]",
		"[attached lease.pdf: application/pdf, 15 bytes, file k2]",
		"[bundle.zip: application/zip, 7 bytes, which a model cannot read, file k3]",
		"[n.csv: text/csv, 3 bytes, file k4]\na,b",
		"[log: no type, 8 bytes, file k5]\nembedded",
		"[audio-6: audio/mpeg, 4 bytes, which a model here cannot hear, file k6]",
		"[a link to far: x://a/far (no type), not fetched]",
	}, "\n")
	if r.Output != want {
		t.Errorf("Output =\n%s\nwant\n%s", r.Output, want)
	}
	if len(k.files) != 6 {
		t.Fatalf("kept %d files, want 6", len(k.files))
	}
	if f := k.files[2]; f.Tool != "s__get" || f.Name != "bundle.zip" || f.MediaType != "application/zip" || string(f.Data) != "PK\x03\x04zip" {
		t.Errorf("the zip was kept as %+v", f)
	}
	if k.calls[0] != "call-1" {
		t.Errorf("the keeper saw call %q, want the call's id", k.calls[0])
	}
	if len(r.Attach) != 2 {
		t.Fatalf("attached %d, want the image and the PDF", len(r.Attach))
	}
	for i, ref := range []string{"kept:k1", "kept:k2"} {
		if b := r.Attach[i].Blob; b.Ref != ref || len(b.Data) != 0 {
			t.Errorf("attached %d has Ref %q and %d bytes, want %q and none", i, b.Ref, len(b.Data), ref)
		}
	}
}

// A file a keeper cannot take is named and never kept or attached: past the
// call's eight, over MaxKeptBytes, or refused by the keeper. A refusal keeps
// the call's text and leaves the keeper's error out of the line.
func TestWhatAKeeperDoesNotKeepIsNamed(t *testing.T) {
	t.Parallel()

	var blocks []sdk.Content
	for range FilesPerCall + 1 {
		blocks = append(blocks, &sdk.ImageContent{Data: jpegBytes, MIMEType: "image/jpeg"})
	}
	k := &fakeKeeper{}
	r, err := answerKept(t, k, blocks...)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(k.files) != FilesPerCall || !strings.HasSuffix(r.Output, "[image-9.jpg: image/jpeg, 11 bytes, past the 8 files a call passes on]") {
		t.Errorf("kept %d, Output ends %q; want 8 kept and the ninth named", len(k.files), r.Output[max(0, len(r.Output)-70):])
	}

	k = &fakeKeeper{}
	r, err = answerKept(t, k, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/big.zip", MIMEType: "application/zip", Blob: make([]byte, MaxKeptBytes+1)}})
	if err != nil || len(k.files) != 0 || r.Output != "[big.zip: application/zip, 25.0 MiB, more than the 25.0 MiB a tool's file is kept up to]" {
		t.Errorf("over the limit: kept %d, Output %q, err %v", len(k.files), r.Output, err)
	}

	k = &fakeKeeper{err: errors.New("bucket s3://secret is down")}
	r, err = answerKept(t, k, &sdk.TextContent{Text: "sent"}, &sdk.ImageContent{Data: pngBytes, MIMEType: "image/png"})
	if err != nil || len(r.Attach) != 0 || r.Output != "sent\n[image-1.png: image/png, 16 bytes, which could not be kept]" {
		t.Errorf("refused: attached %d, Output %q, err %v", len(r.Attach), r.Output, err)
	}

	// A keeper that refuses every file is asked eight times a call, not once
	// a block.
	counting := &countingKeeper{}
	if _, err := answerKept(t, counting, blocks...); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if counting.n != FilesPerCall {
		t.Errorf("asked the keeper %d times, want %d", counting.n, FilesPerCall)
	}
}

// countingKeeper refuses every file, counting how often it was asked.
type countingKeeper struct {
	mu sync.Mutex
	n  int
}

func (k *countingKeeper) Keep(context.Context, File) (Kept, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.n++
	return Kept{}, errors.New("down")
}

// A kept file's name takes the extension of what its bytes are, never of what
// the server declared.
func TestAKeptFilesExtensionIsWhatItsBytesAre(t *testing.T) {
	t.Parallel()
	k := &fakeKeeper{}
	if _, err := answerKept(t, k,
		&sdk.ImageContent{Data: pngBytes, MIMEType: "image/jpeg"},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/shot", MIMEType: "image/png", Blob: pdfBytes}},
	); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(k.files) != 2 || k.files[0].Name != "image-1.png" || k.files[1].Name != "shot" {
		t.Errorf("kept %+v, want image-1.png (PNG bytes) and shot (a PDF, no image extension)", k.files)
	}
}

// A file kept at MaxKeptBytes exactly is kept.
func TestAFileAtTheKeptLimitIsKept(t *testing.T) {
	t.Parallel()

	k := &fakeKeeper{}
	if _, err := answerKept(t, k, &sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/z", MIMEType: "application/zip", Blob: make([]byte, MaxKeptBytes)}}); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(k.files) != 1 {
		t.Errorf("kept %d, want the file at the limit", len(k.files))
	}
}

// A file kept is shown as F1 shows it: a mislabelled image is kept and named,
// never attached; a text file over MaxTextBytes is kept whole and shown cut.
func TestAKeptFileIsShownAsF1ShowsIt(t *testing.T) {
	t.Parallel()

	k := &fakeKeeper{}
	long := strings.Repeat("x", MaxTextBytes+10)
	r, err := answerKept(t, k,
		&sdk.ImageContent{Data: pdfBytes, MIMEType: "image/png"},
		&sdk.EmbeddedResource{Resource: &sdk.ResourceContents{URI: "x://a/big.txt", MIMEType: "text/plain", Blob: []byte(long)}},
	)
	if err != nil {
		t.Fatalf("Call: %v", err)
	}
	if len(r.Attach) != 0 {
		t.Errorf("attached %+v, want none", r.Attach)
	}
	if !strings.HasPrefix(r.Output, "[image-1: said to be image/png, but its bytes are application/pdf, file k1]\n[big.txt: text/plain, 100 KiB, the first 100 KiB, file k2]\n") {
		t.Errorf("Output starts %q", r.Output[:min(160, len(r.Output))])
	}
	if len(k.files) != 2 || len(k.files[1].Data) != len(long) {
		t.Errorf("kept %d files, the text %d bytes; want 2, the text whole", len(k.files), len(k.files[1].Data))
	}
}
