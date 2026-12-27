package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/objects"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

const testSigHeader = "X-Test-Signature"

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// hookProvider stands in for every adapter. The handler test must not import
// custom — that would be an import cycle, and it would also tie the request
// path to one adapter's signature scheme.
type hookProvider struct {
	name   string
	routes []Route
	keys   []string

	result   Result
	parseErr error

	verifies int
	parses   int
	sawReq   WebhookRequest
	sawCreds Credentials

	verifiedBody []byte

	// bodies is what FetchAttachment resolves a ref to. The stub implements
	// Fetcher unconditionally, because the handler asks the provider for
	// attachments on every delivery and an adapter that produces refs it
	// cannot resolve is providertest's problem, not the handler's.
	bodies map[string][]byte
}

func (p *hookProvider) FetchAttachment(
	_ context.Context, _ WebhookRequest, ref string, _ Credentials,
) ([]byte, error) {
	body, ok := p.bodies[ref]
	if !ok {
		return nil, errors.New("no such attachment")
	}
	return body, nil
}

func newHookProvider() *hookProvider {
	return &hookProvider{
		name:   "stub",
		routes: []Route{{Method: http.MethodPost}},
		keys:   []string{KeySigning},
		result: Result{Messages: []Inbound{validInbound()}},
		bodies: map[string][]byte{},
	}
}

func validInbound() Inbound {
	return Inbound{
		ExternalID: "m-1",
		Author:     Author{Ref: "u-1", DisplayName: "Asha"},
		Session:    Session{Ref: "c-1", Kind: SessionDirect},
		Text:       "what's our deploy status?",
	}
}

func (p *hookProvider) Name() string    { return p.name }
func (p *hookProvider) Routes() []Route { return p.routes }
func (p *hookProvider) Keys() []string  { return p.keys }

func (p *hookProvider) Verify(req WebhookRequest, creds Credentials) error {
	p.verifies++
	p.sawCreds = creds
	p.verifiedBody = req.Body

	secret := creds.Get(KeySigning)
	if secret == "" {
		return errors.New("stub: no signing secret")
	}
	if req.Header.Get(testSigHeader) != secret {
		return errors.New("stub: bad signature")
	}
	return nil
}

func (p *hookProvider) Parse(req WebhookRequest, _ Credentials) (Result, error) {
	p.parses++
	p.sawReq = req
	if p.parseErr != nil {
		return Result{}, p.parseErr
	}
	return p.result, nil
}

type fakeStore struct {
	channel db.Channel
	// bot is the channel's, of its id; nil is a channel with none.
	bot    *db.Bot
	botErr error
	getErr error

	senders   map[string]uuid.UUID
	findErr   error
	recordErr error

	gets    int
	pending []db.RecordPendingSenderParams
	// told is every waiting notice asked for; toldBefore is who already was.
	told       []db.NoteWaitingSenderParams
	toldBefore map[string]bool
	noteErr    error
	kicked     []int64

	// bodyDrained is what the caller's request body reader sets, so a test can
	// assert the order the handler did things in.
	bodyDrained  *bool
	drainedOnGet bool
	ours         map[string]bool
}

func (s *fakeStore) GetBot(_ context.Context, id uuid.UUID) (db.Bot, error) {
	if s.botErr != nil {
		return db.Bot{}, s.botErr
	}
	if s.bot == nil || s.bot.ID != id {
		return db.Bot{}, pgx.ErrNoRows
	}
	return *s.bot, nil
}

func (s *fakeStore) GetChannel(_ context.Context, id uuid.UUID) (db.Channel, error) {
	s.gets++
	if s.bodyDrained != nil {
		s.drainedOnGet = *s.bodyDrained
	}
	if s.getErr != nil {
		return db.Channel{}, s.getErr
	}
	if id != s.channel.ID {
		return db.Channel{}, pgx.ErrNoRows
	}
	return s.channel, nil
}

func (s *fakeStore) FindChannelSender(_ context.Context, arg db.FindChannelSenderParams) (uuid.UUID, error) {
	if s.findErr != nil {
		return uuid.Nil, s.findErr
	}
	if id, ok := s.senders[arg.SenderRef]; ok {
		return id, nil
	}
	return uuid.Nil, pgx.ErrNoRows
}

func (s *fakeStore) RecordPendingSender(_ context.Context, arg db.RecordPendingSenderParams) (int64, error) {
	if s.recordErr != nil {
		return 0, s.recordErr
	}
	s.pending = append(s.pending, arg)
	return 1, nil
}

func (s *fakeStore) IsChannelBot(_ context.Context, arg db.IsChannelBotParams) (bool, error) {
	return s.ours[arg.Ref], nil
}

func (s *fakeStore) NoteWaitingSender(_ context.Context, arg db.NoteWaitingSenderParams) (int64, error) {
	if s.noteErr != nil {
		return 0, s.noteErr
	}
	if s.toldBefore[arg.SenderRef] {
		return 0, pgx.ErrNoRows
	}
	if s.toldBefore == nil {
		s.toldBefore = map[string]bool{}
	}
	s.toldBefore[arg.SenderRef] = true
	s.told = append(s.told, arg)
	return int64(len(s.told)), nil
}

func (s *fakeStore) SeeChatPerson(context.Context, db.SeeChatPersonParams) error { return nil }

func (s *fakeStore) NamesInChat(context.Context, db.NamesInChatParams) ([]db.NamesInChatRow, error) {
	return nil, nil
}

