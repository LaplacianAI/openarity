package device

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api/approvals"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/apps/brain/internal/triggers"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// errDown stands in for any failure of ours: the answer never says which.
var errDown = errors.New("connection reset by peer")

// fake is everything the routes ask, for one linked device and its person.
type fake struct {
	mu sync.Mutex

	times    []triggers.DeviceSchedule
	timesErr error
	due      []triggers.DeviceCall
	begun    triggers.Begun
	dueErr   error
	switched []string
	watches  []triggers.DeviceWatcher
	finds    []triggers.DeviceFind

	key       string // what the device's app holds
	row       db.DeviceByKeyRow
	signedOut *db.SignedOutDeviceRow
	keyErr    error
	keyReads  int
	seen      int
	seeErr    error

	claims   []db.ClaimDeviceParams
	claimErr error

	outs   []db.MarkDeviceSignedOutParams
	outRow db.Device
	outErr error

	bots    []db.ListDeviceBotsRow
	botsErr error

	// said is what was delivered; stored the message each key made.
	said       []delivery
	stored     map[string]db.Message
	deliver    func(n int, d *gateway.Delivered) error
	storedErr  error
	chat       *db.DeviceChatRow
	begins     *db.DeviceChatRow // the chat, once it was looked for and not there
	chatErr    error
	log        []stream.Envelope
	logErr     error
	onceRead   func() // done after the first read of the log, holding the lock
	logReads   int
	onRead     func(n int)   // done before each read of the log, holding the lock
	check      time.Duration // how often, at most, the device and the answer are asked about
	stops      []int         // what was said by each time a signed-out device's runs were stopped
	underWay   []db.ListRunsUnderWayRow
	wayAfter   []int64 // the event it was asked after, each time
	wayErr     error
	unasked    map[uuid.UUID]bool // whether nobody asked for each run; another is an error
	unaskedFor []uuid.UUID        // what was asked about, each time
	stopErr    error
	asked      []db.StillAnsweringParams
	with       uuid.UUID               // whom the person is talking with, if anyone
	had        map[uuid.UUID]uuid.UUID // the agent each message asked
	withErr    error
	answering  func(n int) bool
	approval   *db.DeviceApprovalRow
	maySelf    bool
	mayErr     error
	decided    []approvals.Answer
	decide     func(approvals.Answer) (db.Approval, error)
	runs       map[uuid.UUID]error // what cancelling each of their runs says
	cancelled  []uuid.UUID
	behind     []db.StopBehindParams
	channels   []db.ListDeviceChannelsRow
	channelErr error

	// looks are those that runs of this device wait for, and whether each has
	// its answer; lookSaid is all that was said to them.
	looks       map[db.LookAnsweredParams]bool
	lookSaid    []db.AnswerLookParams
	lookErr     error
	answeredErr error
}

type delivery struct {
	ch gateway.Channel
	m  gateway.Delivery
}

func newFake() *fake {
	key, hash := auth.NewDeviceSecret(auth.DeviceKey)
	email := "sam@acme.test"
	f := &fake{
		key: key, stored: map[string]db.Message{}, runs: map[uuid.UUID]error{},
		row: db.DeviceByKeyRow{
			Device: db.Device{
				ID: uuid.New(), TeamID: uuid.New(), ChannelID: uuid.New(), UserID: uuid.New(),
				Name: "Sam's Mac", Platform: "macos", KeyHash: hash,
			},
			TeamName: "Platform", Email: &email, Subject: "sub-1", PersonName: "Sam",
		},
	}
	f.outRow = f.row.Device
	f.bots = []db.ListDeviceBotsRow{f.bot("helper", ""), f.bot("coder", "Coder")}
	return f
}

func (f *fake) bot(agent, word string) db.ListDeviceBotsRow {
	id := uuid.New()
	b := db.ListDeviceBotsRow{AgentName: agent, Bot: db.Bot{ID: uuid.New(), ChannelID: f.row.Device.ChannelID, AgentID: &id, Name: agent}}
	if word != "" {
		b.Bot.TriggerWord = &word
	}
	return b
}

func (f *fake) DeviceByKey(ctx context.Context, hash []byte) (db.DeviceByKeyRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.keyReads++
	switch {
	case ctx.Err() != nil:
		return db.DeviceByKeyRow{}, ctx.Err()
	case f.keyErr != nil:
		return db.DeviceByKeyRow{}, f.keyErr
	case f.signedOut != nil || !bytes.Equal(hash, f.row.Device.KeyHash):
		return db.DeviceByKeyRow{}, pgx.ErrNoRows
	}
	return f.row, nil
}

