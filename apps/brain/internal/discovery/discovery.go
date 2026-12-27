package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/LaplacianAI/openarity/apps/brain/internal/sandbox"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/agent/tools/mcp"
)

const (
	maxTools            = 500
	maxDescriptionBytes = 16 << 10
	maxSchemaBytes      = 64 << 10
)

var (
	ErrCommandServer = errors.New("this server runs a command, and its team has no sandbox to run it in: choose one in Settings, or register a URL instead")
	ErrUnusable      = errors.New("the server offers something that cannot be stored")
	// ErrRoom is a command server whose room could not be made or started.
	ErrRoom = errors.New("the server could not be run in its sandbox")
)

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	// Annotations are the server's hints about the tool, as MCP's
	// ToolAnnotations put them, or nil when it gave none. They are believed
	// only for a server an admin trusts.
	Annotations json.RawMessage
	// UI is the tool's _meta.ui as this brain reads it: its page, if it
	// names one, and who may call it. Nil when it says neither.
	UI *ToolUI
}

// The MCP Apps extension (io.modelcontextprotocol/ui, 2026-01-26): a tool
// may name a page of its server's, a ui:// resource of AppMIMEType, which a
// host frames. A server offers it only to a client that says it takes it.
const (
	AppsExtension = "io.modelcontextprotocol/ui"
	AppMIMEType   = "text/html;profile=mcp-app"
)

// AppsSettings is what this brain tells a server it takes of the extension.
func AppsSettings() map[string]map[string]any {
	return map[string]map[string]any{AppsExtension: {"mimeTypes": []any{AppMIMEType}}}
}

// ToolUI is a tool's _meta.ui: its page (empty for none), and who may call
// it, "model" (a run) and "app" (a page of its server's). Visibility nil is
// the extension's default, both; empty is nobody.
type ToolUI struct {
	ResourceURI string
	Visibility  []string
}

// OfferedToModel is whether a tool's visibility lets a run call it: unset
// is the extension's default, both. The same rule is written as SQL in
// every query offering tools to a run (store's
// TestEveryQueryOfferingToolsLeavesOutAppOnlyTools holds them) and in the
// graph's projector (pinned by its test).
func OfferedToModel(visibility []string) bool {
	return visibility == nil || slices.Contains(visibility, VisibleToModel)
}

// OfferedToApp is whether a tool's visibility lets a page of its server
// call it: unset is both.
func OfferedToApp(visibility []string) bool {
	return visibility == nil || slices.Contains(visibility, VisibleToApp)
}

// Who a tool's visibility may name.
const (
	VisibleToModel = "model"
	VisibleToApp   = "app"
)

const maxResourceURIBytes = 2048

type Secrets interface {
	Get(ctx context.Context, path, key string) (string, error)
}

// Budget bounds a command server's room start, before a discovery asks the
// server anything. A start has limits of its own (a provider making the
// room, the room's health check, a first image pull) that together can run
// past what anyone waits for; past this, the discovery says the room did
// not start in time. Once the room is up, the listing has Timeout of its
// own, so a room up late does not leave the server too little time. Keep it
// in step with oa's cli.RoomStart, the discover and apply routes in
// openapi.yaml, and the MCP servers and blueprints pages of the docs.
//
// The budget runs from the start of the discovery, the keeper's
// StartTimeout only from when the room is made and its command started. So
// it is StartTimeout and a minute for what comes before: the settings, the
// image, the provider making the room.
const Budget = 4 * time.Minute

// Timeout is how long a server has to list its tools once it can be
// reached: a discovery's whole time for a server at a URL. The longest a
// discovery takes is Budget and Timeout.
const Timeout = 15 * time.Second

// errBudget ends a discovery that ran past its Budget.
var errBudget = errors.New("the discovery ran past its budget")

type Discoverer struct {
	secrets     Secrets
	transport   http.RoundTripper
	calls       http.RoundTripper
	timeout     time.Duration
	budget      time.Duration
	connections Connections
	rooms       Rooms
}