func (s *fakeStore) AgentsAndBots(context.Context, db.AgentsAndBotsParams) (db.AgentsAndBotsRow, error) {
	return db.AgentsAndBotsRow{}, nil
}

func (s *fakeStore) SpendAsk(context.Context, db.SpendAskParams) (int64, error) {
	return 0, nil
}

func (s *fakeStore) KickNotice(_ context.Context, id int64) error {
	s.kicked = append(s.kicked, id)
	return nil
}

type fakeSecrets struct {
	values map[string]string
	// byPath, when set, keys values by path too: a path missing from it
	// holds nothing, so a read of the wrong path finds no secret.
	byPath map[string]map[string]string
	err    error

	paths []string
	keys  []string
}

func (f *fakeSecrets) Get(_ context.Context, path, key string) (string, error) {
	f.paths = append(f.paths, path)
	f.keys = append(f.keys, key)
	if f.err != nil {
		return "", f.err
	}
	values := f.values
	if f.byPath != nil {
		values = f.byPath[path]
	}
	v, ok := values[key]
	if !ok {
		return "", secrets.ErrNotFound
	}
	return v, nil
}

type fakeSink struct {
	err error
	// first is what the first Deliver answers, before err.
	first error

	batches [][]Delivery
	channel Channel
}

func (f *fakeSink) Deliver(_ context.Context, ch Channel, msgs []Delivery) error {
	f.channel = ch
	f.batches = append(f.batches, msgs)
	if len(f.batches) == 1 && f.first != nil {
		return f.first
	}
	return f.err
}

func (f *fakeSink) delivered() []Delivery {
	var out []Delivery
	for _, b := range f.batches {
		out = append(out, b...)
	}
	return out
}

const testSecret = "oawh_test"

type harness struct {
	provider *hookProvider
	store    *fakeStore
	secrets  *fakeSecrets
	sink     *fakeSink
	objects  *fakeObjects
	mux      *http.ServeMux

	channelID uuid.UUID
	teamID    uuid.UUID
	userID    uuid.UUID
	// notifies mounts the provider as a Notifier, as Telegram is.
	notifies bool
	// logs is what the handler logged.
	logs *bytes.Buffer
}

type notifyingProvider struct{ *hookProvider }

func (notifyingProvider) Notice(Channel, Notice, Credentials) (OutboundRequest, error) {
	return OutboundRequest{}, nil
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	h := &harness{
		provider:  newHookProvider(),
		channelID: uuid.New(),
		teamID:    uuid.New(),
		userID:    uuid.New(),
	}

	h.store = &fakeStore{
		channel: db.Channel{ID: h.channelID, TeamID: h.teamID, Provider: "stub", Name: "support"},
		// A provider with bots: the channel's own, of its id, answering
		// everywhere.
		bot: &db.Bot{
			ID: h.channelID, TeamID: h.teamID, ChannelID: h.channelID, Name: "support", AnswersIn: "everywhere",
		},
		senders: map[string]uuid.UUID{"u-1": h.userID},
	}
	h.secrets = &fakeSecrets{values: map[string]string{KeySigning: testSecret}}
	h.sink = &fakeSink{}
	h.objects = newFakeObjects()

	h.mount(t)
	return h
}

// mount rebuilds the router, so a test that changes the provider's routes can
// call it again.
func (h *harness) mount(t *testing.T) {
	t.Helper()

	var p Provider = h.provider
	if h.notifies {
		p = notifyingProvider{h.provider}
	}
	registry, err := NewRegistry(p)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	h.mux = http.NewServeMux()
	ingest := NewIngest(h.objects, h.objects, nil, discardLogger())
	h.logs = &bytes.Buffer{}
	New(slog.New(slog.NewTextHandler(h.logs, nil)), h.store, h.secrets, registry, h.sink, ingest, h.store).Register(h.mux, nil)
}

func (h *harness) path() string {
	return "/hooks/stub/" + h.channelID.String()
}

// send is the whole request path: a signed POST to this harness's channel.
func (h *harness) send(t *testing.T, body string, signed bool) *httptest.ResponseRecorder {
	t.Helper()
	return h.do(t, h.request(t, http.MethodPost, h.path(), strings.NewReader(body), signed))
}

func (h *harness) request(t *testing.T, method, path string, body io.Reader, signed bool) *http.Request {
	t.Helper()

	req := httptest.NewRequestWithContext(t.Context(), method, path, body)
	if signed {
		req.Header.Set(testSigHeader, testSecret)
	}
	return req
}

