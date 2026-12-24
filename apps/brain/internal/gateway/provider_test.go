package gateway

import (
	"net/http"
	"strings"
	"testing"
)

// A provider is the whole of what an adapter is, so these tests are about the
// one thing the seam itself decides: which adapter a request reaches. Everything
// about parsing belongs to the conformance kit, not here.

type stubProvider struct {
	name   string
	routes []Route
	keys   []string
}

func (s stubProvider) Name() string { return s.name }

func (s stubProvider) Routes() []Route {
	if s.routes == nil {
		return []Route{{Method: http.MethodPost}}
	}
	return s.routes
}

func (s stubProvider) Keys() []string {
	if s.keys == nil {
		return []string{KeySigning}
	}
	return s.keys
}

func (s stubProvider) Verify(WebhookRequest, Credentials) error { return nil }

func (s stubProvider) Parse(WebhookRequest, Credentials) (Result, error) { return Result{}, nil }

// A key an adapter did not declare reads as empty rather than panicking, and
// an empty secret must never verify. Every Verify therefore has to refuse ""
// explicitly — hmac.Equal("", "") is true, so an absent secret would otherwise
// become a forgery oracle.
func TestAnUndeclaredCredentialReadsAsEmpty(t *testing.T) {
	t.Parallel()

	creds := Credentials{KeySigning: "s3cr3t"}

	if got := creds.Get(KeySigning); got != "s3cr3t" {
		t.Errorf("Get(%q) = %q, want the secret", KeySigning, got)
	}
	if got := creds.Get(KeyVerifyToken); got != "" {
		t.Errorf("Get(%q) = %q, want empty", KeyVerifyToken, got)
	}

	var absent Credentials
	if got := absent.Get(KeySigning); got != "" {
		t.Errorf("Get on nil Credentials = %q, want empty", got)
	}
}

func TestRegistryFindsAProviderByName(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(stubProvider{name: "slack"})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	if _, ok := reg.Get("slack"); !ok {
		t.Error("a registered provider was not found")
	}
	if _, ok := reg.Get("discord"); ok {
		t.Error("an unregistered provider was found")
	}
}

// The name is the channels.provider column and a path segment, so it matches
// byte for byte. Folding case here would make "Slack" and "slack" two rows that
// route to one adapter, and only one of them would be the one anybody wrote.
func TestAProviderNameIsMatchedExactly(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(stubProvider{name: "slack"})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	if _, ok := reg.Get("Slack"); ok {
		t.Error("Slack resolved to the adapter registered as slack")
	}
}

// Two providers claiming one name means a channel row silently routes to
// whichever won the map write. Refusing at construction makes it a boot
// failure instead, which is the only moment anyone can act on it.
func TestRegistryRefusesDuplicateNames(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack"}, stubProvider{name: "slack"})
	if err == nil {
		t.Fatal("NewRegistry accepted two providers named slack")
	}
	if !strings.Contains(err.Error(), "slack") {
		t.Errorf("the error does not name the provider: %v", err)
	}
}

// An empty name would mount hooks at /hooks//{channel} and match a channel row
// nobody can write, so the adapter would be unreachable rather than wrong.
func TestRegistryRefusesAnEmptyName(t *testing.T) {
	t.Parallel()

	if _, err := NewRegistry(stubProvider{name: ""}); err == nil {
		t.Fatal("NewRegistry accepted a provider with no name")
	}
}

// A provider with no routes is registered, resolvable, and never called: the
// mux has nothing to mount for it. That is the silent kind of broken.
func TestRegistryRefusesAProviderWithNoRoutes(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{}})
	if err == nil {
		t.Fatal("NewRegistry accepted a provider that declares no routes")
	}
	if !strings.Contains(err.Error(), "slack") {
		t.Errorf("the error does not name the provider: %v", err)
	}
}

// An adapter that asks for no secret has nothing to verify a signature
// against, so its Verify can only be returning nil. That is an open webhook
// endpoint, and it is the one mistake here nobody notices from the outside.
func TestRegistryRefusesAProviderWithNoSecretKeys(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", keys: []string{}})
	if err == nil {
		t.Fatal("NewRegistry accepted a provider that declares no secret keys")
	}
	if !strings.Contains(err.Error(), "slack") {
		t.Errorf("the error does not name the provider: %v", err)
	}
}