// Rooms is where a command server runs: Ensure returns the address of the
// server in its team's sandbox, which is started if it is not running. A cold
// start can take longer than a discovery's own timeout, so it is waited for
// before that timeout starts, within the discovery's Budget.
type Rooms interface {
	Ensure(ctx context.Context, team uuid.UUID, s db.McpServer) (sandbox.Endpoint, error)
}

// RunsCommandsIn gives the discoverer somewhere to run command servers. Without
// it a command server is refused with ErrCommandServer.
func (d *Discoverer) RunsCommandsIn(r Rooms) *Discoverer {
	d.rooms = r
	return d
}

// RoomClient is a client for a sandbox room's own routes, a workspace's or a
// room's files: it dials only what the policy allows and takes no redirect,
// as PlainClient does, but reads as much as its caller does. Each caller
// bounds its own answers (a workspace's at 4 MiB, a room's file at 100 MiB),
// where PlainClient's 8 MiB would cut a file short.
func RoomClient(p Policy) *http.Client {
	return &http.Client{
		Transport: newTransport(p, callHeaderTimeout),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: a sandbox room may not redirect", ErrRefused)
		},
	}
}

// PlainClient is a client for calls that carry no server's credentials, such
// as asking a sandbox room whether it is ready, or a sandbox provider for a
// room: it dials only what the policy allows, takes no redirect and reads at
// most 8 MiB.
func PlainClient(p Policy) *http.Client {
	// A provider can take minutes to answer a request that makes a room, so
	// this waits as long as a tool call does; each caller bounds its own.
	return newClient(newTransport(p, callHeaderTimeout), "", time.Time{})
}

func New(sec Secrets, p Policy, timeout time.Duration) *Discoverer {
	return &Discoverer{
		secrets:   sec,
		transport: newTransport(p, headerTimeout),
		calls:     newTransport(p, callHeaderTimeout),
		timeout:   timeout,
		budget:    Budget,
	}
}

// Reach is where a run calls a server, and the client to call it with. A URL
// server is its URL. A command server is started in its team's sandbox, if it
// is not running, and is that room's address, called with the headers the
// provider and the room want.
//
// A command that exited is told without its output: a run's error is read
// by everyone in its conversation, guests among them, and the output is for
// the team, which a discovery tells it to. Its Error never says the output;
// the error a run gets does not carry it either.
func (d *Discoverer) Reach(ctx context.Context, s db.McpServer) (string, *http.Client, error) {
	room, err := d.room(ctx, s)
	var exit *sandbox.ExitError
	if errors.As(err, &exit) {
		quiet := *exit
		quiet.Output = ""
		return "", nil, fmt.Errorf("%w: %w", ErrRoom, &quiet)
	}
	if err != nil {
		return "", nil, err
	}
	return d.dial(ctx, s, room, d.calls, time.Time{})
}

// room is a command server's endpoint, or nil for a URL server.
func (d *Discoverer) room(ctx context.Context, s db.McpServer) (*sandbox.Endpoint, error) {
	if s.Url != nil {
		return nil, nil
	}
	if d.rooms == nil {
		return nil, ErrCommandServer
	}

	ep, err := d.rooms.Ensure(ctx, s.TeamID, s)
	if errors.Is(err, sandbox.ErrNoProvider) {
		return nil, ErrCommandServer
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRoom, err)
	}
	return &ep, nil
}

// dial is the address and the client of a server, once its room, if it has
// one, is ready.
func (d *Discoverer) dial(
	ctx context.Context, s db.McpServer, room *sandbox.Endpoint, base http.RoundTripper, deadline time.Time,
) (string, *http.Client, error) {
	if room == nil {
		c, err := d.httpClient(ctx, s, base, deadline)
		return *s.Url, c, err
	}

	// A room is called with the headers its provider and its own token ask
	// for, whatever the scheme: the address is the provider's, which the
	// transport's policy has already allowed, and the token is the room's own
	// and reaches nothing else.
	c := newClient(base, "", deadline)
	c.Transport = headers{h: room.Header, next: c.Transport}
	return room.URL, c, nil
}