func (h *harness) do(t *testing.T, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

// A signed delivery from a known sender is the entire point of the package.
func TestASignedDeliveryReachesTheSink(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	got := h.sink.delivered()
	if len(got) != 1 {
		t.Fatalf("delivered %d messages, want 1", len(got))
	}
	if got[0].ExternalID != "m-1" {
		t.Errorf("ExternalID = %q, want m-1", got[0].ExternalID)
	}
	if got[0].UserID != h.userID {
		t.Errorf("UserID = %s, want the resolved sender %s", got[0].UserID, h.userID)
	}
	if h.sink.channel.ID != h.channelID {
		t.Errorf("delivered to channel %s, want %s", h.sink.channel.ID, h.channelID)
	}

	// The team travels with it. Without it the sink cannot write a session,
	// and authorising one later would need a second lookup of the channel.
	if h.sink.channel.TeamID != h.teamID {
		t.Errorf("delivered with team %s, want %s", h.sink.channel.TeamID, h.teamID)
	}
}

// A provider retries on any non-2xx, so refusing must be reserved for a
// request we genuinely cannot accept. Everything we choose to drop is a 200.
func TestOnlyABadSignatureIsRefused(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		setup    func(*harness)
		signed   bool
		wantCode int
	}{
		"a signed message": {
			signed: true, wantCode: http.StatusOK,
		},
		"a forged signature": {
			signed: false, wantCode: http.StatusForbidden,
		},
		"a result with no messages": {
			setup:  func(h *harness) { h.provider.result = Result{} },
			signed: true, wantCode: http.StatusOK,
		},
		"an unknown sender": {
			setup:  func(h *harness) { h.store.senders = nil },
			signed: true, wantCode: http.StatusOK,
		},
		"a payload that does not parse": {
			setup:  func(h *harness) { h.provider.parseErr = errors.New("not json") },
			signed: true, wantCode: http.StatusOK,
		},
		"a message the adapter built wrong": {
			setup: func(h *harness) {
				bad := validInbound()
				bad.ExternalID = ""
				h.provider.result = Result{Messages: []Inbound{bad}}
			},
			signed: true, wantCode: http.StatusOK,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			if tc.setup != nil {
				tc.setup(h)
			}

			if rec := h.send(t, `{}`, tc.signed); rec.Code != tc.wantCode {
				t.Errorf("%s = %d, want %d: %s", name, rec.Code, tc.wantCode, rec.Body)
			}
		})
	}
}

// Parse must never run on bytes Verify has not accepted, or a forged request
// reaches a JSON decoder.
func TestParseIsNotCalledOnAForgedRequest(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.send(t, `{}`, false)

	if h.provider.parses != 0 {
		t.Errorf("Parse ran %d times on an unverified body, want 0", h.provider.parses)
	}
	if len(h.sink.batches) != 0 {
		t.Error("a forged request reached the sink")
	}
}

// Nothing about the request may leak whether a channel id exists. The body is
// read first so a stranger cannot time the difference, and the answer is the
// same 403 a wrong signature gets.
func TestAnUnknownChannelIsRefusedAfterTheBodyIsRead(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	drained := false
	h.store.bodyDrained = &drained
	body := &watchedBody{data: []byte(`{"id":"m-1"}`), done: &drained}

	rec := h.do(t, h.request(t, http.MethodPost,
		"/hooks/stub/"+uuid.New().String(), body, true))

	if rec.Code != http.StatusForbidden {
		t.Errorf("unknown channel = %d, want 403", rec.Code)
	}
	if !h.store.drainedOnGet {
		t.Error("the channel was looked up before the body was read — that is a timing oracle")
	}
}

// A malformed id is answered like a missing one. Telling the sender their
// uuid was the wrong shape is still a signal.
func TestAMalformedChannelIDIsRefused(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	rec := h.do(t, h.request(t, http.MethodPost, "/hooks/stub/not-a-uuid", strings.NewReader(`{}`), true))
	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if h.store.gets != 0 {
		t.Error("an unparseable id reached the database")
	}
}

// The path chooses the adapter; the row says which adapter the channel was
// created for. A Slack channel id posted to the Telegram path is refused, and
// refused the same way a bad signature is.
func TestAChannelBelongingToAnotherProviderIsRefused(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.store.channel.Provider = "telegram"

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if h.provider.verifies != 0 {
		t.Error("Verify ran for a channel belonging to another provider")
	}
}

// Fail closed. Verify must never be called with an empty secret, because
// hmac.Equal("", "") is true and a missing credential would become a
// forgery oracle.
func TestAnUnreachableSecretStoreIs503(t *testing.T) {
	t.Parallel()

	for name, err := range map[string]error{
		"the store is down":     secrets.ErrUnavailable,
		"the secret is missing": secrets.ErrNotFound,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			h.secrets.err = err

			if rec := h.send(t, `{}`, true); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503", rec.Code)
			}
			if h.provider.verifies != 0 {
				t.Error("Verify ran without a credential")
			}
		})
	}
}

// A key the adapter declared but the store does not hold is our configuration
// problem, not the sender's — and it must not be handed to Verify as "".
func TestADeclaredKeyThatIsMissingIs503(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.keys = []string{KeySigning, KeyVerifyToken}
	h.mount(t)

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", rec.Code)
	}
	if h.provider.verifies != 0 {
		t.Error("Verify ran with an incomplete credential set")
	}
}

// The adapter is given exactly the keys it declared, scoped to the channel in
// the URL. Anything wider would let one adapter read another channel's
// credentials.
func TestTheAdapterGetsOnlyTheKeysItDeclared(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.secrets.values[KeyVerifyToken] = "not-yours"

	h.send(t, `{}`, true)

	if got := h.provider.sawCreds; len(got) != 1 || got.Get(KeySigning) != testSecret {
		t.Errorf("credentials = %v, want only the declared %s", got, KeySigning)
	}

	want := secrets.Path(h.teamID, secrets.KindChannel, h.channelID)
	for _, path := range h.secrets.paths {
		if path != want {
			t.Errorf("read %q, want the channel's own path %q", path, want)
		}
	}
}