func (f *fake) SignedOutDevice(_ context.Context, hash []byte) (db.SignedOutDeviceRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signedOut == nil || !bytes.Equal(hash, f.row.Device.KeyHash) {
		return db.SignedOutDeviceRow{}, pgx.ErrNoRows
	}
	return *f.signedOut, f.outErr
}

func (f *fake) SeeDevice(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.row.Device.ID {
		f.seen++
	}
	return f.seeErr
}

func (f *fake) ClaimDevice(_ context.Context, arg db.ClaimDeviceParams) (db.ClaimDeviceRow, error) {
	f.claims = append(f.claims, arg)
	return db.ClaimDeviceRow{ID: f.row.Device.ID, Name: f.row.Device.Name, TeamName: f.row.TeamName}, f.claimErr
}

func (f *fake) SignOutDevice(_ context.Context, arg db.MarkDeviceSignedOutParams) (db.Device, error) {
	f.outs = append(f.outs, arg)
	return f.outRow, f.outErr
}

func (f *fake) ListRunsUnderWay(_ context.Context, arg db.ListRunsUnderWayParams) ([]db.ListRunsUnderWayRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wayAfter = append(f.wayAfter, arg.After)
	if f.chat == nil || arg.SessionID != f.chat.ID {
		return nil, errors.New("another chat was asked about")
	}
	return f.underWay, f.wayErr
}

func (f *fake) RunUnasked(_ context.Context, run uuid.UUID) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unaskedFor = append(f.unaskedFor, run)
	is, known := f.unasked[run]
	if !known {
		return false, errDown
	}
	return is, nil
}

// StopSignedOutDevice notes how much was delivered by when it is asked.
func (f *fake) StopSignedOutDevice(_ context.Context, id uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if id == f.row.Device.ID {
		f.stops = append(f.stops, len(f.said))
	}
	return f.stopErr
}

func (f *fake) ListDeviceBots(_ context.Context, channels []uuid.UUID) ([]db.ListDeviceBotsRow, error) {
	var out []db.ListDeviceBotsRow
	for _, b := range f.bots {
		if slices.Contains(channels, b.Bot.ChannelID) {
			out = append(out, b)
		}
	}
	return out, f.botsErr
}

func (f *fake) DeviceChat(_ context.Context, arg db.DeviceChatParams) (db.DeviceChatRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.chatErr != nil {
		return db.DeviceChatRow{}, f.chatErr
	}
	if f.chat == nil || arg.UserID != f.row.Device.UserID || arg.ChannelID != f.row.Device.ChannelID {
		f.chat, f.begins = cmp.Or(f.chat, f.begins), nil
		return db.DeviceChatRow{}, pgx.ErrNoRows
	}
	return *f.chat, nil
}

func (f *fake) GetMessageByExternalID(_ context.Context, arg db.GetMessageByExternalIDParams) (db.Message, error) {
	if f.storedErr != nil {
		return db.Message{}, f.storedErr
	}
	m, ok := f.stored[arg.ExternalID]
	if !ok || arg.ChannelID != f.row.Device.ChannelID {
		return db.Message{}, pgx.ErrNoRows
	}
	return m, nil
}

func (f *fake) StillAnswering(_ context.Context, arg db.StillAnsweringParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, arg)
	return f.answering != nil && f.answering(len(f.asked)), nil
}

func (f *fake) DeviceTalksWith(_ context.Context, chat uuid.UUID) (uuid.UUID, error) {
	if f.withErr != nil {
		return uuid.Nil, f.withErr
	}
	if f.with == uuid.Nil || f.chat == nil || chat != f.chat.ID {
		return uuid.Nil, pgx.ErrNoRows
	}
	return f.with, nil
}

func (f *fake) DeviceMessageAsked(_ context.Context, message uuid.UUID) (uuid.UUID, error) {
	if agent, ok := f.had[message]; ok {
		return agent, f.withErr
	}
	return uuid.Nil, pgx.ErrNoRows
}