// A brain with no adapters compiled in is a normal deployment, not an error —
// the API listener is the whole product until a channel is configured.
func TestARegistryWithNoProvidersIsValid(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry()
	if err != nil {
		t.Fatalf("NewRegistry with no providers: %v", err)
	}
	if _, ok := reg.Get("slack"); ok {
		t.Error("an empty registry resolved a name")
	}
}

func TestAProviderMayDeclareSeveralRoutes(t *testing.T) {
	t.Parallel()

	meta := stubProvider{name: "meta", routes: []Route{
		{Method: http.MethodGet},
		{Method: http.MethodPost},
	}}

	reg, err := NewRegistry(meta)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	got, ok := reg.Get("meta")
	if !ok {
		t.Fatal("meta was not registered")
	}
	if len(got.Routes()) != 2 {
		t.Errorf("Routes() = %v, want both the verification GET and the event POST", got.Routes())
	}
}

// A suffix is pasted onto "/hooks/{name}/{channel_id}". Without the slash,
// "events" mounts /hooks/slack/{channel_id}events — a path that is not what
// anyone configured and that no test of the adapter would reveal.
func TestRegistryRefusesASuffixWithNoLeadingSlash(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{
		{Method: http.MethodPost, Suffix: "events"},
	}})
	if err == nil {
		t.Fatal("NewRegistry accepted a suffix that does not start with /")
	}
	if !strings.Contains(err.Error(), "slack") {
		t.Errorf("the error does not name the provider: %v", err)
	}
}

// A trailing slash is a second path for the same route, and only one of them
// is the one written on the provider's configuration page.
func TestRegistryRefusesASuffixWithATrailingSlash(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{
		{Method: http.MethodPost, Suffix: "/events/"},
	}})
	if err == nil {
		t.Fatal("NewRegistry accepted a suffix ending in /")
	}
}

// An empty method makes the pattern " /hooks/slack/{channel_id}", which
// http.ServeMux rejects with a panic about pattern syntax — a long way from
// the adapter that wrote it.
func TestRegistryRefusesARouteWithNoMethod(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{{Method: ""}}})
	if err == nil {
		t.Fatal("NewRegistry accepted a route with no method")
	}
	if !strings.Contains(err.Error(), "slack") {
		t.Errorf("the error does not name the provider: %v", err)
	}
}

// Two identical routes panic the mux at boot with a message about a duplicate
// pattern. Catching it here says which adapter, which is the part that is hard
// to work out from the other message.
func TestRegistryRefusesTwoIdenticalRoutes(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{
		{Method: http.MethodPost, Suffix: "/events"},
		{Method: http.MethodPost, Suffix: "/events"},
	}})
	if err == nil {
		t.Fatal("NewRegistry accepted the same route twice")
	}
}

// The same suffix under two methods is how a provider serves a verification
// GET and an event POST on one URL, so it must stay legal.
func TestOneSuffixMayHaveTwoMethods(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(stubProvider{name: "slack", routes: []Route{
		{Method: http.MethodGet, Suffix: "/events"},
		{Method: http.MethodPost, Suffix: "/events"},
	}})
	if err != nil {
		t.Errorf("NewRegistry refused a GET and a POST on one suffix: %v", err)
	}
}

// Most of what arrives at a webhook is not a message — a reaction, an edit, a
// bot joining a room. The zero Result is how an adapter says "nothing to do",
// so it has to be a valid answer rather than something the handler treats as
// a parse failure.
func TestTheZeroResultIsNothingToDo(t *testing.T) {
	t.Parallel()

	var r Result

	if len(r.Messages) != 0 {
		t.Errorf("Messages = %v, want none", r.Messages)
	}
	if r.Ack != nil {
		t.Errorf("Ack = %q, want none", r.Ack)
	}
}