func TestAnOversizedBodyIs413(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	huge := strings.Repeat("a", maxBody+1)
	if rec := h.send(t, huge, true); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body = %d, want 413", rec.Code)
	}
	if h.provider.verifies != 0 {
		t.Error("an oversized body reached Verify")
	}
}

// A body that stops arriving is not a body we can verify. Treating a short
// read as an empty body would hand Verify bytes the sender never finished
// sending.
func TestAnUnreadableBodyIs400(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	rec := h.do(t, h.request(t, http.MethodPost, h.path(), failingBody{}, true))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if h.provider.verifies != 0 {
		t.Error("a truncated body reached Verify")
	}
}

func TestABodyAtTheLimitIsAccepted(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	if rec := h.send(t, strings.Repeat("a", maxBody), true); rec.Code != http.StatusOK {
		t.Errorf("a body at the limit = %d, want 200", rec.Code)
	}
}

// Slack will not accept a webhook URL until the endpoint echoes its
// challenge, so Result.Ack has to reach the wire.
func TestResultAckIsEchoed(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.result = Result{Ack: []byte("challenge-value")}

	rec := h.send(t, `{}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != "challenge-value" {
		t.Errorf("body = %q, want the handshake echo", rec.Body.String())
	}
}

// An adapter may acknowledge and deliver in the same request, so the ack must
// not depend on there being no messages.
func TestAnAckAndAMessageTogether(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.result = Result{Messages: []Inbound{validInbound()}, Ack: []byte("ok")}

	rec := h.send(t, `{}`, true)
	if rec.Body.String() != "ok" {
		t.Errorf("body = %q, want the ack", rec.Body.String())
	}
	if len(h.sink.delivered()) != 1 {
		t.Error("the message was dropped because there was an ack")
	}
}

// The adapter sees values, not the request. Anything it could reach through
// *http.Request — the socket, the context, the caller's identity — is
// deliberately not there.
func TestTheAdapterSeesTheRequestAsValues(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.routes = []Route{{Method: http.MethodPost, Suffix: "/events"}}
	h.mount(t)

	before := time.Now()
	req := h.request(t, http.MethodPost, h.path()+"/events?team=T1", strings.NewReader(`{"id":"m-1"}`), true)
	req.Header.Set("X-Custom", "kept")
	h.do(t, req)

	got := h.provider.sawReq
	switch {
	case got.Method != http.MethodPost:
		t.Errorf("Method = %q", got.Method)
	case got.Suffix != "/events":
		t.Errorf("Suffix = %q, want the route's own suffix", got.Suffix)
	case string(got.Body) != `{"id":"m-1"}`:
		t.Errorf("Body = %q", got.Body)
	case got.Header.Get("X-Custom") != "kept":
		t.Error("headers were not passed through")
	case got.Query.Get("team") != "T1":
		t.Errorf("Query = %v", got.Query)
	}

	// ReceivedAt is the handler's clock. An adapter reaching for time.Now
	// cannot be tested for freshness, so the value has to arrive with the
	// request.
	if got.ReceivedAt.Before(before) || got.ReceivedAt.After(time.Now()) {
		t.Errorf("ReceivedAt = %v, want a time from this request", got.ReceivedAt)
	}
}

// Verify sees the same bytes Parse does. A middleware or a handler that
// decoded first would break every signature scheme, because a signature covers
// the bytes on the wire and not their meaning.
func TestVerifyAndParseSeeTheSameBody(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	body := `{"id":"m-1","text":"hi"}`
	h.send(t, body, true)

	if string(h.provider.verifiedBody) != body {
		t.Errorf("Verify saw %q, want the exact bytes %q", h.provider.verifiedBody, body)
	}
	if string(h.provider.sawReq.Body) != body {
		t.Errorf("Parse saw %q, want the exact bytes %q", h.provider.sawReq.Body, body)
	}
}

// An unapproved sender's message is dropped and their ref queued. The text
// they sent is never stored — that is the whole reason approval exists.
func TestAnUnknownSenderIsQueuedAndNotDelivered(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.store.senders = nil

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(h.sink.batches) != 0 {
		t.Error("an unapproved sender's message reached the sink")
	}
	if len(h.store.pending) != 1 {
		t.Fatalf("queued %d senders, want 1", len(h.store.pending))
	}
	if h.store.pending[0].SenderRef != "u-1" {
		t.Errorf("queued %q", h.store.pending[0].SenderRef)
	}
}

// One unapproved sender in a batch must not drop the approved ones with them.
func TestAKnownSenderIsDeliveredAlongsideAnUnknownOne(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	stranger := validInbound()
	stranger.ExternalID = "m-2"
	stranger.Author.Ref = "u-2"
	h.provider.result = Result{Messages: []Inbound{validInbound(), stranger}}

	h.send(t, `{}`, true)

	got := h.sink.delivered()
	if len(got) != 1 || got[0].ExternalID != "m-1" {
		t.Errorf("delivered %d messages, want only the approved sender's", len(got))
	}
	if len(h.store.pending) != 1 {
		t.Errorf("queued %d senders, want the stranger", len(h.store.pending))
	}
}

// A message the adapter built wrong is dropped, not delivered. Validate is on
// the type, so the handler is the one place it can be enforced for every
// adapter at once.
func TestAnInvalidMessageIsDroppedAndTheRestSurvive(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	bad := validInbound()
	bad.ExternalID = ""
	good := validInbound()
	good.ExternalID = "m-2"
	h.provider.result = Result{Messages: []Inbound{bad, good}}

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	got := h.sink.delivered()
	if len(got) != 1 || got[0].ExternalID != "m-2" {
		t.Errorf("delivered %v, want only the valid message", got)
	}
}

// An invalid message must not be queued as a pending sender either — an
// adapter bug would otherwise fill a channel's approval list.
func TestAnInvalidMessageIsNotResolved(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	bad := validInbound()
	bad.Session.Kind = "broadcast"
	h.provider.result = Result{Messages: []Inbound{bad}}

	h.send(t, `{}`, true)

	if len(h.store.pending) != 0 {
		t.Errorf("an unvalidated message queued %d senders", len(h.store.pending))
	}
}

// Our database being unreachable is not the sender's problem to interpret, and
// it is the one failure a retry actually fixes. Every write on this path is
// idempotent, so asking for the message again is free.
func TestADatabaseFailureAsksForARetry(t *testing.T) {
	t.Parallel()

	for name, setup := range map[string]func(*harness){
		"the channel lookup fails": func(h *harness) { h.store.getErr = errors.New("connection reset") },
		"resolving a sender fails": func(h *harness) { h.store.findErr = errors.New("connection reset") },
		"queueing a sender fails": func(h *harness) {
			h.store.senders = nil
			h.store.recordErr = errors.New("connection reset")
		},
		"the sink fails": func(h *harness) { h.sink.err = errors.New("connection reset") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHarness(t)
			setup(h)

			if rec := h.send(t, `{}`, true); rec.Code != http.StatusInternalServerError {
				t.Errorf("%s = %d, want 500 so the provider sends it again", name, rec.Code)
			}
		})
	}
}

// A channel that has been deleted is gone, not broken. It must stay a 403
// rather than becoming the 500 a real database failure gets.
func TestADeletedChannelIsRefusedNotRetried(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.store.getErr = pgx.ErrNoRows

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// A team deleted between reading the channel and writing the message gets
// the answer a deleted channel gets: refused, not retried, since a retry
// would find the channel gone.
func TestADeliveryToADeletedTeamIsRefusedNotRetried(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.sink.err = fmt.Errorf("deliver: %w", ErrTeamDeleted)

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
}

// A sender moved to another user while their message was delivered is
// asked for again, the retry resolving who they are now. That is expected,
// so it is no error in the log, as a failed delivery is.
func TestADeliveryWhoseSenderMovedIsRetried(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		err          error
		level, never string
	}{
		{fmt.Errorf("deliver: %w", ErrSenderGone), "level=INFO", "level=ERROR"},
		{errors.New("connection reset"), "level=ERROR", "level=INFO"},
	} {
		h := newHarness(t)
		h.sink.err = tc.err
		if rec := h.send(t, `{}`, true); rec.Code != http.StatusInternalServerError {
			t.Errorf("%v: status = %d, want 500, so the provider sends it again", tc.err, rec.Code)
		}
		if logs := h.logs.String(); !strings.Contains(logs, tc.level) || strings.Contains(logs, tc.never) {
			t.Errorf("%v: logged %q, want it at %s alone", tc.err, logs, tc.level)
		}
	}
}

// Every route an adapter declares is mounted, and the adapter is chosen by the
// path rather than by a lookup — so an unknown provider is a 404 from the mux
// before any query runs.
func TestEveryDeclaredRouteIsMounted(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.routes = []Route{
		{Method: http.MethodPost},
		{Method: http.MethodPost, Suffix: "/events"},
		{Method: http.MethodGet, Suffix: "/events"},
	}
	h.mount(t)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, h.path()},
		{http.MethodPost, h.path() + "/events"},
		{http.MethodGet, h.path() + "/events"},
	} {
		rec := h.do(t, h.request(t, tc.method, tc.path, strings.NewReader(`{}`), true))
		if rec.Code == http.StatusNotFound {
			t.Errorf("%s %s is not mounted", tc.method, tc.path)
		}
	}
}

func TestAnUnknownProviderIs404(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	rec := h.do(t, h.request(t, http.MethodPost,
		"/hooks/telegram/"+h.channelID.String(), strings.NewReader(`{}`), true))

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if h.store.gets != 0 {
		t.Error("an unknown provider reached the database")
	}
}

// A method the adapter did not declare is not served. Registering the handler
// for every verb would let a GET with a query string carry a payload past a
// signature scheme that only covers the body.
func TestAnUndeclaredMethodIsRefused(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	rec := h.do(t, h.request(t, http.MethodGet, h.path(), nil, true))
	if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
		t.Errorf("GET on a POST-only route = %d, want 405 or 404", rec.Code)
	}
}

// The routes exist to be registered on the webhook listener, which has no
// guard. A router that is not public would panic on a nil one.
func TestTheGatewayRouterIsPublic(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	registry, err := NewRegistry(h.provider)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	ingest := NewIngest(h.objects, h.objects, nil, discardLogger())
	if r := New(discardLogger(), h.store, h.secrets, registry, h.sink, ingest, nil); !r.Public() {
		t.Error("the gateway router is not public, so registering it needs a guard it will never have")
	}
}

// failingBody is a client that stops sending part way through.
type failingBody struct{}

func (failingBody) Read([]byte) (int, error) {
	return 0, errors.New("connection reset by peer")
}

// watchedBody records the moment the last byte is read, which is how the
// ordering test above distinguishes "read then look up" from the reverse.
type watchedBody struct {
	data []byte
	pos  int
	done *bool
}

func (b *watchedBody) Read(p []byte) (int, error) {
	if b.pos >= len(b.data) {
		*b.done = true
		return 0, io.EOF
	}
	n := copy(p, b.data[b.pos:])
	b.pos += n
	return n, nil
}

// The whole path, end to end: a signed delivery naming a file arrives, the
// handler resolves it against the provider, and the sink is handed bytes that
// were measured rather than claimed.
func TestAnAttachmentIsFetchedBeforeItIsDelivered(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.bodies["f-1"] = pngBytes

	in := validInbound()
	in.Attachments = []Attachment{{
		Ref:              "f-1",
		ClaimedFilename:  "label.png",
		ClaimedMediaType: "application/pdf",
		ClaimedSize:      1,
	}}
	h.provider.result = Result{Messages: []Inbound{in}}

	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	got := h.sink.delivered()
	if len(got) != 1 || len(got[0].Files) != 1 {
		t.Fatalf("delivered %+v", got)
	}

	f := got[0].Files[0]
	if f.MediaType != "image/png" {
		t.Errorf("MediaType = %q; the provider's claim of application/pdf survived", f.MediaType)
	}
	if f.SizeBytes != int64(len(pngBytes)) {
		t.Errorf("SizeBytes = %d, want %d", f.SizeBytes, len(pngBytes))
	}
	if _, stored := h.objects.put[f.ObjectKey]; !stored {
		t.Errorf("the sink was told about %s, which was never written", f.ObjectKey)
	}

	// The claim still travels alongside, so a log line can say what the
	// provider said it was sending.
	if len(got[0].Attachments) != 1 || got[0].Attachments[0].ClaimedMediaType != "application/pdf" {
		t.Errorf("the claim did not survive: %+v", got[0].Attachments)
	}
}

// The object is written under the channel's team, which is the team whose key
// seals it. Taking it from anywhere else would seal a file with a key its
// readers do not hold.
func TestAnAttachmentIsStoredUnderTheChannelsTeam(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.bodies["f-1"] = pngBytes

	in := validInbound()
	in.Attachments = []Attachment{{Ref: "f-1", ClaimedFilename: "label.png"}}
	h.provider.result = Result{Messages: []Inbound{in}}

	h.send(t, `{"id":"m-1"}`, true)

	if len(h.objects.teams) != 1 || h.objects.teams[0] != h.teamID {
		t.Fatalf("Put was called for teams %v, want [%s]", h.objects.teams, h.teamID)
	}
	if got := h.sink.delivered(); len(got) == 1 && len(got[0].Files) == 1 {
		if !objects.InTeam(got[0].Files[0].ObjectKey, h.teamID) {
			t.Errorf("key %q is not inside team %s", got[0].Files[0].ObjectKey, h.teamID)
		}
	}
}

// A file the provider cannot produce must not cost the message. The provider
// would replay the same failure on every retry, so a 500 here is an endpoint
// that eventually gets disabled.
func TestAMessageArrivesEvenWhenItsFileDoesNot(t *testing.T) {
	t.Parallel()

	h := newHarness(t)

	in := validInbound()
	in.Attachments = []Attachment{{Ref: "gone", ClaimedFilename: "label.png"}}
	h.provider.result = Result{Messages: []Inbound{in}}

	rec := h.send(t, `{"id":"m-1"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 — a missing file is not a retryable failure", rec.Code)
	}

	got := h.sink.delivered()
	if len(got) != 1 {
		t.Fatalf("delivered %d messages, want 1", len(got))
	}
	if len(got[0].Files) != 0 {
		t.Errorf("Files = %+v, want none", got[0].Files)
	}
	if got[0].Text != in.Text {
		t.Errorf("the message did not survive its attachment: %+v", got[0])
	}
}

// A sender who is not approved never reaches the sink, so their files must
// never reach the bucket either. Fetching before resolving would store bytes
// for a stranger and leave them with no row naming them.
func TestAnUnapprovedSendersFileIsNeverFetched(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.bodies["f-1"] = pngBytes

	in := validInbound()
	in.Author.Ref = "nobody"
	in.Attachments = []Attachment{{Ref: "f-1", ClaimedFilename: "label.png"}}
	h.provider.result = Result{Messages: []Inbound{in}}

	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}

	if len(h.objects.put) != 0 {
		t.Errorf("stored %d objects for a sender who was never approved", len(h.objects.put))
	}
	if got := h.sink.delivered(); len(got) != 0 {
		t.Errorf("delivered %+v", got)
	}
}