func (f *fake) DeviceApproval(_ context.Context, arg db.DeviceApprovalParams) (db.DeviceApprovalRow, error) {
	if f.approval == nil || arg.ID != f.approval.Approval.ID || arg.UserID != f.row.Device.UserID || arg.ChannelID != f.row.Device.ChannelID {
		return db.DeviceApprovalRow{}, pgx.ErrNoRows
	}
	return *f.approval, nil
}

func (f *fake) MemberMay(_ context.Context, arg db.MemberMayParams) (bool, error) {
	mine := arg.Action == "approval:self" && arg.UserID == f.row.Device.UserID && arg.TeamID == f.row.Device.TeamID
	return mine && f.maySelf, f.mayErr
}

func (f *fake) DeviceRun(_ context.Context, arg db.DeviceRunParams) (uuid.UUID, error) {
	if _, ok := f.runs[arg.RunID]; !ok || arg.UserID != f.row.Device.UserID || arg.ChannelID != f.row.Device.ChannelID {
		return uuid.Nil, pgx.ErrNoRows
	}
	return arg.RunID, nil
}

// AnswerLook takes what is said to a look that a run of this device waits for,
// until it has its answer.
func (f *fake) AnswerLook(_ context.Context, arg db.AnswerLookParams) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lookErr != nil {
		return uuid.Nil, f.lookErr
	}
	at := db.LookAnsweredParams{RunID: arg.RunID, Look: arg.Look, DeviceID: arg.DeviceID}
	if answered, waits := f.looks[at]; !waits || answered {
		return uuid.Nil, pgx.ErrNoRows
	}
	f.looks[at] = arg.State == db.LookAnswered
	f.lookSaid = append(f.lookSaid, arg)
	return uuid.New(), nil
}

func (f *fake) LookAnswered(_ context.Context, arg db.LookAnsweredParams) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.looks[arg], f.answeredErr
}

func (f *fake) RequestRunCancel(_ context.Context, id uuid.UUID) (db.Run, error) {
	f.cancelled = append(f.cancelled, id)
	return db.Run{ID: id}, f.runs[id]
}

// StopBehind has one piece behind each run, by the number 1.
func (f *fake) StopBehind(_ context.Context, arg db.StopBehindParams) (int32, error) {
	f.behind = append(f.behind, arg)
	if err := f.runs[arg.RunID]; err != nil || arg.N == 1 {
		return arg.N, err
	}
	return 0, pgx.ErrNoRows
}

// DeliverOne stores a message once for its key, as the inbox does, and says
// what the test wants became of it.
func (f *fake) DeliverOne(_ context.Context, ch gateway.Channel, m gateway.Delivery) (gateway.Delivered, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.said = append(f.said, delivery{ch, m})
	d := gateway.Delivered{Session: uuid.New()}
	if f.chat != nil {
		d.Session = f.chat.ID
	}
	if f.deliver != nil {
		if err := f.deliver(len(f.said), &d); err != nil {
			return gateway.Delivered{}, err
		}
	}
	if _, repeat := f.stored[m.ExternalID]; !repeat {
		seq := int64(41)
		f.stored[m.ExternalID] = db.Message{ID: uuid.New(), SessionID: d.Session, SessionSeq: &seq, Text: m.Text, Unasked: m.Unasked}
		d.Message = f.stored[m.ExternalID].ID
	}
	return d, nil
}

func (f *fake) Decide(_ context.Context, a approvals.Answer) (db.Approval, error) {
	f.decided = append(f.decided, a)
	return f.decide(a)
}

func (f *fake) ListDeviceChannels(_ context.Context, user uuid.UUID) ([]db.ListDeviceChannelsRow, error) {
	if user != f.row.Device.UserID {
		return nil, nil
	}
	return f.channels, f.channelErr
}

// logOf is the person's chat: what the test wrote in log, asked for as the
// real one is.
type logOf struct {
	f       *fake
	session uuid.UUID
}

