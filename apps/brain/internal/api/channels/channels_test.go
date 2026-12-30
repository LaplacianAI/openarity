package channels

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/custom"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/secrets"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// --- fakes ---

type fakeStore struct {
	// foreign are agents the team does not have; every other is its own.
	foreign map[uuid.UUID]bool
	// missingScopes is what every bot's app lacks.
	missingScopes []string
	// updateErr fails UpdateChannelAndBot alone.
	updateErr error
	channels  []db.Channel
	lastUsed  map[uuid.UUID]time.Time
	recent    map[uuid.UUID]int64
	err       error
	deleteErr error

	// bots are the bots by channel id; created and createdBots are the
	// arguments of each channel made, the bot's nil when it was made with none.
	bots        map[uuid.UUID]*db.Bot
	created     []db.CreateChannelParams
	createdBots []*db.CreateBotParams
	deleted     []uuid.UUID
	// added and removed are the bots added and removed through the API.
	added   []db.CreateAddedBotParams
	removed []uuid.UUID
	// botErr is what the store says to a bot added or changed, as its own
	// tests decide; botSharers the other channels\' bots on its number.
	botErr     error
	botSharers []db.ListWhatsAppSharersRow
	// commitErr fails a bot's add or change after its After ran;
	// onCommitFail runs just before, as another change would commit then.
	commitErr    error
	onCommitFail func()
	// holds is how many times a channel was held for an undo.
	holds int
	// onHold runs as a bot's add or change holds its channel: another
	// change, or a caller hanging up, then.
	onHold func()
	// onDelete runs as a channel or a bot is deleted: a caller hanging up
	// then.
	onDelete func()
	// deleteCtx is, for each delete, its context's error as it began: nil
	// unless the caller had hung up.
	deleteCtx []error
	// botAccounts is the account each bot added or changed was given.
	botAccounts []string
	listArgs    []db.ListChannelsByTeamParams
	updates     []db.UpdateChannelParams

	senders senderState
	devices deviceState

	// The store is the test's kicker too: what approving asked to be sent now.
	kicked  []int64
	kickErr error
}

func (f *fakeStore) KickNotice(_ context.Context, id int64) error {
	f.kicked = append(f.kicked, id)
	return f.kickErr
}

// errAny stands in for any failure of ours. Which one never changes the
// answer: the caller is told to try again and the detail goes to the log.
var errAny = errors.New("connection reset by peer")

func (f *fakeStore) CreateChannelWithBot(_ context.Context, arg db.CreateChannelParams, bot *db.CreateBotParams) (db.Channel, *db.Bot, error) {
	f.created = append(f.created, arg)
	f.createdBots = append(f.createdBots, bot)
	if f.err != nil {
		return db.Channel{}, nil, f.err
	}
	row := db.Channel{
		ID: uuid.New(), TeamID: arg.TeamID, Provider: arg.Provider, Name: arg.Name, ReplyUrl: arg.ReplyUrl,
		NotifyStrangers: true, DefaultAgentID: arg.DefaultAgentID,
	}
	if arg.NotifyStrangers.Valid {
		row.NotifyStrangers = arg.NotifyStrangers.Bool
	}
	f.channels = append(f.channels, row)
	if bot == nil {
		return row, nil, nil
	}
	made := &db.Bot{ID: row.ID, TeamID: row.TeamID, ChannelID: row.ID, Name: row.Name, AnswersIn: "everywhere", AgentID: bot.AgentID}
	if bot.AnswersIn != nil {
		made.AnswersIn = *bot.AnswersIn
	}
	if bot.TriggerWord != nil && *bot.TriggerWord != "" { // NULLIF(..., '')
		made.TriggerWord = bot.TriggerWord
	}
	f.keep(made)
	return row, made, nil
}

// bot is the bot of a channel, as the fake holds it: one a test seeded, or
// else a plain one for a channel of a provider that has bots, and none for
// custom and the dashboard.
func (f *fakeStore) bot(channel uuid.UUID) *db.Bot {
	if b, ok := f.bots[channel]; ok {
		return b
	}
	for _, c := range f.channels {
		if c.ID == channel && db.HasBots(c.Provider) {
			b := &db.Bot{ID: c.ID, TeamID: c.TeamID, ChannelID: c.ID, Name: c.Name, AnswersIn: "everywhere"}
			f.keep(b)
			return b
		}
	}
	return nil
}

func (f *fakeStore) keep(b *db.Bot) {
	if f.bots == nil {
		f.bots = map[uuid.UUID]*db.Bot{}
	}
	f.bots[b.ID] = b
}

func (f *fakeStore) TeamHasAgent(_ context.Context, arg db.TeamHasAgentParams) (bool, error) {
	return !f.foreign[arg.ID], nil
}