// A message the adapter produced badly is dropped in resolve, so its files
// must not be fetched either.
func TestAnInvalidMessagesFileIsNeverFetched(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.provider.bodies["f-1"] = pngBytes

	in := validInbound()
	in.ExternalID = ""
	in.Attachments = []Attachment{{Ref: "f-1", ClaimedFilename: "label.png"}}
	h.provider.result = Result{Messages: []Inbound{in}}

	h.send(t, `{"id":"m-1"}`, true)

	if len(h.objects.put) != 0 {
		t.Errorf("stored %d objects for a message that never validated", len(h.objects.put))
	}
}

// strangerHarness is a provider that tells strangers, and a stranger writing.
func strangerHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.notifies = true
	h.store.senders = nil
	h.store.channel.NotifyStrangers = true
	h.mount(t)
	return h
}

func TestAStrangerAskingTheBotIsToldOnceAndTheSenderKicked(t *testing.T) {
	t.Parallel()

	h := strangerHarness(t)
	for range 2 {
		if rec := h.send(t, `{}`, true); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rec.Code)
		}
	}

	if len(h.store.told) != 1 {
		t.Fatalf("told %d times, want once", len(h.store.told))
	}
	got := h.store.told[0]
	if got.TeamID != h.teamID || got.ChannelID != h.channelID || got.SenderRef != "u-1" ||
		got.SessionRef != "c-1" || got.SessionKind != "direct" || got.MessageRef != "m-1" {
		t.Errorf("notice = %+v, want u-1 told in c-1, quoting m-1", got)
	}
	if len(h.store.kicked) != 1 || h.store.kicked[0] != 1 {
		t.Errorf("kicked %v, want notice 1", h.store.kicked)
	}
	if len(h.sink.batches) != 0 {
		t.Error("a stranger's message reached the sink")
	}
}