func (l logOf) Since(_ context.Context, after int64, limit int) ([]stream.Envelope, error) {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	if l.f.chat != nil && l.session != l.f.chat.ID {
		return nil, errors.New("another chat was read")
	}
	l.f.logReads++
	if l.f.onRead != nil {
		l.f.onRead(l.f.logReads)
	}
	var out []stream.Envelope
	for _, e := range l.f.log {
		if e.Seq > after && len(out) < limit {
			out = append(out, e)
		}
	}
	if l.f.onceRead != nil {
		l.f.onceRead()
		l.f.onceRead = nil
	}
	return out, l.f.logErr
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// serve is the routes on a server of their own, read as an app reads them.
func (f *fake) serve(t *testing.T) *httptest.Server {
	t.Helper()
	h := newHandler(quiet(), f, f, f, func(s uuid.UUID) stream.Log { return logOf{f, s} }, f)
	h.answering, h.quiet, h.check = 5*time.Millisecond, 5*time.Millisecond, f.check
	mux := http.NewServeMux()
	h.routes().Register(mux, nil) // public: no guard is asked
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

type answer struct {
	status int
	header http.Header
	body   string
}

func call(t *testing.T, srv *httptest.Server, bearer, method, path, body string) answer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", bearer)
	}
	res, err := testhttp.IsolatedClient(t).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("%s %s: reading the answer: %v", method, path, err)
	}
	return answer{res.StatusCode, res.Header, string(b)}
}

func (f *fake) call(t *testing.T, method, path, body string) answer {
	t.Helper()
	return call(t, f.serve(t), "Bearer "+f.key, method, path, body)
}

// keyed is every route a key opens, with a body each takes.
var keyed = map[string]string{
	"GET /device":      "",
	"DELETE /device":   "",
	"POST /device/say": `{"key":"k","text":"hello"}`,
	"POST /device/approvals/6f1c1d2e-0000-4000-8000-000000000001": `{"approve":true}`,
	"POST /device/stop":     `{"run_id":"6f1c1d2e-0000-4000-8000-000000000001"}`,
	"POST /device/looks/l1": `{"run_id":"6f1c1d2e-0000-4000-8000-000000000001","done":["Pressed “Reply”"]}`,
	"GET /device/events":    "",
}

// did is whether anything was done for a caller, past asking who they are.
func (f *fake) did() bool {
	return len(f.outs)+len(f.said)+len(f.decided)+len(f.cancelled)+len(f.asked)+len(f.lookSaid)+f.seen > 0
}

// These routes are mounted outside the guard, so this check is all there is
// between a stranger and a person's chat. Every wrong key gets one answer:
// a second would tell which keys were ever real.
func TestTheRoutesOpenToADevicesKeyAndToNothingElse(t *testing.T) {
	t.Parallel()

	f := newFake()
	srv := f.serve(t)
	other, _ := auth.NewDeviceSecret(auth.DeviceKey)
	pass, _ := auth.NewDeviceSecret(auth.DevicePass)
	for name, c := range map[string]struct {
		bearer string
		asks   bool // whether the store is asked: only of a key's own form
	}{
		"nothing":                {"", false},
		"another scheme":         {"Basic " + f.key, false},
		"the key with no scheme": {f.key, false},
		"a person's token":       {"Bearer eyJhbGciOiJSUzI1NiJ9.e30.c2ln", false},
		"a pass":                 {"Bearer " + pass, false},
		"the key and more":       {"Bearer " + f.key + "x", false},
		"a key nobody has":       {"Bearer " + other, true},
	} {
		for route, body := range keyed {
			method, path, _ := strings.Cut(route, " ")
			before := f.keyReads
			got := call(t, srv, c.bearer, method, path, body)
			if got.status != 401 || got.body != "this device is not linked\n" || got.header.Get("WWW-Authenticate") == "" {
				t.Errorf("%s with %s: %d %q, want the one 401", route, name, got.status, got.body)
			}
			if asked := f.keyReads > before; asked != c.asks {
				t.Errorf("%s with %s: the store asked %v, want %v", route, name, asked, c.asks)
			}
		}
	}
	if f.did() {
		t.Error("something was done for a caller with no key")
	}
	if got := call(t, srv, "bearer "+f.key, "GET", "/device", ""); got.status != 200 {
		t.Errorf("the key, its scheme in another case: %d %s, want 200", got.status, got.body)
	}
}