func (f *fakeStore) GetBot(_ context.Context, id uuid.UUID) (db.Bot, error) {
	if f.err != nil {
		return db.Bot{}, f.err
	}
	if b := f.bot(id); b != nil {
		return *b, nil
	}
	return db.Bot{}, pgx.ErrNoRows
}

func (f *fakeStore) UpdateChannelAndBot(_ context.Context, arg db.UpdateChannelParams, bot db.UpdateBotParams) (db.Channel, *db.Bot, error) {
	if f.err != nil {
		return db.Channel{}, nil, f.err
	}
	if f.updateErr != nil {
		return db.Channel{}, nil, f.updateErr
	}
	f.updates = append(f.updates, arg)
	for i, c := range f.channels {
		if c.ID == arg.ID && c.TeamID == arg.TeamID {
			if arg.Name != nil {
				f.channels[i].Name = *arg.Name
			}
			if arg.SetReplyUrl {
				f.channels[i].ReplyUrl = arg.ReplyUrl
			}
			if arg.NotifyStrangers.Valid {
				f.channels[i].NotifyStrangers = arg.NotifyStrangers.Bool
			}
			if arg.ReplyMode != nil {
				f.channels[i].ReplyMode = *arg.ReplyMode
			}
			if arg.SetFastModel {
				f.channels[i].FastModel = arg.FastModel
			}
			if arg.DefaultAgentID != nil {
				f.channels[i].DefaultAgentID = arg.DefaultAgentID
			}
			b := f.bot(c.ID)
			if b == nil {
				return f.channels[i], nil, nil
			}
			if bot.AnswersIn != nil {
				b.AnswersIn = *bot.AnswersIn
			}
			if bot.AgentID != nil {
				b.AgentID = bot.AgentID
			}
			if bot.TriggerWord != nil {
				b.TriggerWord = bot.TriggerWord
				if *bot.TriggerWord == "" {
					b.TriggerWord = nil
				}
			}
			out := *b
			return f.channels[i], &out, nil
		}
	}
	return db.Channel{}, nil, pgx.ErrNoRows
}

func (f *fakeStore) GetChannel(_ context.Context, id uuid.UUID) (db.Channel, error) {
	if f.err != nil {
		return db.Channel{}, f.err
	}
	for _, c := range f.channels {
		if c.ID == id {
			return c, nil
		}
	}
	return db.Channel{}, pgx.ErrNoRows
}

func (f *fakeStore) ListChannelsByTeam(_ context.Context, arg db.ListChannelsByTeamParams) ([]db.ListChannelsByTeamRow, error) {
	f.listArgs = append(f.listArgs, arg)
	if f.err != nil {
		return nil, f.err
	}

	var out []db.ListChannelsByTeamRow
	for _, c := range f.channels {
		if c.TeamID != arg.TeamID {
			continue
		}
		row := db.ListChannelsByTeamRow{Channel: c, Sessions24h: f.recent[c.ID]}
		if b := f.bot(c.ID); b != nil {
			row.BotID, row.BotAgentID, row.BotAnswersIn, row.BotTriggerWord = &b.ID, b.AgentID, &b.AnswersIn, b.TriggerWord
		}
		if at, ok := f.lastUsed[c.ID]; ok {
			row.LastMessageAt = &at
		}
		// As the query: how many bots, and the first three's agents (here,
		// their names).
		for _, b := range f.botsOf(c.ID) {
			row.BotCount++
			if len(row.BotAgents) < 3 {
				row.BotAgents = append(row.BotAgents, b.Name)
			}
		}
		out = append(out, row)
	}
	if n := int(arg.PageSize); n < len(out) {
		out = out[:n]
	}
	return out, nil
}

func (f *fakeStore) DeleteChannel(ctx context.Context, id uuid.UUID) error {
	f.deleting(ctx)
	f.deleted = append(f.deleted, id)
	if f.deleteErr != nil {
		return f.deleteErr
	}
	kept := f.channels[:0]
	for _, c := range f.channels {
		if c.ID != id {
			kept = append(kept, c)
		}
	}
	f.channels = kept
	return nil
}

// fakeSecrets records what was written where, so a test can assert that a
// secret never reached Postgres and did reach the store under the derived
// path.
type fakeSecrets struct {
	put     map[string]map[string]string
	writes  int
	deleted []string
	putErr  error
	getErr  error
	delErr  error
	// onPut runs as a write is made: a caller hanging up then.
	onPut func()
	// hang makes a write wait until its context ends: a store that never
	// answers.
	hang bool
}

func newFakeSecrets() *fakeSecrets {
	return &fakeSecrets{put: map[string]map[string]string{}}
}

func (f *fakeSecrets) Put(_ context.Context, path, key, value string) error {
	if f.putErr != nil {
		return f.putErr
	}
	if f.put[path] == nil {
		f.put[path] = map[string]string{}
	}
	f.put[path][key] = value
	return nil
}