// httpClient calls a server as it is reached: with its sign-in's token,
// renewed as it runs out, or with its static token, or with none. A sign-in
// that cannot give a token now fails here, before any call is made.
func (d *Discoverer) httpClient(ctx context.Context, s db.McpServer, base http.RoundTripper, deadline time.Time) (*http.Client, error) {
	if s.AuthKind != "oauth" || d.connections == nil {
		token, err := d.tokenFor(ctx, s)
		if err != nil {
			return nil, err
		}
		return newClient(base, token, deadline), nil
	}
	t := &tokens{d: d, s: s}
	if _, err := t.get(ctx, ""); err != nil {
		return nil, err
	}
	c := newClient(base, "", deadline)
	c.Transport = renewing{t: t, next: c.Transport}
	return c, nil
}

func (d *Discoverer) Discover(ctx context.Context, s db.McpServer) ([]Tool, error) {
	// Before the timeout starts: a room's cold start is not the server being
	// slow. The budget bounds the start alone.
	starting, end := context.WithTimeoutCause(ctx, d.budget, errBudget)
	room, err := d.room(starting, s)
	spent := errors.Is(context.Cause(starting), errBudget)
	end()
	if err != nil && spent {
		return nil, fmt.Errorf("%w: %w", ErrRoom, sandbox.ErrNotReady)
	}
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()

	endpoint, httpClient, err := d.dial(ctx, s, room, d.transport, deadline)
	if err != nil {
		return nil, err
	}

	// Told the extension whether or not the team has turned the server's
	// apps on, so its tools' pages and visibility are known before they are:
	// turning apps on needs no discovery again. A run's connection, and an
	// app's call, tell it only where apps are on (runtime's dialer).
	caps := &sdk.ClientCapabilities{}
	for id, settings := range AppsSettings() {
		caps.AddExtension(id, settings)
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "openarity-brain", Version: "v0.1.0"},
		&sdk.ClientOptions{Capabilities: caps})
	quiet := mcp.NewQuiet(httpClient)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:             endpoint,
		HTTPClient:           quiet.Client(),
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, fmt.Errorf("connecting: %w", cutOff(quiet, err))
	}
	defer func() {
		quiet.EndReplies()
		_ = session.Close()
	}()

	tools, err := collect(session.Tools(ctx, nil))
	return tools, cutOff(quiet, err)
}

// cutOff is err, or why the server was cut off when it was: what the MCP SDK
// says of a connection that was failed is not why.
func cutOff(quiet *mcp.Quiet, err error) error {
	if cause := quiet.CutOff(); err != nil && cause != "" {
		return errors.New("the server was cut off: " + cause)
	}
	return err
}

// ErrNotSignedIn is a server that signs in and has no sign-in: never made,
// or disconnected. Someone connects it on the dashboard.
var ErrNotSignedIn = errors.New("the server needs signing in: connect it on the dashboard")

// tokenFor is the token a server is called with: its sign-in's access token,
// or the static one its auth_secret_ref names, or none.
func (d *Discoverer) tokenFor(ctx context.Context, s db.McpServer) (string, error) {
	if s.AuthKind != "oauth" {
		return d.token(ctx, s.AuthSecretRef)
	}
	v, err := d.secrets.Get(ctx, secrets.Path(s.TeamID, secrets.KindMCPOAuth, s.ID), OAuthAccessKey)
	if errors.Is(err, secrets.ErrNotFound) || (err == nil && v == "") {
		return "", ErrNotSignedIn
	}
	if err != nil {
		return "", fmt.Errorf("reading the server's sign-in: %w", err)
	}
	return v, nil
}

// The keys of a sign-in's secret, written whole.
const (
	OAuthAccessKey  = "access_token"
	OAuthRefreshKey = "refresh_token"
	OAuthExpiryKey  = "expires_at"
)

func (d *Discoverer) token(ctx context.Context, ref *string) (string, error) {
	if ref == nil {
		return "", nil
	}

	i := strings.LastIndexByte(*ref, '#')
	if i < 0 {
		return "", errors.New("auth_secret_ref is not path#key")
	}

	v, err := d.secrets.Get(ctx, (*ref)[:i], (*ref)[i+1:])
	if err != nil {
		return "", fmt.Errorf("reading the server's token: %w", err)
	}
	if v == "" {
		return "", fmt.Errorf("%w: the server's token is empty", secrets.ErrNotFound)
	}
	return v, nil
}