// A provider that can reply is found as a Replier by its name; one that
// cannot is not, rather than being found with a Reply that does nothing.
func TestTheRegistryKnowsWhichProvidersReply(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(&relay{}, &fetchProvider{})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, ok := reg.Replier("relay"); !ok {
		t.Error("the provider with Reply is not a Replier")
	}
	if _, ok := reg.Replier("fake"); ok {
		t.Error("a provider with no Reply was found as a Replier")
	}
	if _, ok := reg.Replier("nobody"); ok {
		t.Error("an unknown provider was found as a Replier")
	}
	if got := reg.Names(); len(got) != 2 || got[0] != "fake" || got[1] != "relay" {
		t.Errorf("Names = %v, want both, sorted", got)
	}
}

// setupStub completes its credentials; supplied is what it asks a person for.
type setupStub struct {
	stubProvider
	supplied []string
}

func (s setupStub) Supplied() []string { return s.supplied }

func (setupStub) SetupRequest(Credentials) (OutboundRequest, error) { return OutboundRequest{}, nil }

func (setupStub) Complete(int, []byte) (Credentials, []string, error) { return nil, nil, nil }

// A provider found by its Setup is the one that has it; the getter for one
// interface never answers for another.
func TestTheRegistryKnowsWhichProvidersSetUp(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(
		setupStub{stubProvider: stubProvider{name: "tg"}, supplied: []string{KeySigning}},
		&relay{},
	)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, ok := reg.Setup("tg"); !ok {
		t.Error("the provider with Setup is not found by it")
	}
	if _, ok := reg.Setup("relay"); ok {
		t.Error("a provider with no Setup was found by it")
	}
	if _, ok := reg.Setup("nobody"); ok {
		t.Error("an unknown provider was found by Setup")
	}
	if _, ok := reg.Replier("relay"); !ok {
		t.Error("registering a Setup lost the Replier beside it")
	}
}

// A person is never asked for a key the provider does not declare: the
// handler fetches only declared keys, so it would be stored and never read.
func TestARegistryRefusesASetupSuppliedAKeyItDoesNotDeclare(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(setupStub{stubProvider: stubProvider{name: "tg"}, supplied: []string{"bot_token"}})
	if err == nil || !strings.Contains(err.Error(), "bot_token") {
		t.Errorf("err = %v, want a refusal naming bot_token", err)
	}
}

// Only a provider that posts to an address takes one: Telegram replies into
// the chat it was asked in, and a reply URL there would be stored and ignored.
func TestOnlyAURLReplierTakesAReplyURL(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(&urlRelay{}, &relay{}, &fetchProvider{})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if !reg.TakesReplyURL("url-relay") {
		t.Error("a URLReplier does not take a reply URL")
	}
	for _, name := range []string{"relay", "fake", "nobody"} {
		if reg.TakesReplyURL(name) {
			t.Errorf("%s takes a reply URL", name)
		}
	}
}

type urlRelay struct{ relay }

func (*urlRelay) Name() string { return "url-relay" }

func (*urlRelay) RepliesToURL() {}

// socketProvider holds a connection: no webhook, no keys of its own.
type socketProvider struct{ stubProvider }

func (socketProvider) HoldsConnection() {}

func TestASocketProviderNeedsNoRoutesAndNoKeys(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(socketProvider{stubProvider{name: "whatsapp", routes: []Route{}, keys: []string{}}}, stubProvider{name: "slack"})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if !reg.HoldsConnection("whatsapp") || reg.HoldsConnection("slack") {
		t.Error("the registry does not know which provider holds a connection")
	}
	if got := reg.Sockets(); len(got) != 1 || got[0] != "whatsapp" {
		t.Errorf("Sockets = %v; want whatsapp alone", got)
	}
}

// A socket's route would be mounted as a webhook that nothing verifies.
func TestASocketProviderWithARouteIsRefused(t *testing.T) {
	t.Parallel()

	_, err := NewRegistry(socketProvider{stubProvider{name: "whatsapp", keys: []string{}}})
	if err == nil || !strings.Contains(err.Error(), "whatsapp") {
		t.Fatalf("NewRegistry = %v; want a socket with a route refused, by name", err)
	}
}

// noLimit says it replies with files and names no limit: refused, as it
// would otherwise quietly send none.
type noLimit struct{ relay }

func (*noLimit) Name() string      { return "nolimit" }
func (*noLimit) RepliesWithFiles() {}

// zeroLimit names a limit that takes nothing.
type zeroLimit struct{ fileRelay }