// The person at a signed-out Mac needs to know it was not a fault: who to
// ask, and since when.
func TestASignedOutDeviceIsToldWhenAndByWhom(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 12, 24, 5, 0, 0, 0, time.UTC)
	for by, want := range map[string]string{
		"Priya": `{"signed_out_at":"2026-12-24T05:00:00Z","signed_out_by":"Priya"}`,
		"":      `{"signed_out_at":"2026-12-24T05:00:00Z"}`,
	} {
		f := newFake()
		f.signedOut = &db.SignedOutDeviceRow{SignedOutAt: at, SignedOutBy: by}
		for route, body := range keyed {
			method, path, _ := strings.Cut(route, " ")
			got := f.call(t, method, path, body)
			if got.status != 401 || strings.TrimSpace(got.body) != want || got.header.Get("Content-Type") != "application/json" {
				t.Errorf("%s: %d %s %s, want 401 %s", route, got.status, got.header.Get("Content-Type"), got.body, want)
			}
		}
		if f.did() {
			t.Error("something was done for a signed-out device")
		}
	}
}

// An app that is told 401 throws its key away. A database that is down must
// never sign everyone out.
func TestAKeyThatCannotBeReadIsNotOneThatIsRefused(t *testing.T) {
	t.Parallel()

	f := newFake()
	f.keyErr = errDown
	for route, body := range keyed {
		method, path, _ := strings.Cut(route, " ")
		if got := f.call(t, method, path, body); got.status != 500 || strings.Contains(got.body, errDown.Error()) {
			t.Errorf("%s: %d %q, want 500 and no detail", route, got.status, got.body)
		}
	}
	g := newFake()
	g.signedOut, g.outErr = &db.SignedOutDeviceRow{}, errDown
	if got := g.call(t, "GET", "/device", ""); got.status != 500 {
		t.Errorf("who signed it out cannot be read: %d, want 500", got.status)
	}
}

func TestADeviceIsMarkedAsSeenOnlyWhenItIsDue(t *testing.T) {
	t.Parallel()

	f := newFake()
	f.call(t, "GET", "/device", "")
	if f.seen != 0 {
		t.Error("a device seen in the last minute was marked again")
	}
	f.row.Stale, f.seeErr = true, errDown
	if got := f.call(t, "GET", "/device", ""); got.status != 200 || f.seen != 1 {
		t.Errorf("%d, marked %d times; want it marked once, and answered though that failed", got.status, f.seen)
	}
}

func TestAClaimGivesTheKeyOnceAndKeepsItsHash(t *testing.T) {
	t.Parallel()

	f := newFake()
	pass, passHash := auth.NewDeviceSecret(auth.DevicePass)
	verifier := strings.Repeat("v", 43)
	behind, _ := auth.ChallengeOf(verifier)
	got := call(t, f.serve(t), "", "POST", "/device/claim", `{"pass":"`+pass+`","verifier":"`+verifier+`","app_version":"0.1.0"}`)
	if got.status != 200 || got.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %q, Cache-Control %q", got.status, got.body, got.header.Get("Cache-Control"))
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(got.body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body) != 4 || body["id"] != f.row.Device.ID.String() || body["name"] != "Sam's Mac" || body["team"] != "Platform" {
		t.Errorf("claimed %v, want its id, name, team and key alone", body)
	}
	if len(f.claims) != 1 {
		t.Fatalf("%d claims, want one", len(f.claims))
	}
	hash, isKey := auth.HashDeviceSecret(auth.DeviceKey, body["key"])
	c := f.claims[0]
	if !isKey || !bytes.Equal(c.KeyHash, hash) || !bytes.Equal(c.PassHash, passHash) || !bytes.Equal(c.Challenge, behind) || c.AppVersion != "0.1.0" {
		t.Errorf("claimed with %+v, want the hashes of the key given, the pass and the secret", c)
	}
}