func (f *fakeSecrets) Get(_ context.Context, path, key string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.put[path][key]
	if !ok {
		return "", secrets.ErrNotFound
	}
	return v, nil
}

// PutAll replaces the path, as the real stores do.
func (f *fakeSecrets) PutAll(ctx context.Context, path string, values map[string]string) error {
	f.writes++
	if f.onPut != nil {
		f.onPut()
	}
	if f.hang {
		<-ctx.Done()
		return ctx.Err()
	}
	if f.putErr != nil {
		return f.putErr
	}
	f.put[path] = maps.Clone(values)
	return nil
}

func (f *fakeSecrets) Delete(_ context.Context, path string) error {
	f.deleted = append(f.deleted, path)
	return f.delErr
}

type fakeAuthz struct {
	super   bool
	allowed bool
	err     error
	asked   []authz.Action

	// holds, when set, answers Can from the caller's role as the shipped
	// rbac.json grants it, instead of allowed. The guard and the handler
	// share this fake, so both ask the same question of the same role.
	holds []string
	// failFrom, when set, makes err apply from that call on (1-based), so a
	// test can let the guard through and fail the handler's own question.
	failFrom int
}

func (f *fakeAuthz) IsSuperAdmin(*auth.User) bool { return f.super }

func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	f.asked = append(f.asked, a)
	err := f.err
	if f.failFrom > 0 && len(f.asked) < f.failFrom {
		err = nil
	}
	if f.holds != nil {
		return slices.Contains(f.holds, string(a)), err
	}
	return f.allowed, err
}

// No route in this package is any_team, so reaching the strictly weaker check
// is itself the failure.
func (f *fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	panic("a channels route used the strictly weaker CanInAnyTeam")
}

// channelRoutes is what rbac.json maps for this package. Building the real
// guard rather than an open one means a route whose scope changed fails here
// too, not only in internal/store.
func channelRoutes(t *testing.T) authz.Routes {
	t.Helper()

	rs := authz.NewRoutes()
	add := func(method, path, scope string, permission *string) {
		t.Helper()
		if err := rs.Add(method, path, scope, permission); err != nil {
			t.Fatalf("Add %s %s: %v", method, path, err)
		}
	}

	write := "channel:write"
	add("GET", "/teams/{id}/channels", "member", nil)
	add("POST", "/teams/{id}/channels", "team", &write)
	add("PATCH", "/teams/{id}/channels/{channelID}", "team", &write)
	add("DELETE", "/teams/{id}/channels/{channelID}", "team", &write)
	add("POST", "/teams/{id}/channels/{channelID}/pairing", "team", &write)
	add("GET", "/teams/{id}/channels/{channelID}/pairing", "team", &write)
	bots := "/teams/{id}/channels/{channelID}/bots"
	add("GET", bots, "member", nil)
	add("POST", bots, "team", &write)
	add("GET", bots+"/{botID}", "member", nil)
	add("PATCH", bots+"/{botID}", "team", &write)
	add("DELETE", bots+"/{botID}", "team", &write)
	talk := "run:write"
	devices := "/teams/{id}/channels/{channelID}/devices"
	add("POST", devices, "team", &talk)
	add("GET", devices, "member", nil)
	add("DELETE", devices+"/{deviceID}", "member", nil)

	read, approve := "channel:read", "sender:approve"
	senders := "/teams/{id}/channels/{channelID}/senders"
	add("GET", senders+"/pending", "team", &read)
	add("GET", senders, "team", &read)
	add("POST", senders, "team", &approve)
	add("DELETE", senders, "team", &approve)
	add("GET", "/teams/{id}/senders/pending", "team", &read)
	return rs
}

// offline is a setup client that fails the test if anything is sent.
func offline(t *testing.T) *http.Client {
	t.Helper()
	return &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		t.Errorf("a setup request went to %s", r.URL.Host)
		return nil, errAny
	})}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// publicOnly is the brain with no private networks named.
func publicOnly(a netip.Addr) bool { return !a.IsPrivate() && !a.IsLoopback() && !a.IsUnspecified() }

func registry(t *testing.T) gateway.Registry {
	t.Helper()

	reg, err := gateway.NewRegistry(custom.New())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return reg
}

func call(
	t *testing.T, s Store, sec Secrets, a *fakeAuthz, u *auth.User, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()
	return callWith(t, registry(t), "", s, sec, a, u, method, path, body)
}