func collect(tools iter.Seq2[*sdk.Tool, error]) ([]Tool, error) {
	var out []Tool
	seen := map[string]bool{}

	for t, err := range tools {
		if err != nil {
			return nil, fmt.Errorf("listing tools: %w", err)
		}
		if len(out) == maxTools {
			return nil, fmt.Errorf("%w: more than %d tools", ErrUnusable, maxTools)
		}

		tool, err := convert(t)
		if err != nil {
			return nil, err
		}
		if seen[tool.Name] {
			return nil, fmt.Errorf("%w: %s is offered twice", ErrUnusable, tool.Name)
		}
		seen[tool.Name] = true
		out = append(out, tool)
	}

	return out, nil
}

func convert(t *sdk.Tool) (Tool, error) {
	if !toolName.MatchString(t.Name) {
		return Tool{}, fmt.Errorf("%w: a tool name that is not 1-64 letters, digits, hyphens or underscores", ErrUnusable)
	}

	schema := json.RawMessage(`{"type":"object"}`)
	if t.InputSchema != nil {
		raw, err := json.Marshal(t.InputSchema)
		if err != nil {
			return Tool{}, fmt.Errorf("%w: %s has an input schema that is not JSON", ErrUnusable, t.Name)
		}
		schema = raw
	}

	switch {
	case len(t.Description) > maxDescriptionBytes:
		return Tool{}, fmt.Errorf("%w: %s has a description over 16 KiB", ErrUnusable, t.Name)
	case len(schema) > maxSchemaBytes:
		return Tool{}, fmt.Errorf("%w: %s has an input schema over 64 KiB", ErrUnusable, t.Name)
	case strings.ContainsRune(t.Description, 0) || bytes.Contains(schema, []byte(`\u0000`)):
		return Tool{}, fmt.Errorf("%w: %s contains a NUL character", ErrUnusable, t.Name)
	}

	var hints json.RawMessage
	if t.Annotations != nil {
		raw, err := json.Marshal(t.Annotations)
		if err != nil {
			return Tool{}, fmt.Errorf("%w: %s has annotations that are not JSON", ErrUnusable, t.Name)
		}
		hints = raw
	}

	return Tool{Name: t.Name, Description: t.Description, InputSchema: schema, Annotations: hints, UI: uiOf(t.Meta)}, nil
}

// uiOf is a tool's _meta.ui, or nil when it says nothing this brain reads.
// The page and the visibility are read apart: a tool only an app calls
// often has no page of its own. A resourceUri not ui:// is no page, as a
// tool is still a tool to a host that cannot draw it.
func uiOf(meta sdk.Meta) *ToolUI {
	ui, ok := meta["ui"].(map[string]any)
	if !ok {
		return nil
	}
	var out ToolUI
	if uri, _ := ui["resourceUri"].(string); strings.HasPrefix(uri, "ui://") &&
		len(uri) <= maxResourceURIBytes && !strings.ContainsRune(uri, 0) {
		out.ResourceURI = uri
	}
	out.Visibility = visibilityOf(ui["visibility"])
	if out.ResourceURI == "" && out.Visibility == nil {
		return nil
	}
	return &out
}

// visibilityOf is who a tool's visibility names, failing closed: absent is
// the extension's default, both (nil); present, it is the names it lists
// that this brain knows, in their case, so a list of none it knows, or
// anything but a list, is nobody (empty, not nil). A tool kept from the
// model by a list this brain misread is never offered to a run.
func visibilityOf(v any) []string {
	if v == nil {
		return nil
	}
	list, _ := v.([]any)
	out := []string{}
	for _, item := range list {
		who, _ := item.(string)
		if (who == VisibleToModel || who == VisibleToApp) && !slices.Contains(out, who) {
			out = append(out, who)
		}
	}
	return out
}