func TestAStrangerIsNotToldWhenNothingWouldSendIt(t *testing.T) {
	t.Parallel()

	inGroup := validInbound()
	inGroup.Session.Kind = SessionGroup
	fromBot := validInbound()
	fromBot.Author.IsBot = true

	for name, tc := range map[string]struct {
		notifies, switchedOn bool
		in                   Inbound
	}{
		"a provider that sends no notices": {false, true, validInbound()},
		"a channel switched off":           {true, false, validInbound()},
		"a group message not to the bot":   {true, true, inGroup},
		"a bot":                            {true, true, fromBot},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.notifies = tc.notifies
			h.store.senders = nil
			h.store.channel.NotifyStrangers = tc.switchedOn
			h.provider.result = Result{Messages: []Inbound{tc.in}}
			h.mount(t)

			if rec := h.send(t, `{}`, true); rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			if len(h.store.told) != 0 || len(h.store.kicked) != 0 {
				t.Errorf("told %v, kicked %v, want neither", h.store.told, h.store.kicked)
			}
		})
	}
}

func TestAGroupMessageToTheBotTellsTheStranger(t *testing.T) {
	t.Parallel()

	h := strangerHarness(t)
	in := validInbound()
	in.Session.Kind = SessionGroup
	in.Mentions = []Mention{{SenderRef: "bot", IsUs: true}}
	h.provider.result = Result{Messages: []Inbound{in}}

	h.send(t, `{}`, true)
	if len(h.store.told) != 1 || h.store.told[0].SessionKind != "group" {
		t.Errorf("told %+v, want one group notice", h.store.told)
	}
}