// callWith is call with the providers and the public webhook address chosen.
func callWith(
	t *testing.T, p Providers, hookBase string,
	s Store, sec Secrets, a *fakeAuthz, u *auth.User, method, path, body string,
) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	k, _ := s.(Kicker)
	New(discardLogger(), s, a, sec, p, hookBase, publicOnly, offline(t), k, pairingOf(s), nil).
		Register(mux, api.NewGuard(channelRoutes(t), a, liveTeams{}, discardLogger()))

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequestWithContext(t.Context(), method, path, reader)
	if u != nil {
		req = req.WithContext(auth.WithUser(req.Context(), u))
	}

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func memberOf(teamID uuid.UUID, role string) *auth.User {
	return &auth.User{
		ID:      uuid.New(),
		Issuer:  "dev",
		Subject: "someone",
		Teams:   []auth.Membership{{TeamID: teamID, Name: "platform", Role: role}},
	}
}

func outsider() *auth.User {
	return &auth.User{ID: uuid.New(), Issuer: "dev", Subject: "outsider"}
}

func channelsPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[channel] {
	t.Helper()

	var got api.Page[channel]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of channels: %v (%s)", err, rec.Body)
	}
	return got
}

func decodeCreated(t *testing.T, rec *httptest.ResponseRecorder) created {
	t.Helper()

	var got created
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a created channel: %v (%s)", err, rec.Body)
	}
	return got
}

// --- authorisation ---

// Connecting a channel is an admin act: channel:write is granted to admin and
// not to member in rbac.json. The handler contains no check at all — the guard
// runs before it, so this is really a test that the mapping is wired.
func TestCreateNeedsChannelWrite(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	for name, tc := range map[string]struct {
		allowed bool
		want    int
	}{
		"granted": {allowed: true, want: http.StatusCreated},
		"refused": {allowed: false, want: http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := &fakeAuthz{allowed: tc.allowed}
			rec := call(t, &fakeStore{}, newFakeSecrets(), a,
				memberOf(teamID, "admin"), http.MethodPost,
				"/teams/"+teamID.String()+"/channels",
				`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)

			if rec.Code != tc.want {
				t.Errorf("POST = %d, want %d (%s)", rec.Code, tc.want, rec.Body)
			}
			if len(a.asked) != 1 || a.asked[0] != authz.Action("channel:write") {
				t.Errorf("the guard asked for %v, want channel:write", a.asked)
			}
		})
	}
}

// Listing is `member`: belonging is the whole check, so a non-member gets 404
// rather than 403. A 403 would confirm the team id is real.
func TestListIsVisibleToAnyMemberAndHiddenFromOutsiders(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{channels: []db.Channel{
		{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "support"},
	}}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{}, memberOf(teamID, "member"),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")
	if rec.Code != http.StatusOK {
		t.Errorf("GET as member = %d, want 200 (%s)", rec.Code, rec.Body)
	}

	rec = call(t, s, newFakeSecrets(), &fakeAuthz{}, outsider(),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")
	if rec.Code != http.StatusNotFound {
		t.Errorf("GET as an outsider = %d, want 404", rec.Code)
	}
}

func TestListReturnsAPageEnvelope(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{channels: []db.Channel{
		{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "support"},
	}}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{}, memberOf(teamID, "member"),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

	page := channelsPage(t, rec)
	if len(page.Items) != 1 || page.Items[0].Name != "support" {
		t.Errorf("items = %+v, want the one channel", page.Items)
	}
	if !strings.Contains(rec.Body.String(), `"items"`) {
		t.Errorf("body %s is not a page envelope", rec.Body)
	}
}

func TestListAsksOnlyForTheTeamInThePath(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{}

	call(t, s, newFakeSecrets(), &fakeAuthz{}, memberOf(teamID, "member"),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

	if len(s.listArgs) != 1 {
		t.Fatalf("the store was asked %d times, want once", len(s.listArgs))
	}
	if s.listArgs[0].TeamID != teamID {
		t.Errorf("listed team %s, want %s", s.listArgs[0].TeamID, teamID)
	}
}

// A row says when the channel was last used and how many of its sessions
// moved in the last day; a channel never used says null, and is still sent.
func TestAListedChannelSaysWhenItWasLastUsed(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	used, quiet := uuid.New(), uuid.New()
	at := time.Date(2026, 11, 5, 9, 30, 0, 0, time.UTC)
	s := &fakeStore{
		channels: []db.Channel{
			{ID: used, TeamID: teamID, Provider: "custom", Name: "support"},
			{ID: quiet, TeamID: teamID, Provider: "custom", Name: "quiet"},
		},
		lastUsed: map[uuid.UUID]time.Time{used: at},
		recent:   map[uuid.UUID]int64{used: 3},
	}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{}, memberOf(teamID, "member"),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Items) != 2 {
		t.Fatalf("page: %v (%s)", err, rec.Body)
	}
	if got := page.Items[0]; got["last_message_at"] != "2026-11-05T09:30:00Z" || got["sessions_24h"] != 3.0 {
		t.Errorf("support = %v, want last used 09:30 and 3 sessions", got)
	}
	got, ok := page.Items[1]["last_message_at"]
	if !ok || got != nil || page.Items[1]["sessions_24h"] != 0.0 {
		t.Errorf("quiet = %v, want last_message_at null and present, and 0 sessions", page.Items[1])
	}
}

// The store counts what the caller may open: their own direct sessions, and
// everyone's only with session:read_all. The handler says which.
func TestTheListCountsByTheCallersOwnView(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		a         *fakeAuthz
		moderator bool
	}{
		"a member":                   {&fakeAuthz{allowed: false}, false},
		"someone with read_all":      {&fakeAuthz{holds: []string{"session:read_all"}}, true},
		"a check that fails, closed": {&fakeAuthz{allowed: true, err: errAny}, false},
	} {
		teamID := uuid.New()
		u := memberOf(teamID, "member")
		s := &fakeStore{}
		rec := call(t, s, newFakeSecrets(), tc.a, u, http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

		if rec.Code != http.StatusOK || len(s.listArgs) != 1 {
			t.Fatalf("%s: %d, asked %d times", name, rec.Code, len(s.listArgs))
		}
		if got := s.listArgs[0]; got.Moderator != tc.moderator || got.Viewer != u.ID {
			t.Errorf("%s: asked as moderator %v, viewer %s; want %v and the caller", name, got.Moderator, got.Viewer, tc.moderator)
		}
		if !slices.Contains(tc.a.asked, "session:read_all") {
			t.Errorf("%s: asked %v, never session:read_all", name, tc.a.asked)
		}
	}
}

// --- creating ---

// A provider no adapter answers to would accept a channel whose webhooks can
// never be verified — and the failure would be a 404 on every request with
// nothing in the logs pointing at the row.
func TestCreateRejectsAnUnknownProvider(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodPost,
		"/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"nosuch","name":"support"}`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("unknown provider = %d, want 400", rec.Code)
	}
	if len(s.created) != 0 {
		t.Errorf("a row was written for an unknown provider: %+v", s.created)
	}
}

// The registry is matched byte for byte, so a capitalised provider is an
// unknown one rather than a tolerated one.
func TestCreateRejectsAProviderWithTheWrongCase(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := call(t, &fakeStore{}, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodPost,
		"/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"Custom","name":"support"}`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf(`provider "Custom" = %d, want 400`, rec.Code)
	}
}

func TestCreateRejectsAnEmptyOrOversizedName(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	for name, body := range map[string]string{
		"empty":      `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":""}`,
		"whitespace": `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"   "}`,
		"too long":   `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"` + strings.Repeat("a", names.Max+1) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := call(t, &fakeStore{}, newFakeSecrets(), &fakeAuthz{allowed: true},
				memberOf(teamID, "admin"), http.MethodPost,
				"/teams/"+teamID.String()+"/channels", body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("a %s name = %d, want 400", name, rec.Code)
			}
		})
	}
}