func (*zeroLimit) Name() string   { return "zero" }
func (*zeroLimit) MaxFile() int64 { return 0 }

// picturesNoFiles says its chat shows pictures and sends no files.
type picturesNoFiles struct{ relay }

func (*picturesNoFiles) Name() string   { return "nofiles" }
func (*picturesNoFiles) ShowsPictures() {}

func TestAFileReplierNamesWhatItTakes(t *testing.T) {
	t.Parallel()

	for name, p := range map[string]Provider{
		"no MaxFile": &noLimit{}, "a MaxFile of 0": &zeroLimit{}, "pictures and no files": &picturesNoFiles{},
	} {
		if _, err := NewRegistry(p); err == nil {
			t.Errorf("a provider with %s was registered", name)
		}
	}
	reg, err := NewRegistry(&relay{}, &fileRelay{most: 7}, &wholeRelay{}, &pictureRelay{fileRelay{most: 7}})
	if err != nil {
		t.Fatal(err)
	}
	// Only a provider that says its chat shows pictures is sent one, however
	// many files the others take.
	if !reg.Pictures("pictures") || reg.Pictures("filer") || reg.Pictures("whole") || reg.Pictures("relay") || reg.Pictures("nope") {
		t.Error("Pictures does not follow the marker")
	}
	if reg.MaxFile("filer") != 7 || reg.MaxFile("relay") != 0 || reg.MaxFile("nope") != 0 {
		t.Errorf("MaxFile = %d, %d, %d", reg.MaxFile("filer"), reg.MaxFile("relay"), reg.MaxFile("nope"))
	}
	if reg.WholeFiles("filer") || !reg.WholeFiles("whole") || reg.WholeFiles("relay") {
		t.Error("WholeFiles does not follow the marker")
	}
}

// liveProvider is read on its stream: nothing in, nothing out of its own.
type liveProvider struct{ stubProvider }

func (liveProvider) ReadLive()     {}
func (liveProvider) CalledByWord() {}

func live(name string) liveProvider {
	return liveProvider{stubProvider{name: name, routes: []Route{}, keys: []string{}}}
}

func TestTheRegistryKnowsWhichProvidersAreReadLiveAndCalledByWord(t *testing.T) {
	t.Parallel()

	socket := socketProvider{stubProvider{name: "whatsapp", routes: []Route{}, keys: []string{}}}
	reg, err := NewRegistry(live("app"), socket, stubProvider{name: "slack"})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	for name, want := range map[string]bool{"app": true, "whatsapp": false, "slack": false, "nobody": false} {
		if reg.ReadLive(name) != want || reg.CalledByWord(name) != want {
			t.Errorf("%s: read live %v, called by word %v; want %v for both", name, reg.ReadLive(name), reg.CalledByWord(name), want)
		}
	}
	// No process holds a connection for it: were it listed, one would wait to.
	if got := reg.Sockets(); len(got) != 1 || got[0] != "whatsapp" {
		t.Errorf("Sockets = %v; want whatsapp alone", got)
	}
}

// liveRelay is read on its stream and posts its answers too.
type liveRelay struct{ relay }

func (*liveRelay) Name() string    { return "both" }
func (*liveRelay) Routes() []Route { return nil }
func (*liveRelay) Keys() []string  { return nil }
func (*liveRelay) ReadLive()       {}

// liveSocket is read on its stream and holds a connection.
type liveSocket struct{ liveProvider }

func (liveSocket) HoldsConnection() {}

// A chat read live has no other way in or out: a route would be a webhook
// nothing verifies, and a reply would tell every answer twice.
func TestAProviderReadLiveHasNoOtherWayInOrOut(t *testing.T) {
	t.Parallel()

	for what, p := range map[string]Provider{
		"a route":      liveProvider{stubProvider{name: "app", keys: []string{}}},
		"a key":        liveProvider{stubProvider{name: "app", routes: []Route{}}},
		"replies":      &liveRelay{},
		"a connection": liveSocket{live("app")},
	} {
		if _, err := NewRegistry(p); err == nil || !strings.Contains(err.Error(), p.Name()) {
			t.Errorf("one with %s: NewRegistry = %v; want it refused, by name", what, err)
		}
	}
}