// A notice that cannot be written leaves the stranger queued and the webhook
// answered: the queue is what they came for, and a retry would count them
// as seen twice.
func TestANoticeThatCannotBeWrittenStillQueuesTheStranger(t *testing.T) {
	t.Parallel()

	h := strangerHarness(t)
	h.store.noteErr = errors.New("disk full")

	if rec := h.send(t, `{}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if len(h.store.pending) != 1 || len(h.store.kicked) != 0 {
		t.Errorf("pending %d, kicked %v; want queued and nothing kicked", len(h.store.pending), h.store.kicked)
	}
}

// A hook names a bot, whose id is its channel's: what it is sent is
// delivered with that bot, its agent and where it answers. A channel with no
// bot (custom) is delivered with none, answering everywhere.
func TestAHookDeliversWithTheBotOfItsID(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	agent := uuid.New()
	h.store.bot = &db.Bot{
		ID: h.channelID, TeamID: h.teamID, ChannelID: h.channelID, AgentID: &agent,
		Name: "support", AnswersIn: string(AnswersInDirect),
	}
	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	got := h.sink.channel
	if got.BotID == nil || *got.BotID != h.channelID || got.AgentID == nil || *got.AgentID != agent ||
		got.AnswersIn != AnswersInDirect {
		t.Errorf("delivered with bot %v, agent %v, answering %q; want the bot of the hook's id, its agent and its scope",
			got.BotID, got.AgentID, got.AnswersIn)
	}
}

// A custom channel has no bot: what it is sent is delivered with none,
// answering everywhere. A channel of a provider with bots and no bot row is a
// fault: refused as an unknown id is, never delivered as if it answered
// everything.
func TestOnlyAChannelOfAProviderWithoutBotsHasNone(t *testing.T) {
	t.Parallel()

	custom := newHarness(t)
	custom.provider.name = "custom"
	custom.store.channel.Provider = "custom"
	custom.store.bot = nil
	custom.mount(t)
	if rec := custom.do(t, custom.request(t, http.MethodPost, "/hooks/custom/"+custom.channelID.String(),
		strings.NewReader(`{"id":"m-1"}`), true)); rec.Code != http.StatusOK {
		t.Fatalf("custom: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if got := custom.sink.channel; got.BotID != nil || got.AgentID != nil || got.AnswersIn != AnswersEverywhere {
		t.Errorf("a custom channel was delivered with bot %v, agent %v, answering %q; want none, everywhere",
			got.BotID, got.AgentID, got.AnswersIn)
	}

	missing := newHarness(t)
	missing.store.bot = nil
	if rec := missing.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusForbidden {
		t.Fatalf("a bot's provider with no bot row: status = %d, want 403, as for an unknown id", rec.Code)
	}
	if got := missing.sink.delivered(); len(got) != 0 {
		t.Errorf("delivered %d messages for a channel missing its bot; want none", len(got))
	}
}

// A bot that cannot be read is a retry, never a delivery answered by the
// hub in its place.
func TestABotThatCannotBeReadIsARetry(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.store.botErr = errors.New("connection reset")
	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body)
	}
	if got := h.sink.delivered(); len(got) != 0 {
		t.Errorf("delivered %d messages; want none until the bot is read", len(got))
	}
}

// A hook may name a bot with an id of its own: it is delivered on the bot's
// channel, as that bot, verified with the bot's own secret and no other. A
// bot's channel of another provider is refused as a channel's is; a bot
// deleted, or one whose channel is gone, is a hook nobody owns; a bot that
// cannot be read is a retry; and a bot with no secret of its own is
// unavailable, never verified with its channel's.
func TestAHookNamesABotOfItsOwnID(t *testing.T) {
	t.Parallel()

	withBot := func(t *testing.T) (*harness, uuid.UUID) {
		h := newHarness(t)
		bot := uuid.New()
		h.store.bot = &db.Bot{ID: bot, TeamID: h.teamID, ChannelID: h.channelID, Name: "ledger", AnswersIn: "everywhere"}
		return h, bot
	}
	post := func(t *testing.T, h *harness, bot uuid.UUID) *httptest.ResponseRecorder {
		return h.do(t, h.request(t, http.MethodPost, "/hooks/stub/"+bot.String(), strings.NewReader(`{"id":"m-1"}`), true))
	}
	nothing := func(t *testing.T, h *harness) {
		t.Helper()
		if len(h.sink.delivered()) != 0 {
			t.Errorf("delivered %d messages; want none", len(h.sink.delivered()))
		}
	}

	t.Run("its own id", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		if rec := post(t, h, bot); rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
		}
		if got := h.sink.channel; got.ID != h.channelID || got.BotID == nil || *got.BotID != bot {
			t.Errorf("delivered on channel %s as bot %v; want the bot's channel %s, as the bot", got.ID, got.BotID, h.channelID)
		}
		want := secrets.Path(h.teamID, secrets.KindChannel, bot)
		if len(h.secrets.paths) == 0 {
			t.Fatal("no secret was read to verify the hook")
		}
		for _, p := range h.secrets.paths {
			if p != want {
				t.Errorf("read secrets at %s; want only the bot's own %s", p, want)
			}
		}
	})

	t.Run("on another provider's channel", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		h.store.channel.Provider = "elsewhere"
		if rec := post(t, h, bot); rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want 403", rec.Code)
		}
		if len(h.secrets.paths) != 0 {
			t.Errorf("read %v; want nothing", h.secrets.paths)
		}
		nothing(t, h)
	})

	t.Run("deleted", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		h.store.bot = nil
		if rec := post(t, h, bot); rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want 403", rec.Code)
		}
		if len(h.secrets.paths) != 0 {
			t.Errorf("read %v; want nothing", h.secrets.paths)
		}
		nothing(t, h)
	})

	t.Run("its channel gone", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		h.store.bot.ChannelID = uuid.New()
		if rec := post(t, h, bot); rec.Code != http.StatusForbidden {
			t.Errorf("status = %d, want 403", rec.Code)
		}
		if len(h.secrets.paths) != 0 {
			t.Errorf("read %v; want nothing", h.secrets.paths)
		}
		nothing(t, h)
	})

	t.Run("cannot be read", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		h.store.botErr = errors.New("connection reset")
		if rec := post(t, h, bot); rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
		nothing(t, h)
	})

	t.Run("no secret of its own", func(t *testing.T) {
		t.Parallel()
		h, bot := withBot(t)
		channelPath := secrets.Path(h.teamID, secrets.KindChannel, h.channelID)
		h.secrets.byPath = map[string]map[string]string{channelPath: {KeySigning: testSecret}}
		if rec := post(t, h, bot); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", rec.Code)
		}
		for _, p := range h.secrets.paths {
			if p == channelPath {
				t.Errorf("read the channel's secret at %s for a bot of its own id", p)
			}
		}
		nothing(t, h)
	})
}

// A message's secret is its bot's, else its channel's, which is the
// channel's own bot's: a channel's own bot has the channel's id.
func TestASecretPathIsItsBotsElseItsChannels(t *testing.T) {
	t.Parallel()

	team, channel, bot := uuid.New(), uuid.New(), uuid.New()
	if got, want := SecretPath(team, channel, &bot), secrets.Path(team, secrets.KindChannel, bot); got != want {
		t.Errorf("with a bot: %s, want %s", got, want)
	}
	if got, want := SecretPath(team, channel, nil), secrets.Path(team, secrets.KindChannel, channel); got != want {
		t.Errorf("without one: %s, want %s", got, want)
	}
}

// A channel's id read as a bot whose channel is not that channel is
// delivered on the bot's own channel or none: here none is there, and the
// hook is refused as unknown, nothing delivered.
func TestABotOfAnotherChannelIsRefusedAsAnUnknownHook(t *testing.T) {
	t.Parallel()

	h := newHarness(t)
	h.store.bot.ChannelID = uuid.New()
	if rec := h.send(t, `{"id":"m-1"}`, true); rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body)
	}
	if got := h.sink.delivered(); len(got) != 0 {
		t.Errorf("delivered %d messages; want none", len(got))
	}
}