// Omitting the secret is the custom case: the scheme is ours, so there is
// nothing to match and no reason for a human to choose the bytes.
func TestCreateGeneratesASecretAndReturnsItOnce(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{}
	sec := newFakeSecrets()

	rec := call(t, s, sec, &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d, want 201 (%s)", rec.Code, rec.Body)
	}

	got := decodeCreated(t, rec)
	if got.SigningSecret == "" {
		t.Fatal("no secret was returned, so nobody can ever sign a request to this channel")
	}
	if !strings.HasPrefix(got.SigningSecret, secretPrefix) {
		t.Errorf("secret %q has no %q prefix", got.SigningSecret, secretPrefix)
	}

	path := secrets.Path(teamID, secrets.KindChannel, got.ID)
	if stored := sec.put[path][gateway.KeySigning]; stored != got.SigningSecret {
		t.Errorf("stored %q at %s, want the secret that was returned", stored, path)
	}
}

// Two channels must not share a secret, which they would if the generator
// were seeded once or returned a constant.
func TestEveryGeneratedSecretIsDifferent(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	seen := map[string]bool{}

	for range 20 {
		rec := call(t, &fakeStore{}, newFakeSecrets(), &fakeAuthz{allowed: true},
			memberOf(teamID, "admin"), http.MethodPost,
			"/teams/"+teamID.String()+"/channels",
			`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)

		secret := decodeCreated(t, rec).SigningSecret
		if seen[secret] {
			t.Fatalf("the same secret was generated twice: %q", secret)
		}
		seen[secret] = true
	}
}

// A supplied secret is the provider's own — Slack's Signing Secret. The caller
// already has it, so echoing it back only widens where it has been.
func TestASuppliedSecretIsStoredAndNeverReturned(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	sec := newFakeSecrets()

	rec := call(t, &fakeStore{}, sec, &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodPost,
		"/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support","signing_secret":"theirs"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "theirs") {
		t.Errorf("the response repeated the supplied secret: %s", rec.Body)
	}

	got := decodeCreated(t, rec)
	path := secrets.Path(teamID, secrets.KindChannel, got.ID)
	if stored := sec.put[path][gateway.KeySigning]; stored != "theirs" {
		t.Errorf("stored %q, want the supplied secret", stored)
	}
}

// hmac.Equal("", "") is true, so a blank secret is a channel that an adapter
// forgetting to check would accept anything for. Refuse it while it is a 400.
func TestABlankSuppliedSecretIsRefused(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodPost,
		"/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support","signing_secret":"   "}`)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("a blank signing_secret = %d, want 400", rec.Code)
	}
	if len(s.created) != 0 {
		t.Errorf("a row was written with a blank secret: %+v", s.created)
	}
}