// Which part of a claim was wrong is nobody's to learn: it would say whether
// a pass found in a browser's history is still good.
func TestEveryRefusedClaimIsTheSame(t *testing.T) {
	t.Parallel()

	pass, _ := auth.NewDeviceSecret(auth.DevicePass)
	key, _ := auth.NewDeviceSecret(auth.DeviceKey)
	verifier := strings.Repeat("v", 43)
	var first string
	for name, c := range map[string]struct {
		body string
		asks int
	}{
		"a pass that is not good": {`{"pass":"` + pass + `","verifier":"` + verifier + `"}`, 1},
		"no pass":                 {`{"pass":"","verifier":"` + verifier + `"}`, 0},
		"a key as the pass":       {`{"pass":"` + key + `","verifier":"` + verifier + `"}`, 0},
		"no secret":               {`{"pass":"` + pass + `","verifier":""}`, 0},
		"a secret too short":      {`{"pass":"` + pass + `","verifier":"short"}`, 0},
	} {
		f := newFake()
		f.claimErr = pgx.ErrNoRows
		got := call(t, f.serve(t), "", "POST", "/device/claim", c.body)
		if first == "" {
			first = got.body
		}
		if got.status != 401 || got.body != first || len(f.claims) != c.asks {
			t.Errorf("%s: %d %q, %d claims; want 401 %q and %d", name, got.status, got.body, len(f.claims), first, c.asks)
		}
	}
	f := newFake()
	f.claimErr = errDown
	if got := call(t, f.serve(t), "", "POST", "/device/claim", `{"pass":"`+pass+`","verifier":"`+verifier+`"}`); got.status != 500 {
		t.Errorf("the database down: %d %q, want 500", got.status, got.body)
	}
	for name, body := range map[string]string{
		"not JSON":             `{`,
		"an unknown field":     `{"pass":"p","verifier":"v","team_id":"x"}`,
		"a version too long":   `{"pass":"p","verifier":"v","app_version":"` + strings.Repeat("é", 41) + `"}`,
		"a version with a NUL": `{"pass":"p","verifier":"v","app_version":"1\u0000"}`,
	} {
		f := newFake()
		if got := call(t, f.serve(t), "", "POST", "/device/claim", body); got.status != 400 || len(f.claims) != 0 {
			t.Errorf("%s: %d %q, %d claims; want 400 and none", name, got.status, got.body, len(f.claims))
		}
	}
}

func TestADeviceIsToldWhoseItIsAndWhomItMayCall(t *testing.T) {
	t.Parallel()

	f := newFake()
	got := f.call(t, "GET", "/device", "")
	want := `{"id":"` + f.row.Device.ID.String() + `","name":"Sam's Mac","person":"sam@acme.test",` +
		`"team":{"id":"` + f.row.Device.TeamID.String() + `","name":"Platform"},"bots":[` +
		`{"id":"` + f.bots[0].Bot.ID.String() + `","agent":"helper","word":null},` +
		`{"id":"` + f.bots[1].Bot.ID.String() + `","agent":"coder","word":"Coder"}]}`
	if got.status != 200 || strings.TrimSpace(got.body) != want {
		t.Errorf("%d\n got %s\nwant %s", got.status, got.body, want)
	}

	// Someone whose sign-in released no email is their subject, and a
	// channel with nobody on it yet is an empty list, never null.
	f.row.Email, f.bots = nil, nil
	if got := f.call(t, "GET", "/device", ""); !strings.Contains(got.body, `"person":"sub-1"`) || !strings.Contains(got.body, `"bots":[]`) {
		t.Errorf("%d %s, want them named by their subject, and no bots", got.status, got.body)
	}
	f.botsErr = errDown
	if got := f.call(t, "GET", "/device", ""); got.status != 500 {
		t.Errorf("who answers cannot be read: %d, want 500", got.status)
	}
}

func TestADeviceSignsItselfOutAsItsOwner(t *testing.T) {
	t.Parallel()

	f := newFake()
	if got := f.call(t, "DELETE", "/device", ""); got.status != 204 {
		t.Fatalf("%d %s, want 204", got.status, got.body)
	}
	d := f.row.Device
	if len(f.outs) != 1 || f.outs[0] != (db.MarkDeviceSignedOutParams{ID: d.ID, ChannelID: d.ChannelID, TeamID: d.TeamID, By: d.UserID}) {
		t.Errorf("signed out %+v, want itself, by its owner, and with no right to another's", f.outs)
	}
	for name, c := range map[string]struct {
		row  db.Device
		err  error
		want int
	}{
		"signed out meanwhile":      {db.Device{}, pgx.ErrNoRows, 204},
		"signed out, a run goes on": {d, fmt.Errorf("%w: %w", db.ErrStopPartWay, errDown), 204},
		"not signed out":            {db.Device{}, errDown, 500},
	} {
		f := newFake()
		f.outRow, f.outErr = c.row, c.err
		if got := f.call(t, "DELETE", "/device", ""); got.status != c.want {
			t.Errorf("%s: %d %s, want %d", name, got.status, got.body, c.want)
		}
	}
}

