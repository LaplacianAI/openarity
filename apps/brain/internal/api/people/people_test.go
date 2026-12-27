package people

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// fakeAuthz holds channel:read in the team when reads is set.
type fakeAuthz struct{ reads bool }

func (*fakeAuthz) IsSuperAdmin(*auth.User) bool { return false }

func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	return f.reads && a == api.ReadChannels, nil
}

func (*fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	return false, nil
}

type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }

// fakeStore orders, filters and pages as the SQL does, so a handler that
// sent the wrong filter or cursor would read the wrong people.
type fakeStore struct {
	people   []db.ListTeamPeopleRow
	accounts []db.ListPeopleAccountsRow
	channels []db.Channel
	err      error

	asked        []db.ListTeamPeopleParams
	accountsRead [][]uuid.UUID
	learned      []db.KnownOfTeamPeopleParams
}

func (f *fakeStore) ListTeamPeople(_ context.Context, arg db.ListTeamPeopleParams) ([]db.ListTeamPeopleRow, error) {
	f.asked = append(f.asked, arg)
	if f.err != nil {
		return nil, f.err
	}
	rows := slices.Clone(f.people)
	slices.SortFunc(rows, func(a, b db.ListTeamPeopleRow) int {
		if c := strings.Compare(a.SortName, b.SortName); c != 0 {
			return c
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	rows = slices.DeleteFunc(rows, func(r db.ListTeamPeopleRow) bool {
		after := strings.Compare(r.SortName, arg.AfterName)
		if after == 0 {
			after = strings.Compare(r.ID.String(), arg.AfterID.String())
		}
		return (arg.UseCursor && after <= 0) ||
			(arg.ChannelUsers.Valid && r.ChannelUser != arg.ChannelUsers.Bool) ||
			!strings.Contains(r.SortName, strings.ToLower(arg.Q))
	})
	if int(arg.PageSize) < len(rows) {
		rows = rows[:arg.PageSize]
	}
	return rows, nil
}

func (f *fakeStore) KnownOfTeamPeople(_ context.Context, arg db.KnownOfTeamPeopleParams) ([]db.KnownOfTeamPeopleRow, error) {
	f.learned = append(f.learned, arg)
	return nil, nil
}

func (*fakeStore) ListChatPeople(context.Context, db.ListChatPeopleParams) ([]db.ListChatPeopleRow, error) {
	return nil, nil
}

func (f *fakeStore) ListPeopleAccounts(_ context.Context, arg db.ListPeopleAccountsParams) ([]db.ListPeopleAccountsRow, error) {
	f.accountsRead = append(f.accountsRead, arg.UserIds)
	var out []db.ListPeopleAccountsRow
	for _, a := range f.accounts {
		if slices.Contains(arg.UserIds, a.UserID) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeStore) GetChannel(_ context.Context, id uuid.UUID) (db.Channel, error) {
	for _, c := range f.channels {
		if c.ID == id {
			return c, nil
		}
	}
	return db.Channel{}, pgx.ErrNoRows
}

func get(t *testing.T, s *fakeStore, team uuid.UUID, query string) *httptest.ResponseRecorder {
	t.Helper()
	return getAs(t, s, &fakeAuthz{reads: true}, team, query)
}

// theRoutes is the package's routes, each with its permission in rbac.json.
func theRoutes(t *testing.T) authz.Routes {
	t.Helper()
	routes := authz.NewRoutes()
	for path, action := range map[string]authz.Action{
		"/teams/{id}/people":       api.ReadChannels,
		"/teams/{id}/chats/people": api.ReadEveryConversation,
	} {
		needs := string(action)
		if err := routes.Add(http.MethodGet, path, "team", &needs); err != nil {
			t.Fatal(err)
		}
	}
	return routes
}

// getAs is get by a caller holding what a grants, through the guard with the
// route's own scope and permission.
func getAs(t *testing.T, s *fakeStore, a *fakeAuthz, team uuid.UUID, query string) *httptest.ResponseRecorder {
	t.Helper()
	routes := theRoutes(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	New(logger, s, a).Register(mux, api.NewGuard(routes, a, liveTeams{}, logger))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/teams/"+team.String()+"/people?"+query, nil)
	u := &auth.User{
		ID: uuid.New(), Issuer: "dev", Subject: "admin",
		Teams: []auth.Membership{{TeamID: team, Name: "acme", Role: "admin"}},
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req.WithContext(auth.WithUser(req.Context(), u)))
	return rec
}

type page struct {
	Items []struct {
		UserID      uuid.UUID  `json:"user_id"`
		Name        string     `json:"name"`
		Email       *string    `json:"email"`
		Subject     *string    `json:"subject"`
		Role        *string    `json:"role"`
		ChannelUser bool       `json:"channel_user"`
		Accounts    []account  `json:"accounts"`
		LastSpokeAt *time.Time `json:"last_spoke_at"`
	} `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) page {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
	}
	if raw := rec.Body.String(); !strings.Contains(raw, `"accounts":[]`) && strings.Contains(raw, `"accounts":null`) {
		t.Errorf("a person with no account is null, want []: %s", raw)
	}
	var p page
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return p
}

func ptr[T any](v T) *T { return &v }

type fixture struct {
	team, slack, whatsapp, priya, ravi, zed uuid.UUID
	spoke                                   time.Time
	store                                   *fakeStore
}

func newFixture() fixture {
	f := fixture{
		team: uuid.New(), slack: uuid.New(), whatsapp: uuid.New(), priya: uuid.New(), ravi: uuid.New(), zed: uuid.New(),
		spoke: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC),
	}
	f.store = &fakeStore{
		people: []db.ListTeamPeopleRow{
			{ID: f.zed, UserID: &f.zed, Subject: ptr("zed-1"), Name: "zed@example.com", Email: ptr("zed@example.com"), Role: ptr("member"), SortName: "zed@example.com"},
			{ID: f.priya, UserID: &f.priya, Subject: ptr("priya-1"), Name: "Priya", Email: ptr("priya@example.com"), Role: ptr("admin"), SortName: "priya", LastSpokeAt: &f.spoke},
			{ID: f.ravi, UserID: &f.ravi, Subject: ptr("91980@s.whatsapp.net"), Name: "Ravi", Email: ptr(""), Role: ptr("guest"), ChannelUser: true, SortName: "ravi"},
		},
		accounts: []db.ListPeopleAccountsRow{
			{UserID: f.priya, ChannelID: f.slack, ChannelName: "Acme Slack", Provider: "slack", SenderRef: "U0PRIYA"},
			{UserID: f.priya, ChannelID: f.whatsapp, ChannelName: "Support line", Provider: "whatsapp", SenderRef: "919800000001"},
			{UserID: f.ravi, ChannelID: f.whatsapp, ChannelName: "Support line", Provider: "whatsapp", SenderRef: "919800000002"},
		},
		channels: []db.Channel{{ID: f.slack, TeamID: f.team, Provider: "slack", Name: "Acme Slack"}},
	}
	return f
}

// Each person comes with their accounts, gathered in one read for the page;
// one with no name is shown by their email, one with no account has [], and
// one who never spoke has null.
func TestPeopleAreListedWithTheirAccounts(t *testing.T) {
	t.Parallel()
	f := newFixture()

	p := decode(t, get(t, f.store, f.team, ""))

	if len(p.Items) != 3 || p.NextCursor != nil {
		t.Fatalf("items %+v, cursor %v; want three people on one page", p.Items, p.NextCursor)
	}
	priya, ravi, zed := p.Items[0], p.Items[1], p.Items[2]
	if priya.UserID != f.priya || priya.Name != "Priya" || *priya.Role != "admin" || priya.LastSpokeAt == nil || !priya.LastSpokeAt.Equal(f.spoke) {
		t.Errorf("Priya = %+v", priya)
	}
	if len(priya.Accounts) != 2 || priya.Accounts[0].SenderRef == nil || *priya.Accounts[0].SenderRef != "U0PRIYA" || priya.Accounts[1].ChannelName != "Support line" {
		t.Errorf("Priya's accounts = %+v", priya.Accounts)
	}
	if priya.Subject == nil || *priya.Subject != "priya-1" || ravi.Subject != nil {
		t.Errorf("sign-in ids %v, %v; want Priya's, and none for one a channel let in", priya.Subject, ravi.Subject)
	}
	if !ravi.ChannelUser || ravi.Email != nil || ravi.LastSpokeAt != nil || len(ravi.Accounts) != 1 {
		t.Errorf("Ravi = %+v", ravi)
	}
	if zed.Name != "zed@example.com" || zed.Accounts == nil || len(zed.Accounts) != 0 {
		t.Errorf("the nameless one = %+v, want shown by email with no accounts", zed)
	}
	if len(f.store.accountsRead) != 1 || len(f.store.accountsRead[0]) != 3 {
		t.Errorf("accounts read %v, want once for the page's three", f.store.accountsRead)
	}
}

// A page holds limit people and a cursor; the row past it only says there is
// another, so its accounts are not read; the cursor goes on from there.
func TestPeoplePageOn(t *testing.T) {
	t.Parallel()
	f := newFixture()

	first := decode(t, get(t, f.store, f.team, "limit=2"))
	if len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page %+v, cursor %v; want two and a cursor", first.Items, first.NextCursor)
	}
	if read := f.store.accountsRead[0]; len(read) != 2 || slices.Contains(read, f.zed) {
		t.Errorf("accounts read for %v, want the page's two only", read)
	}
	second := decode(t, get(t, f.store, f.team, "limit=2&cursor="+url.QueryEscape(*first.NextCursor)))
	if len(second.Items) != 1 || second.Items[0].UserID != f.zed || second.NextCursor != nil {
		t.Errorf("second page %+v, want the last person and no cursor", second.Items)
	}
}

// The filters reach the store as it reads them: the query trimmed, a kind
// as which way in, a channel of the team by its id.
func TestPeopleFiltersReachTheStore(t *testing.T) {
	t.Parallel()
	f := newFixture()

	decode(t, get(t, f.store, f.team, "q=+pri+&kind=signin&channel="+f.slack.String()))
	arg := f.store.asked[0]
	if arg.Q != "pri" || arg.ChannelUsers != (pgtype.Bool{Bool: false, Valid: true}) || arg.ChannelID == nil || *arg.ChannelID != f.slack || arg.TeamID != f.team {
		t.Errorf("asked %+v, want q pri, sign-ins, on Slack, in the team", arg)
	}
	decode(t, get(t, f.store, f.team, "kind=channel"))
	if arg := f.store.asked[1]; arg.ChannelUsers != (pgtype.Bool{Bool: true, Valid: true}) || arg.ChannelID != nil {
		t.Errorf("asked %+v, want those let in by a channel, on any channel", arg)
	}
}

// A filter that cannot be read, or a channel not of this team, is refused
// before any person is read.
func TestPeopleRefuseWhatTheyCannotRead(t *testing.T) {
	t.Parallel()
	f := newFixture()
	theirs := uuid.New()
	f.store.channels = append(f.store.channels, db.Channel{ID: theirs, TeamID: uuid.New(), Provider: "slack"})

	for _, c := range []struct {
		query string
		code  int
		want  string
	}{
		{"kind=guest", http.StatusBadRequest, `kind is "signin", "channel" or "bot"`},
		{"kind=bot", http.StatusForbidden, "session:read_all"},
		{"channel=slack", http.StatusBadRequest, "channel must be a channel's id"},
		{"channel=" + theirs.String(), http.StatusNotFound, "no such channel in this team"},
		{"channel=" + uuid.NewString(), http.StatusNotFound, "no such channel in this team"},
		{"q=" + strings.Repeat("a", 201), http.StatusBadRequest, "q is at most 200 bytes"},
		{"cursor=%25%25", http.StatusBadRequest, "invalid cursor"},
		{"limit=0", http.StatusBadRequest, "limit must be a positive integer"},
	} {
		rec := get(t, f.store, f.team, c.query)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s = %d %q, want %d %q", c.query, rec.Code, rec.Body.String(), c.code, c.want)
		}
	}
	if len(f.store.asked) != 0 {
		t.Errorf("people read %d times, want none", len(f.store.asked))
	}
}

// A store that fails is a 500 that says nothing of why.
func TestPeopleFailQuietly(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.store.err = errors.New("connection reset by 10.0.0.5")

	rec := get(t, f.store, f.team, "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "10.0.0.5") {
		t.Errorf("GET = %d %q, want a 500 without the cause", rec.Code, rec.Body.String())
	}
}

// Without channel:read the team's people are refused, and none is read: an
// account can be a phone number.
func TestPeopleNeedChannelRead(t *testing.T) {
	t.Parallel()
	f := newFixture()

	rec := getAs(t, f.store, &fakeAuthz{}, f.team, "")
	if rec.Code != http.StatusForbidden || len(f.store.asked) != 0 {
		t.Errorf("GET = %d, read %d times; want 403 and nobody read", rec.Code, len(f.store.asked))
	}
}