// A row whose secret is missing refuses every webhook with no explanation and
// nothing to point at. Rolling the row back turns that into a 503 the caller
// can act on.
func TestAChannelIsRolledBackWhenItsSecretCannotBeStored(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{}
	sec := newFakeSecrets()
	sec.putErr = errors.New("openbao is down")

	rec := call(t, s, sec, &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("POST with a failing secret store = %d, want 503", rec.Code)
	}
	if len(s.deleted) != 1 {
		t.Fatalf("the row was not rolled back: deleted %v", s.deleted)
	}
	if len(s.channels) != 0 {
		t.Errorf("a channel survived with no secret: %+v", s.channels)
	}
}

func TestADuplicateNameIsAConflict(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{err: &pgconn.PgError{Code: codeUniqueViolation}}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodPost,
		"/teams/"+teamID.String()+"/channels",
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)

	if rec.Code != http.StatusConflict {
		t.Errorf("a duplicate name = %d, want 409 (%s)", rec.Code, rec.Body)
	}
}

// --- deleting ---

func TestDeleteRemovesTheChannelAndLeavesItsSecretToTheReaper(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "support"}
	s := &fakeStore{channels: []db.Channel{ch}}
	sec := newFakeSecrets()

	rec := call(t, s, sec, &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodDelete, "/teams/"+teamID.String()+"/channels/"+ch.ID.String(), "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204 (%s)", rec.Code, rec.Body)
	}
	if len(s.deleted) != 1 || s.deleted[0] != ch.ID {
		t.Errorf("deleted %v, want %s", s.deleted, ch.ID)
	}

	// The handler no longer touches the secret store. A trigger records the
	// path in the same transaction as the row and `brain reap` destroys it,
	// which is the only version that survives a failure — this used to be a
	// best-effort delete with a log line where the error went, and a team
	// cascade never reached it at all.
	if len(sec.deleted) != 0 {
		t.Errorf("the handler deleted %v; that is the reaper's, and doing it "+
			"here cannot be made atomic with the row", sec.deleted)
	}
}

// The guard authorised the caller for the team in the path. It knows nothing
// about the channel id, so without this check an admin of any team could
// delete any channel by naming their own team in the URL.
func TestDeleteRefusesAChannelBelongingToAnotherTeam(t *testing.T) {
	t.Parallel()

	mine := uuid.New()
	theirs := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: theirs, Provider: "custom", Name: "billing"}
	s := &fakeStore{channels: []db.Channel{ch}}
	sec := newFakeSecrets()

	rec := call(t, s, sec, &fakeAuthz{allowed: true}, memberOf(mine, "admin"),
		http.MethodDelete, "/teams/"+mine.String()+"/channels/"+ch.ID.String(), "")

	// 404 and not 403: a 403 would confirm the id is real, which is how
	// someone walks the uuid space for channels in other teams.
	if rec.Code != http.StatusNotFound {
		t.Errorf("deleting another team's channel = %d, want 404", rec.Code)
	}
	if len(s.deleted) != 0 {
		t.Errorf("another team's channel was deleted: %v", s.deleted)
	}
	if len(sec.deleted) != 0 {
		t.Errorf("another team's secret was deleted: %v", sec.deleted)
	}
}

func TestDeletingAChannelThatIsNotThereIsNotFound(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := call(t, &fakeStore{}, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodDelete,
		"/teams/"+teamID.String()+"/channels/"+uuid.New().String(), "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("DELETE of an unknown channel = %d, want 404", rec.Code)
	}
}

func TestDeleteRejectsAChannelIDThatIsNotAUUID(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := call(t, &fakeStore{}, newFakeSecrets(), &fakeAuthz{allowed: true},
		memberOf(teamID, "admin"), http.MethodDelete,
		"/teams/"+teamID.String()+"/channels/not-a-uuid", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("a malformed channel id = %d, want 400", rec.Code)
	}
}