func TestADeviceStopsOnlyARunOfItsPersonsChat(t *testing.T) {
	t.Parallel()

	working, over, broken := uuid.New(), uuid.New(), uuid.New()
	for name, c := range map[string]struct {
		body      string
		want      int
		cancelled int
	}{
		"one thing behind it":  {`{"run_id":"` + working.String() + `","behind":1}`, 202, 0},
		"one that is no more":  {`{"run_id":"` + working.String() + `","behind":2}`, 409, 0},
		"one behind another's": {`{"run_id":"` + uuid.NewString() + `","behind":1}`, 404, 0},
		"a store that is down": {`{"run_id":"` + broken.String() + `","behind":1}`, 500, 0},
		"no number":            {`{"run_id":"` + working.String() + `","behind":"all"}`, 400, 0},
		"one at work":          {`{"run_id":"` + working.String() + `"}`, 202, 1},
		"one that is over":     {`{"run_id":"` + over.String() + `"}`, 409, 1},
		"one that will not":    {`{"run_id":"` + broken.String() + `"}`, 500, 1},
		"someone else's":       {`{"run_id":"` + uuid.NewString() + `"}`, 404, 0},
		"none":                 {`{}`, 404, 0},
		"an id that is none":   {`{"run_id":"soon"}`, 400, 0},
	} {
		f := newFake()
		f.runs = map[uuid.UUID]error{working: nil, over: pgx.ErrNoRows, broken: errDown}
		if got := f.call(t, "POST", "/device/stop", c.body); got.status != c.want || len(f.cancelled) != c.cancelled {
			t.Errorf("%s: %d %q, %d asked to stop; want %d and %d", name, got.status, got.body, len(f.cancelled), c.want, c.cancelled)
		}
	}
}

// The page that links a device lists where the caller may: a person signed
// in, not a device, so it is behind the guard with the rest.
func TestAPersonsAppChannelsAreListedWithWhomTheyMayCall(t *testing.T) {
	t.Parallel()

	f := newFake()
	list := func(u *auth.User) answer {
		t.Helper()
		mux := http.NewServeMux()
		NewChannels(quiet(), f).Register(mux, openGuard{})
		req := httptest.NewRequestWithContext(auth.WithUser(t.Context(), u), "GET", "/me/device-channels", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return answer{rec.Code, rec.Result().Header, rec.Body.String()}
	}
	me := &auth.User{ID: f.row.Device.UserID, Subject: "sam"}
	if got := list(me); got.status != 200 || strings.TrimSpace(got.body) != `{"items":[]}` {
		t.Errorf("no team has the app: %d %s, want an empty list", got.status, got.body)
	}

	here, there := f.row.Device.ChannelID, uuid.New()
	team := uuid.New()
	f.channels = []db.ListDeviceChannelsRow{
		{ID: here, Name: "Openarity app", TeamID: team, TeamName: "Platform", MayLink: true},
		{ID: there, Name: "App", TeamID: team, TeamName: "Sales"},
	}
	var page struct {
		Items []map[string]any `json:"items"`
	}
	got := list(me)
	if err := json.Unmarshal([]byte(got.body), &page); err != nil || len(page.Items) != 2 {
		t.Fatalf("%d %s: %v", got.status, got.body, err)
	}
	for i, want := range []struct {
		id   uuid.UUID
		may  bool
		bots int
		team string
	}{{here, true, 2, "Platform"}, {there, false, 0, "Sales"}} {
		c := page.Items[i]
		bots, isList := c["bots"].([]any)
		team, isObject := c["team"].(map[string]any)
		if len(c) != 5 || c["id"] != want.id.String() || c["may_link"] != want.may || !isList || len(bots) != want.bots ||
			!isObject || team["name"] != want.team {
			t.Errorf("channel %d = %v, want %+v and no other field", i, c, want)
		}
	}
	if got := list(&auth.User{ID: uuid.New()}); strings.TrimSpace(got.body) != `{"items":[]}` {
		t.Errorf("another person: %s, want none", got.body)
	}
	f.botsErr = errDown
	if got := list(me); got.status != 500 {
		t.Errorf("who answers cannot be read: %d, want 500", got.status)
	}
	f.botsErr, f.channelErr = nil, errDown
	if got := list(me); got.status != 500 {
		t.Errorf("the channels cannot be read: %d, want 500", got.status)
	}
}

// openGuard lets everyone through: the route is any signed-in person's, and
// cmd/brain's tests drive it behind the real one.
type openGuard struct{}

func (openGuard) Wrap(_ string, next http.HandlerFunc) (http.HandlerFunc, error) { return next, nil }