// The row goes first, so a failure to delete the secret leaves something inert
// — the path carries the channel's uuid and uuids are not reused — rather than
// a channel that refuses every webhook.
func TestTheChannelIsGoneEvenIfItsSecretCannotBeDeleted(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "support"}
	s := &fakeStore{channels: []db.Channel{ch}}
	sec := newFakeSecrets()
	sec.delErr = errors.New("openbao is down")

	rec := call(t, s, sec, &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodDelete, "/teams/"+teamID.String()+"/channels/"+ch.ID.String(), "")

	if rec.Code != http.StatusNoContent {
		t.Errorf("DELETE = %d, want 204 — the channel is gone either way", rec.Code)
	}
	if len(s.channels) != 0 {
		t.Errorf("the row survived: %+v", s.channels)
	}
}

// A prefix is a routing key for every secret scanner there is: a match is
// reported to whoever owns the prefix. Borrowing another vendor's means our
// leaks are reported to a company that cannot revoke them, and closed as a
// false positive by someone who is right to close it. GitHub flagged our
// own example as a Stripe credential once, which is how this was found.
func TestTheSecretPrefixIsOursAndNobodyElses(t *testing.T) {
	t.Parallel()

	// Prefixes that belong to somebody else. The match is a substring one, so
	// oa_whsec_ would be reported as Stripe's just as readily as whsec_.
	for _, taken := range []string{
		"whsec_",  // Stripe
		"ghp_",    // GitHub
		"sk_live", // Stripe
		"xoxb-",   // Slack
		"AKIA",    // AWS
	} {
		if strings.Contains(secretPrefix, taken) {
			t.Errorf("secretPrefix %q contains %q, which is not ours", secretPrefix, taken)
		}
	}

	// And it has to be there at all: an unprefixed secret cannot be recognised
	// by a scanner, by a log filter, or by whoever pasted it somewhere.
	if secretPrefix == "" {
		t.Error("secretPrefix is empty, so a leaked secret looks like any other string")
	}
}

// --- the secret never leaks ---

// The one rule this package exists to keep. Every response body, on every
// path, is checked for the supplied secret.
func TestNoResponseEverRepeatsAStoredSecret(t *testing.T) {
	t.Parallel()

	const secret = "supplied-nobody-should-see-this"

	teamID := uuid.New()
	s := &fakeStore{}
	sec := newFakeSecrets()
	a := &fakeAuthz{allowed: true}
	u := memberOf(teamID, "admin")
	base := "/teams/" + teamID.String() + "/channels"

	rec := call(t, s, sec, a, u, http.MethodPost, base,
		`{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support","signing_secret":"`+secret+`"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d, want 201 (%s)", rec.Code, rec.Body)
	}
	id := decodeCreated(t, rec).ID

	for what, rec := range map[string]*httptest.ResponseRecorder{
		"create": rec,
		"list":   call(t, s, sec, a, u, http.MethodGet, base, ""),
		"delete": call(t, s, sec, a, u, http.MethodDelete, base+"/"+id.String(), ""),
	} {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("the %s response contains the signing secret: %s", what, rec.Body)
		}
	}
}

// A provider whose webhooks arrive under a suffix, with a second route after
// the first: the URL handed out is the first route's.
type suffixed struct{ gateway.Provider }

func (suffixed) Routes() []gateway.Route {
	return []gateway.Route{
		{Method: http.MethodPost, Suffix: "/events"},
		{Method: http.MethodPost, Suffix: "/interactions"},
	}
}

type providers map[string]gateway.Provider

func (p providers) Get(name string) (gateway.Provider, bool) {
	v, ok := p[name]
	return v, ok
}

func (p providers) Replier(name string) (gateway.Replier, bool) {
	rp, ok := p[name].(gateway.Replier)
	return rp, ok
}

func (p providers) Setup(name string) (gateway.Setup, bool) {
	s, ok := p[name].(gateway.Setup)
	return s, ok
}

func (p providers) Connector(name string) (gateway.Connector, bool) {
	c, ok := p[name].(gateway.Connector)
	return c, ok
}

func (p providers) Notifier(name string) (gateway.Notifier, bool) {
	n, ok := p[name].(gateway.Notifier)
	return n, ok
}

func (p providers) RepliesWithEvents(name string) bool {
	_, ok := p[name].(gateway.EventReplier)
	return ok
}

func (p providers) TakesReplyURL(name string) bool {
	_, ok := p[name].(gateway.URLReplier)
	return ok
}

func (p providers) HoldsConnection(name string) bool {
	_, ok := p[name].(gateway.Socket)
	return ok
}

func (p providers) CalledByWord(name string) bool {
	_, ok := p[name].(gateway.Worded)
	return ok
}

func (p providers) ReadLive(name string) bool {
	_, ok := p[name].(gateway.Live)
	return ok
}

func (p providers) IssuesSigningSecret(name string) bool {
	_, ok := p[name].(gateway.SecretIssuer)
	return ok
}

// pairingOf is the store's pairing when it keeps one, and a store with no
// accounts otherwise, so a test that never pairs needs nothing for it.
func pairingOf(s any) PairingStore {
	if p, ok := s.(PairingStore); ok {
		return p
	}
	up, _ := s.(interface {
		UpdateChannelAndBot(context.Context, db.UpdateChannelParams, db.UpdateBotParams) (db.Channel, *db.Bot, error)
	})
	return noPairing{store: up}
}

// noPairing keeps no accounts: no channel shares a number, and a word change
// is the plain update.
type noPairing struct {
	store interface {
		UpdateChannelAndBot(context.Context, db.UpdateChannelParams, db.UpdateBotParams) (db.Channel, *db.Bot, error)
	}
}

func (noPairing) ListWhatsAppSharers(context.Context, uuid.UUID) ([]db.ListWhatsAppSharersRow, error) {
	return nil, nil
}

func (n noPairing) UpdateChannelOnItsNumber(ctx context.Context, arg db.UpdateChannelParams,
	bot db.UpdateBotParams, check store.WordCheck,
) (db.Channel, *db.Bot, error) {
	if check != nil {
		if err := check(nil, nil); err != nil {
			return db.Channel{}, nil, err
		}
	}
	return n.store.UpdateChannelAndBot(ctx, arg, bot)
}

func (noPairing) RequestWhatsAppPairing(context.Context, db.RequestWhatsAppPairingParams) error {
	return errors.New("this test keeps no accounts")
}

func (noPairing) GetWhatsAppAccount(context.Context, db.GetWhatsAppAccountParams) (db.GetWhatsAppAccountRow, error) {
	return db.GetWhatsAppAccountRow{}, pgx.ErrNoRows
}

func TestAChannelCarriesTheURLItsProviderPostsTo(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	plain, behind, gone := uuid.New(), uuid.New(), uuid.New()
	s := &fakeStore{channels: []db.Channel{
		{ID: plain, TeamID: teamID, Provider: "custom", Name: "support"},
		{ID: behind, TeamID: teamID, Provider: "chat", Name: "chat"},
		{ID: gone, TeamID: teamID, Provider: "retired", Name: "old"},
	}}
	p := providers{"custom": custom.New(), "chat": suffixed{custom.New()}}

	// A trailing slash and a path: the slash must not double, the path must stay.
	rec := callWith(t, p, "https://example.com/openarity/", s, newFakeSecrets(), &fakeAuthz{},
		memberOf(teamID, "member"), http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

	want := map[uuid.UUID]string{
		plain:  "https://example.com/openarity/hooks/custom/" + plain.String(),
		behind: "https://example.com/openarity/hooks/chat/" + behind.String() + "/events",
		gone:   "",
	}
	for _, c := range channelsPage(t, rec).Items {
		if c.HookURL != want[c.ID] {
			t.Errorf("%s hook_url = %q, want %q", c.Name, c.HookURL, want[c.ID])
		}
	}
}

func TestACreatedChannelCarriesItsURL(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := callWith(t, registry(t), "https://hooks.example.com", &fakeStore{}, newFakeSecrets(),
		&fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels", `{"agent_id":"6f1c2c2e-1111-4a5b-9c3d-0123456789ab","provider":"custom","name":"support"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d, want 201 (%s)", rec.Code, rec.Body)
	}

	got := decodeCreated(t, rec)
	if want := "https://hooks.example.com/hooks/custom/" + got.ID.String(); got.HookURL != want {
		t.Errorf("hook_url = %q, want %q", got.HookURL, want)
	}
}

// With no public address the key is absent, not empty: a client tells the
// two cases apart by whether it is there.
func TestNoPublicAddressMeansNoHookURLAtAll(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{channels: []db.Channel{
		{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "support"},
	}}
	rec := call(t, s, newFakeSecrets(), &fakeAuthz{}, memberOf(teamID, "member"),
		http.MethodGet, "/teams/"+teamID.String()+"/channels", "")

	if strings.Contains(rec.Body.String(), "hook_url") {
		t.Errorf("body %s names a hook_url with no public address configured", rec.Body)
	}
}

// liveTeams answers that no team is deleted. The guard's read-only rule for a
// deleted team is tested once, in internal/api; here it must not get in the way.
type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }

// The dashboard channel is every team's: its conversations are the ones
// people hold there, and nothing would make another.
func TestTheDashboardChannelCannotBeDeleted(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "dashboard", Name: "Dashboard"}
	s := &fakeStore{channels: []db.Channel{ch}}

	rec := call(t, s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodDelete, "/teams/"+teamID.String()+"/channels/"+ch.ID.String(), "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE = %d, want 409 (%s)", rec.Code, rec.Body)
	}
	if len(s.deleted) != 0 {
		t.Errorf("deleted %v", s.deleted)
	}
}
