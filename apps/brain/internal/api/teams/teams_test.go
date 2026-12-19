package teams

import (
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
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeStore implements the same keyset semantics as the SQL: it sorts, applies
// the cursor, then truncates to PageSize. A fake that ignored the cursor would
// let a broken cursor round-trip pass.
type fakeStore struct {
	teams     []db.Team
	members   []db.ListTeamMembersRow
	userTeams []db.ListUserTeamsRow
	// bySubject is the directory the subject form resolves against. It is
	// keyed by subject and holds a slice because a subject is unique only per
	// issuer, so two rows is a state the schema permits.
	bySubject map[string][]db.FindUsersBySubjectRow
	err       error

	created      []string
	added        []db.AddTeamMemberParams
	removed      []db.RemoveTeamMemberParams
	updated      []memberUpdate
	updateErr    error
	teamArgs     []db.ListTeamsParams
	memberArgs   []db.ListTeamMembersParams
	subjectArgs  []db.FindUsersBySubjectParams
	listedUser   int
	getTeamCalls int

	// liveRuns holds the teams with a run queued or running, which
	// SoftDeleteTeam refuses. restoreErr is what RestoreTeam fails with, as a
	// name taken since would; purgedOnRestore has the team vanish between
	// the handler's read and its write, as a purge tick would.
	liveRuns        map[uuid.UUID]bool
	restoreErr      error
	purgedOnRestore bool

	// calls is every team read and write in order, so a test can say which
	// came first. softDeleted and restored record only the writes that
	// changed a row.
	calls       []string
	softDeleted []uuid.UUID
	restored    []uuid.UUID
	deletedArgs []db.ListDeletedTeamsParams

	// actions is what each role is granted, as rbac.json would; askedFor
	// records which roles were looked up.
	actions  map[string][]string
	askedFor []string
}

func (f *fakeStore) ActionsFor(_ context.Context, role string) ([]string, error) {
	f.askedFor = append(f.askedFor, role)
	if f.err != nil {
		return nil, f.err
	}
	return f.actions[role], nil
}

func (f *fakeStore) FindUsersBySubject(
	_ context.Context, arg db.FindUsersBySubjectParams,
) ([]db.FindUsersBySubjectRow, error) {
	f.subjectArgs = append(f.subjectArgs, arg)
	if f.err != nil {
		return nil, f.err
	}
	return truncate(f.bySubject[arg.Subject], arg.PageSize), nil
}

func (f *fakeStore) CreateTeam(_ context.Context, name string) (db.Team, error) {
	f.created = append(f.created, name)
	if f.err != nil {
		return db.Team{}, f.err
	}
	return db.Team{ID: uuid.New(), Name: name}, nil
}

func (f *fakeStore) GetTeam(_ context.Context, id uuid.UUID) (db.Team, error) {
	f.getTeamCalls++
	f.calls = append(f.calls, "GetTeam")
	if f.err != nil {
		return db.Team{}, f.err
	}
	for _, t := range f.teams {
		if t.ID == id {
			return t, nil
		}
	}
	return db.Team{}, pgx.ErrNoRows
}

func (f *fakeStore) ListTeams(_ context.Context, arg db.ListTeamsParams) ([]db.Team, error) {
	f.teamArgs = append(f.teamArgs, arg)
	if f.err != nil {
		return nil, f.err
	}

	live := slices.DeleteFunc(slices.Clone(f.teams), func(t db.Team) bool { return t.DeletedAt != nil })
	return pageTeams(live, arg.UseCursor, arg.AfterCreatedAt, arg.AfterID, arg.PageSize), nil
}

// pageTeams is the keyset both team lists share: created_at DESC, id DESC,
// the cursor applied, then truncated.
func pageTeams(rows []db.Team, useCursor bool, afterCreatedAt time.Time, afterID uuid.UUID, size int32) []db.Team {
	slices.SortFunc(rows, func(a, b db.Team) int {
		return -compareKey(a.CreatedAt.String(), a.ID, b.CreatedAt.String(), b.ID)
	})
	if useCursor {
		rows = slices.DeleteFunc(rows, func(t db.Team) bool {
			return compareKey(t.CreatedAt.String(), t.ID, afterCreatedAt.String(), afterID) >= 0
		})
	}
	return truncate(rows, size)
}

func (f *fakeStore) GetLiveTeam(_ context.Context, id uuid.UUID) (db.Team, error) {
	f.calls = append(f.calls, "GetLiveTeam")
	if f.err != nil {
		return db.Team{}, f.err
	}
	for _, t := range f.teams {
		if t.ID == id && t.DeletedAt == nil {
			return t, nil
		}
	}
	return db.Team{}, pgx.ErrNoRows
}

func (f *fakeStore) ListDeletedTeams(_ context.Context, arg db.ListDeletedTeamsParams) ([]db.Team, error) {
	f.deletedArgs = append(f.deletedArgs, arg)
	if f.err != nil {
		return nil, f.err
	}
	deleted := slices.DeleteFunc(slices.Clone(f.teams), func(t db.Team) bool { return t.DeletedAt == nil })
	return pageTeams(deleted, arg.UseCursor, arg.AfterCreatedAt, arg.AfterID, arg.PageSize), nil
}

// SoftDeleteTeam is the guarded UPDATE: it matches a live team with no live
// runs, and nothing else.
func (f *fakeStore) SoftDeleteTeam(_ context.Context, id uuid.UUID) (int64, error) {
	f.calls = append(f.calls, "SoftDeleteTeam")
	if f.err != nil {
		return 0, f.err
	}
	for i, t := range f.teams {
		if t.ID == id && t.DeletedAt == nil && !f.liveRuns[id] {
			at := deletedAt
			f.teams[i].DeletedAt = &at
			f.softDeleted = append(f.softDeleted, id)
			return 1, nil
		}
	}
	return 0, nil
}

func (f *fakeStore) RestoreTeam(_ context.Context, id uuid.UUID) (db.Team, error) {
	f.calls = append(f.calls, "RestoreTeam")
	if f.err != nil {
		return db.Team{}, f.err
	}
	if f.restoreErr != nil {
		return db.Team{}, f.restoreErr
	}
	if f.purgedOnRestore {
		f.teams = slices.DeleteFunc(f.teams, func(t db.Team) bool { return t.ID == id })
	}
	for i, t := range f.teams {
		if t.ID == id {
			f.teams[i].DeletedAt = nil
			f.restored = append(f.restored, id)
			return f.teams[i], nil
		}
	}
	return db.Team{}, pgx.ErrNoRows
}

func (f *fakeStore) ListTeamMembers(_ context.Context, arg db.ListTeamMembersParams) ([]db.ListTeamMembersRow, error) {
	f.memberArgs = append(f.memberArgs, arg)
	if f.err != nil {
		return nil, f.err
	}

	rows := slices.Clone(f.members)
	// subject ASC, id ASC
	slices.SortFunc(rows, func(a, b db.ListTeamMembersRow) int {
		return compareKey(a.Subject, a.ID, b.Subject, b.ID)
	})
	if arg.UseCursor {
		rows = slices.DeleteFunc(rows, func(m db.ListTeamMembersRow) bool {
			return compareKey(m.Subject, m.ID, arg.AfterSubject, arg.AfterID) <= 0
		})
	}
	return truncate(rows, arg.PageSize), nil
}

func (f *fakeStore) ListUserTeams(context.Context, uuid.UUID) ([]db.ListUserTeamsRow, error) {
	f.listedUser++
	return f.userTeams, f.err
}

func (f *fakeStore) AddTeamMember(_ context.Context, arg db.AddTeamMemberParams) (db.TeamMember, error) {
	f.added = append(f.added, arg)
	if f.err != nil {
		return db.TeamMember{}, f.err
	}
	return db.TeamMember{TeamID: arg.TeamID, UserID: arg.UserID, Role: arg.Role}, nil
}

func (f *fakeStore) RemoveMember(_ context.Context, teamID, userID uuid.UUID) error {
	f.removed = append(f.removed, db.RemoveTeamMemberParams{TeamID: teamID, UserID: userID})
	return f.err
}

type memberUpdate struct {
	team, user uuid.UUID
	change     MemberChange
}

func (f *fakeStore) UpdateMember(_ context.Context, teamID, userID uuid.UUID, c MemberChange) error {
	if f.updateErr != nil {
		return f.updateErr
	}
	f.updated = append(f.updated, memberUpdate{team: teamID, user: userID, change: c})
	return nil
}

// compareKey orders a (text, uuid) pair the way Postgres orders a row
// constructor: the first column decides unless it ties.
func compareKey(a string, aID uuid.UUID, b string, bID uuid.UUID) int {
	if c := strings.Compare(a, b); c != 0 {
		return c
	}
	return strings.Compare(aID.String(), bID.String())
}

func truncate[T any](rows []T, size int32) []T {
	if int(size) < len(rows) {
		return rows[:size]
	}
	return rows
}

// fakeAuthz answers every question the guard asks, and the one this package
// asks for itself.
type fakeAuthz struct {
	super   bool
	allowed bool
	err     error
	asked   []authz.Action
}

func (f *fakeAuthz) IsSuperAdmin(*auth.User) bool { return f.super }

// The guard's any_team check. No route in this package uses it, so reaching it
// is itself the failure.
func (f *fakeAuthz) CanInAnyTeam(context.Context, *auth.User, authz.Action) (bool, error) {
	panic("a teams route used the strictly weaker CanInAnyTeam")
}

// teamRoutes is what rbac.json maps for this package. Building the real guard
// rather than an open one keeps these tests driving the composition production
// uses — a route whose scope changed would fail here too, not only in store.
func teamRoutes(t *testing.T) authz.Routes {
	t.Helper()

	rs := authz.NewRoutes()
	add := func(method, path, scope string, permission *string) {
		t.Helper()
		if err := rs.Add(method, path, scope, permission); err != nil {
			t.Fatalf("Add %s %s: %v", method, path, err)
		}
	}

	membership := "membership:write"
	add("POST", "/teams", "super_admin", nil)
	add("GET", "/teams", "authenticated", nil)
	add("GET", "/teams/{id}", "member", nil)
	add("DELETE", "/teams/{id}", "super_admin", nil)
	add("POST", "/teams/{id}/restore", "super_admin", nil)
	add("GET", "/teams/{id}/members", "member", nil)
	add("GET", "/teams/{id}/permissions", "member", nil)
	add("POST", "/teams/{id}/members", "team", &membership)
	add("DELETE", "/teams/{id}/members/{userID}", "team", &membership)
	add("PATCH", "/teams/{id}/members/{userID}", "team", &membership)
	return rs
}

func (f *fakeAuthz) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	f.asked = append(f.asked, a)
	return f.allowed, f.err
}

// call drives one request through the registered routes with the user already
// on the context, exactly as the middleware chain leaves it. Driving the mux
// rather than the handler puts the pattern under test too.
func call(t *testing.T, s Store, a *fakeAuthz, u *auth.User, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	mux := http.NewServeMux()
	New(discardLogger(), s, a, testPurgeAfter).Register(mux, api.NewGuard(teamRoutes(t), a, liveTeams{}, discardLogger()))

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

func teamsPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[team] {
	t.Helper()

	var got api.Page[team]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of teams: %v (%s)", err, rec.Body)
	}
	return got
}

func membersPage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[member] {
	t.Helper()

	var got api.Page[member]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of members: %v (%s)", err, rec.Body)
	}
	return got
}

// pgErr builds the error Postgres returns for a rejected constraint.
func pgErr(code, constraint string) error {
	return &pgconn.PgError{Code: code, ConstraintName: constraint}
}

// --- POST /teams ---------------------------------------------------------

func TestCreateMakesATeamForASuperAdmin(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", `{"name":"platform"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body)
	}
	if len(s.created) != 1 || s.created[0] != "platform" {
		t.Errorf("created = %q, want [platform]", s.created)
	}

	var got team
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a team: %v (%s)", err, rec.Body)
	}
	if got.Name != "platform" {
		t.Errorf("Name = %q, want platform", got.Name)
	}
	if got.ID == uuid.Nil {
		t.Error("the reply carries no id, so a client cannot address the team it just made")
	}
	if got.Role != nil {
		t.Errorf("Role = %q on a freshly created team, which has no members", *got.Role)
	}
}

// Creation is platform-scoped. A team admin is not a platform admin, so being
// admin somewhere must not be enough — and Can must not be consulted, because
// there is no team to scope it to.
func TestCreateIsRefusedToEveryoneElse(t *testing.T) {
	t.Parallel()

	for name, u := range map[string]*auth.User{
		"an outsider":        outsider(),
		"an admin of a team": memberOf(uuid.New(), "admin"),
		"a member of one":    memberOf(uuid.New(), "member"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{}
			a := &fakeAuthz{allowed: true}
			rec := call(t, s, a, u, http.MethodPost, "/teams", `{"name":"platform"}`)

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
			if len(s.created) != 0 {
				t.Errorf("the store was written to anyway: %q", s.created)
			}
			if len(a.asked) != 0 {
				t.Errorf("Can was consulted for a platform-scoped route: %v", a.asked)
			}
		})
	}
}

// The authorisation check comes before the body is read, so a forbidden caller
// cannot tell a valid body from an invalid one.
func TestCreateChecksAuthorisationBeforeTheBody(t *testing.T) {
	t.Parallel()

	valid := call(t, &fakeStore{}, &fakeAuthz{}, outsider(), http.MethodPost, "/teams", `{"name":"platform"}`)
	garbage := call(t, &fakeStore{}, &fakeAuthz{}, outsider(), http.MethodPost, "/teams", `garbage`)

	if valid.Code != garbage.Code {
		t.Errorf("a valid body gives %d and garbage gives %d — the difference tells an outsider what the schema is",
			valid.Code, garbage.Code)
	}
}

func TestCreateRejectsABadName(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"missing":     `{}`,
		"empty":       `{"name":""}`,
		"only spaces": `{"name":"   "}`,
		"only a tab":  `{"name":"\t"}`,
		"too long":    `{"name":"` + strings.Repeat("a", names.Max+1) + `"}`,
		"wrong type":  `{"name":42}`,
		"unknown key": `{"name":"a","owner":"b"}`,
		"malformed":   `{"name":`,
		"two objects": `{"name":"a"}{"name":"b"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{}
			rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if len(s.created) != 0 {
				t.Errorf("reached the store with %q", s.created)
			}
		})
	}
}

// A name is stored trimmed, or " platform" and "platform" become two teams
// that look identical in every listing.
func TestCreateTrimsTheName(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", `{"name":"  platform\n"}`)

	if len(s.created) != 1 || s.created[0] != "platform" {
		t.Errorf("created = %q, want [platform]", s.created)
	}
}

// A name exactly at the limit is legal. An off-by-one here rejects a name the
// documented limit says is fine.
func TestCreateAcceptsANameAtTheLimit(t *testing.T) {
	t.Parallel()

	name := strings.Repeat("a", names.Max)
	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", `{"name":"`+name+`"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body)
	}
	if len(s.created) != 1 || s.created[0] != name {
		t.Error("a name at the limit was not stored")
	}
}

// teams.name is unique, so a duplicate is the client's mistake. Reporting it
// as 500 would tell them to retry something that can never succeed.
func TestCreateReportsADuplicateNameAsConflict(t *testing.T) {
	t.Parallel()

	s := &fakeStore{err: pgErr("23505", "teams_name_key")}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", `{"name":"platform"}`)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "23505") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

func TestCreateReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	s := &fakeStore{err: errors.New("connection refused")}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams", `{"name":"platform"}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

// --- GET /teams ----------------------------------------------------------

func TestListGivesASuperAdminEveryTeam(t *testing.T) {
	t.Parallel()

	s := &fakeStore{teams: []db.Team{
		{ID: uuid.New(), Name: "platform", CreatedAt: time.Unix(200, 0)},
		{ID: uuid.New(), Name: "payments", CreatedAt: time.Unix(100, 0)},
	}}

	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if s.listedUser != 0 {
		t.Error("a super admin was scoped to their own memberships")
	}

	got := teamsPage(t, rec)
	if len(got.Items) != 2 {
		t.Fatalf("got %d teams, want 2", len(got.Items))
	}
	for _, tm := range got.Items {
		if tm.Role != nil {
			t.Errorf("team %q carries role %q, but a super admin is not a member of it", tm.Name, *tm.Role)
		}
	}
}

func TestListGivesEveryoneElseOnlyTheirOwnTeams(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{
		teams:     []db.Team{{ID: uuid.New(), Name: "payments"}}, // must not appear
		userTeams: []db.ListUserTeamsRow{{ID: id, Name: "platform", Role: "member"}},
	}

	rec := call(t, s, &fakeAuthz{}, memberOf(id, "member"), http.MethodGet, "/teams", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if len(s.teamArgs) != 0 {
		t.Error("a non-super-admin was served the full team list")
	}

	got := teamsPage(t, rec)
	if len(got.Items) != 1 || got.Items[0].ID != id {
		t.Fatalf("got %+v, want only the caller's team", got.Items)
	}
	if got.Items[0].Role == nil || *got.Items[0].Role != "member" {
		t.Errorf("Role = %v, want member — a member's own listing must carry it", got.Items[0].Role)
	}
	if got.NextCursor != nil {
		t.Errorf("a membership listing carries a cursor %q, but it is one page by construction", *got.NextCursor)
	}
}

// Each entry keeps its own role. Taking the address of a range variable is the
// classic way to give every entry the last one.
func TestListGivesEachTeamItsOwnRole(t *testing.T) {
	t.Parallel()

	s := &fakeStore{userTeams: []db.ListUserTeamsRow{
		{ID: uuid.New(), Name: "platform", Role: "admin"},
		{ID: uuid.New(), Name: "payments", Role: "member"},
	}}

	got := teamsPage(t, call(t, s, &fakeAuthz{}, outsider(), http.MethodGet, "/teams", ""))

	if len(got.Items) != 2 {
		t.Fatalf("got %d teams, want 2", len(got.Items))
	}
	if got.Items[0].Role == nil || got.Items[1].Role == nil {
		t.Fatal("a role is missing")
	}
	if *got.Items[0].Role != "admin" || *got.Items[1].Role != "member" {
		t.Errorf("roles = %q, %q; want admin, member", *got.Items[0].Role, *got.Items[1].Role)
	}
}

// No teams is an answer. A null body makes a client that iterates the result
// crash on something that is not an error.
func TestListReturnsAnEmptyArrayNotNull(t *testing.T) {
	t.Parallel()

	for name, a := range map[string]*fakeAuthz{
		"super admin": {super: true},
		"member":      {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			rec := call(t, &fakeStore{}, a, outsider(), http.MethodGet, "/teams", "")
			if body := strings.TrimSpace(rec.Body.String()); body != `{"items":[]}` {
				t.Errorf("body = %s, want {\"items\":[]}", body)
			}
		})
	}
}

// The end of the collection is signalled by the cursor being absent, so a last
// page must not carry one.
func TestListOmitsTheCursorOnTheLastPage(t *testing.T) {
	t.Parallel()

	s := &fakeStore{teams: []db.Team{{ID: uuid.New(), Name: "platform", CreatedAt: time.Unix(100, 0)}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams", "")

	if strings.Contains(rec.Body.String(), "next_cursor") {
		t.Errorf("a single-page result carries a cursor: %s", rec.Body)
	}
}

// The whole point of the sentinel row: ask for limit+1, and the extra one says
// another page exists.
func TestListAsksForOneRowMoreThanTheLimit(t *testing.T) {
	t.Parallel()

	s := &fakeStore{teams: makeTeams(5)}
	call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?limit=2", "")

	if len(s.teamArgs) != 1 {
		t.Fatalf("queried %d times, want 1", len(s.teamArgs))
	}
	if s.teamArgs[0].PageSize != 3 {
		t.Errorf("PageSize = %d, want 3 — without the extra row the cursor cannot be decided",
			s.teamArgs[0].PageSize)
	}
}

// Walking every page must yield each team exactly once. This is the test that
// catches an off-by-one in the cursor or a comparison pointing the wrong way.
func TestListPagesThroughEveryTeamExactlyOnce(t *testing.T) {
	t.Parallel()

	all := makeTeams(7)
	s := &fakeStore{teams: all}

	seen := map[uuid.UUID]int{}
	path := "/teams?limit=2"

	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}

		rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}

		page := teamsPage(t, rec)
		if len(page.Items) > 2 {
			t.Fatalf("page holds %d teams, want at most 2", len(page.Items))
		}
		for _, tm := range page.Items {
			seen[tm.ID]++
		}
		if page.NextCursor == nil {
			break
		}
		path = "/teams?limit=2&cursor=" + *page.NextCursor
	}

	if len(seen) != len(all) {
		t.Errorf("saw %d distinct teams, want %d", len(seen), len(all))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("team %s appeared %d times", id, n)
		}
	}
}

// A cursor must survive a tie on the ordering column, or the paging loop either
// repeats or skips the tied rows forever.
func TestListPagesThroughTeamsSharingATimestamp(t *testing.T) {
	t.Parallel()

	same := time.Unix(500, 0)
	all := []db.Team{
		{ID: uuid.New(), Name: "a", CreatedAt: same},
		{ID: uuid.New(), Name: "b", CreatedAt: same},
		{ID: uuid.New(), Name: "c", CreatedAt: same},
	}
	s := &fakeStore{teams: all}

	seen := map[uuid.UUID]int{}
	path := "/teams?limit=1"

	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate on tied timestamps")
		}

		page := teamsPage(t, call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, path, ""))
		for _, tm := range page.Items {
			seen[tm.ID]++
		}
		if page.NextCursor == nil {
			break
		}
		path = "/teams?limit=1&cursor=" + *page.NextCursor
	}

	if len(seen) != len(all) {
		t.Errorf("saw %d of %d teams that share a timestamp", len(seen), len(all))
	}
}

func TestListRejectsABadLimit(t *testing.T) {
	t.Parallel()

	// "?limit=" with no value is not in this list: an empty value reads the
	// same as omitting the parameter, and defaulting is kinder than a 400.
	for _, raw := range []string{"0", "-1", "abc", "1.5", "999999999999999999999"} {
		s := &fakeStore{}
		rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?limit="+raw, "")

		if rec.Code != http.StatusBadRequest {
			t.Errorf("limit=%q gave %d, want 400", raw, rec.Code)
		}
		if len(s.teamArgs) != 0 {
			t.Errorf("limit=%q reached the store", raw)
		}
	}
}

// A limit above the cap is clamped rather than refused: a client guessing high
// should get the maximum, not an error.
func TestListClampsAnOversizedLimit(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?limit=100000", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if len(s.teamArgs) != 1 || s.teamArgs[0].PageSize != api.MaxLimit+1 {
		t.Errorf("PageSize = %d, want %d", s.teamArgs[0].PageSize, api.MaxLimit+1)
	}
}

// A cursor the client mangled is a client error. Starting from the top instead
// would turn their paging loop into an infinite one.
func TestListRejectsAMangledCursor(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"not base64":     "!!!!",
		"not json":       "aGVsbG8",
		"json but wrong": "WzEsMiwzXQ",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{}
			rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?cursor="+raw, "")

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if len(s.teamArgs) != 0 {
				t.Error("a bad cursor reached the store")
			}
		})
	}
}

// Without a cursor the query must not filter, or the first page is empty.
func TestListDoesNotUseACursorOnTheFirstPage(t *testing.T) {
	t.Parallel()

	s := &fakeStore{teams: makeTeams(2)}
	call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams", "")

	if len(s.teamArgs) != 1 {
		t.Fatalf("queried %d times, want 1", len(s.teamArgs))
	}
	if s.teamArgs[0].UseCursor {
		t.Error("the first page was filtered by a cursor nobody sent")
	}
}

func TestListReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	for name, a := range map[string]*fakeAuthz{
		"super admin": {super: true},
		"member":      {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{err: errors.New("connection refused")}
			rec := call(t, s, a, outsider(), http.MethodGet, "/teams", "")

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "connection refused") {
				t.Errorf("the reply leaked the database error: %s", rec.Body)
			}
		})
	}
}

// --- GET /teams/{id} -----------------------------------------------------

func TestGetReturnsATeamToItsMember(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}

	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String(), "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	var got team
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a team: %v (%s)", err, rec.Body)
	}
	if got.Role == nil || *got.Role != "admin" {
		t.Errorf("Role = %v, want admin", got.Role)
	}
}

// A super admin can read a team they are not in, and the reply says so by
// leaving the role out rather than inventing one.
func TestGetReturnsATeamToASuperAdminWithoutARole(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}

	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+id.String(), "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not an object: %v", err)
	}
	if _, present := got["role"]; present {
		t.Errorf("role is present for a non-member: %s", rec.Body)
	}
}

// A team the caller may not see and a team that does not exist answer
// identically. A 403 for the first would confirm the id is real, which lets an
// outsider enumerate teams.
func TestGetHidesOtherTeamsBehindTheSame404(t *testing.T) {
	t.Parallel()

	real := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: real, Name: "payments"}}}

	other := call(t, s, &fakeAuthz{}, memberOf(uuid.New(), "admin"), http.MethodGet, "/teams/"+real.String(), "")
	missing := call(t, s, &fakeAuthz{}, memberOf(uuid.New(), "admin"), http.MethodGet, "/teams/"+uuid.New().String(), "")

	if other.Code != http.StatusNotFound {
		t.Errorf("another team's id = %d, want 404", other.Code)
	}
	if missing.Code != http.StatusNotFound {
		t.Errorf("a nonexistent id = %d, want 404", missing.Code)
	}
	if other.Body.String() != missing.Body.String() {
		t.Errorf("the two 404s differ: %q versus %q — the difference is the oracle",
			other.Body, missing.Body)
	}
}

// The membership check runs before the query, so a stranger's probe never
// reaches the database.
func TestGetDoesNotQueryForANonMember(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	call(t, s, &fakeAuthz{}, outsider(), http.MethodGet, "/teams/"+uuid.New().String(), "")

	if s.getTeamCalls != 0 {
		t.Errorf("the store was queried %d times for a caller with no access", s.getTeamCalls)
	}
}

func TestGetIsNotFoundForAMissingTeam(t *testing.T) {
	t.Parallel()

	rec := call(t, &fakeStore{}, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+uuid.New().String(), "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestGetRejectsAMalformedID(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"abc", "123", "not-a-uuid", "%20"} {
		s := &fakeStore{}
		rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+id, "")

		if rec.Code != http.StatusBadRequest {
			t.Errorf("id %q = %d, want 400", id, rec.Code)
		}
		if s.getTeamCalls != 0 {
			t.Errorf("id %q reached the store", id)
		}
	}
}

// A read failure is unknown, not absent. Reporting it as 404 tells a client
// the team is gone when it is only unreachable.
func TestGetReportsAReadFailureAsInternal(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{err: errors.New("connection refused")}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String(), "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

// --- GET /teams/{id}/members ---------------------------------------------

func TestListMembersReturnsTheTeamsMembers(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	userID := uuid.New()
	email := "alice@example.com"
	s := &fakeStore{
		teams:   []db.Team{{ID: id, Name: "platform"}},
		members: []db.ListTeamMembersRow{{ID: userID, Subject: "alice", Email: &email, Role: "admin"}},
	}

	rec := call(t, s, &fakeAuthz{}, memberOf(id, "member"), http.MethodGet, "/teams/"+id.String()+"/members", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}

	got := membersPage(t, rec)
	if len(got.Items) != 1 {
		t.Fatalf("got %d members, want 1", len(got.Items))
	}
	if got.Items[0].UserID != userID || got.Items[0].Subject != "alice" || got.Items[0].Role != "admin" {
		t.Errorf("member = %+v", got.Items[0])
	}
	if got.Items[0].Email == nil || *got.Items[0].Email != email {
		t.Errorf("Email = %v, want %q", got.Items[0].Email, email)
	}
}

// A user whose IdP released no email is normal, and the key is dropped rather
// than sent as an empty string that looks like an address.
func TestListMembersOmitsAMissingEmail(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{
		teams:   []db.Team{{ID: id, Name: "platform"}},
		members: []db.ListTeamMembersRow{{ID: uuid.New(), Subject: "bob", Role: "member"}},
	}

	rec := call(t, s, &fakeAuthz{}, memberOf(id, "member"), http.MethodGet, "/teams/"+id.String()+"/members", "")

	if strings.Contains(rec.Body.String(), "email") {
		t.Errorf("a member with no email still carries the key: %s", rec.Body)
	}
}

// Listing members is a read scoped by visibility, not by an action, so Can is
// not consulted — and a caller who cannot see the team gets the same 404 as
// one asking about a team that does not exist.
func TestListMembersIsHiddenFromNonMembers(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	a := &fakeAuthz{allowed: true}

	rec := call(t, s, a, outsider(), http.MethodGet, "/teams/"+id.String()+"/members", "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if len(s.memberArgs) != 0 {
		t.Error("the member query ran for a caller who cannot see the team")
	}
	if len(a.asked) != 0 {
		t.Errorf("Can was consulted for a read: %v", a.asked)
	}
}

func TestListMembersIsNotFoundForAMissingTeam(t *testing.T) {
	t.Parallel()

	rec := call(t, &fakeStore{}, &fakeAuthz{super: true}, outsider(),
		http.MethodGet, "/teams/"+uuid.New().String()+"/members", "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

// Members share a subject across issuers, so the cursor has to carry the id
// too. Without it this loop never terminates or drops a row.
func TestListMembersPagesThroughSharedSubjects(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	all := []db.ListTeamMembersRow{
		{ID: uuid.New(), Subject: "bob", Role: "admin"},
		{ID: uuid.New(), Subject: "bob", Role: "member"},
		{ID: uuid.New(), Subject: "carol", Role: "member"},
	}
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}, members: all}

	seen := map[uuid.UUID]int{}
	path := fmt.Sprintf("/teams/%s/members?limit=1", id)

	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate on a shared subject")
		}

		page := membersPage(t, call(t, s, &fakeAuthz{}, memberOf(id, "member"), http.MethodGet, path, ""))
		for _, m := range page.Items {
			seen[m.UserID]++
		}
		if page.NextCursor == nil {
			break
		}
		path = fmt.Sprintf("/teams/%s/members?limit=1&cursor=%s", id, *page.NextCursor)
	}

	if len(seen) != len(all) {
		t.Errorf("saw %d of %d members", len(seen), len(all))
	}
	for userID, n := range seen {
		if n != 1 {
			t.Errorf("member %s appeared %d times", userID, n)
		}
	}
}

func TestListMembersScopesTheQueryToTheTeam(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	call(t, s, &fakeAuthz{}, memberOf(id, "member"), http.MethodGet, "/teams/"+id.String()+"/members", "")

	if len(s.memberArgs) != 1 {
		t.Fatalf("queried %d times, want 1", len(s.memberArgs))
	}
	if s.memberArgs[0].TeamID != id {
		t.Errorf("queried team %s, want %s", s.memberArgs[0].TeamID, id)
	}
}

func TestListMembersRejectsABadLimit(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"),
		http.MethodGet, "/teams/"+id.String()+"/members?limit=0", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(s.memberArgs) != 0 {
		t.Error("a bad limit reached the store")
	}
}

func TestListMembersRejectsAMangledCursor(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"),
		http.MethodGet, "/teams/"+id.String()+"/members?cursor=!!!!", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(s.memberArgs) != 0 {
		t.Error("a bad cursor reached the store")
	}
}

func TestListMembersAsksForOneRowMoreThanTheLimit(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	call(t, s, &fakeAuthz{}, memberOf(id, "admin"),
		http.MethodGet, "/teams/"+id.String()+"/members?limit=3", "")

	if len(s.memberArgs) != 1 {
		t.Fatalf("queried %d times, want 1", len(s.memberArgs))
	}
	if s.memberArgs[0].PageSize != 4 {
		t.Errorf("PageSize = %d, want 4", s.memberArgs[0].PageSize)
	}
	if s.memberArgs[0].UseCursor {
		t.Error("the first page was filtered by a cursor nobody sent")
	}
}

func TestListMembersReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}, err: errors.New("connection refused")}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String()+"/members", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

// --- POST /teams/{id}/members --------------------------------------------

func TestAddMemberAddsTheUser(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New(), uuid.New()
	s := &fakeStore{}
	a := &fakeAuthz{allowed: true}

	body := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, userID)
	rec := call(t, s, a, memberOf(id, "admin"), http.MethodPost, "/teams/"+id.String()+"/members", body)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(s.added) != 1 {
		t.Fatalf("added %d members, want 1", len(s.added))
	}
	if s.added[0].TeamID != id || s.added[0].UserID != userID || s.added[0].Role != "member" {
		t.Errorf("added %+v", s.added[0])
	}
	if !slices.Contains(a.asked, authz.Action("membership:write")) {
		t.Errorf("asked for %v, want membership:write", a.asked)
	}
}

func TestAddMemberIsRefusedWithoutTheAction(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{}
	body := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, uuid.New())

	rec := call(t, s, &fakeAuthz{allowed: false}, memberOf(id, "member"),
		http.MethodPost, "/teams/"+id.String()+"/members", body)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if len(s.added) != 0 {
		t.Error("the store was written to anyway")
	}
}

// A failed permission read is unknown, not denied. Collapsing it to 403 makes
// a database blip look like a permissions problem.
func TestAddMemberReportsAnAuthorisationFailureAsInternal(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	a := &fakeAuthz{err: errors.New("roles table is gone")}
	body := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, uuid.New())

	rec := call(t, &fakeStore{}, a, memberOf(id, "admin"), http.MethodPost, "/teams/"+id.String()+"/members", body)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "roles table") {
		t.Errorf("the reply leaked the error: %s", rec.Body)
	}
}

// The constraint the database rejected names the client's mistake, so each one
// gets its own status rather than a blanket 500.
func TestAddMemberMapsConstraintsToStatuses(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		err  error
		want int
	}{
		"already a member": {pgErr("23505", "team_members_pkey"), http.StatusConflict},
		"unknown team":     {pgErr("23503", "team_members_team_id_fkey"), http.StatusNotFound},
		"unknown user":     {pgErr("23503", "team_members_user_id_fkey"), http.StatusBadRequest},
		"unknown role":     {pgErr("23503", "team_members_role_fkey"), http.StatusBadRequest},
		"anything else":    {pgErr("08006", ""), http.StatusInternalServerError},
		"not a pg error":   {errors.New("connection refused"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			id := uuid.New()
			s := &fakeStore{err: tc.err}
			body := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, uuid.New())

			rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
				http.MethodPost, "/teams/"+id.String()+"/members", body)

			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
		})
	}
}

func TestAddMemberRejectsABadBody(t *testing.T) {
	t.Parallel()

	for name, body := range map[string]string{
		"empty":            ``,
		"malformed":        `{"user_id":`,
		"user id not uuid": `{"user_id":"abc","role":"member"}`,
		"user id a number": `{"user_id":42,"role":"member"}`,
		"unknown key":      fmt.Sprintf(`{"user_id":%q,"role":"member","admin":true}`, uuid.New()),
		"two objects":      `{"user_id":"x"}{"user_id":"y"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			id := uuid.New()
			s := &fakeStore{}
			rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
				http.MethodPost, "/teams/"+id.String()+"/members", body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if len(s.added) != 0 {
				t.Error("a bad body reached the store")
			}
		})
	}
}

// The authorisation check runs before the body is read, so a caller without
// the action cannot probe the request schema.
func TestAddMemberChecksAuthorisationBeforeTheBody(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	valid := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, uuid.New())

	ok := call(t, &fakeStore{}, &fakeAuthz{}, memberOf(id, "member"),
		http.MethodPost, "/teams/"+id.String()+"/members", valid)
	garbage := call(t, &fakeStore{}, &fakeAuthz{}, memberOf(id, "member"),
		http.MethodPost, "/teams/"+id.String()+"/members", "garbage")

	if ok.Code != garbage.Code {
		t.Errorf("a valid body gives %d and garbage gives %d", ok.Code, garbage.Code)
	}
}

// --- POST /teams/{id}/members, by subject ---------------------------------

// The reason subject is accepted at all: naming somebody you can name is a
// smaller authority than reading the directory, so this endpoint resolves it
// rather than making the client fetch an id from GET /users first.
func TestAddMemberResolvesASubject(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New(), uuid.New()
	s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{
		"alice": {{ID: userID, Subject: "alice"}},
	}}

	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"alice","role":"member"}`)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(s.added) != 1 || s.added[0].UserID != userID || s.added[0].TeamID != id {
		t.Fatalf("added %+v, want the resolved id in this team", s.added)
	}
	if len(s.subjectArgs) != 1 || s.subjectArgs[0].Subject != "alice" {
		t.Errorf("looked up %+v, want the subject verbatim", s.subjectArgs)
	}
}

// An id given directly must not be looked up. The two forms are alternatives,
// not a fallback chain.
func TestAddMemberDoesNotLookUpAUserID(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New(), uuid.New()
	s := &fakeStore{}

	body := fmt.Sprintf(`{"user_id":%q,"role":"member"}`, userID)
	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", body)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(s.subjectArgs) != 0 {
		t.Errorf("the directory was searched %d times for a request carrying an id",
			len(s.subjectArgs))
	}
}

// Neither is a malformed request; both is two different people named in one
// body. Guessing which was meant is how somebody ends up in a team nobody
// named them for.
func TestAddMemberRequiresExactlyOneOfIDAndSubject(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	for name, body := range map[string]string{
		"neither":              `{"role":"member"}`,
		"both":                 fmt.Sprintf(`{"user_id":%q,"subject":"alice","role":"member"}`, userID),
		"a blank subject":      `{"subject":"","role":"member"}`,
		"a whitespace subject": `{"subject":"   ","role":"member"}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			id := uuid.New()
			s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{
				"alice": {{ID: userID, Subject: "alice"}},
			}}

			rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
				http.MethodPost, "/teams/"+id.String()+"/members", body)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
			}
			if len(s.added) != 0 {
				t.Errorf("a membership was stored anyway: %+v", s.added)
			}
		})
	}
}

// 404 rather than 400: the body is well-formed and the caller named a person
// who does not exist. A user row appears on first login, so the honest answer
// is that there is nobody by that name yet.
func TestAddMemberAnswers404ForASubjectNobodyHas(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{}}

	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"nobody","role":"member"}`)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
	if len(s.added) != 0 {
		t.Error("a membership was stored for a user that does not exist")
	}
}

// Only possible where two issuers are configured, and the one case where
// picking a row would put the wrong person in a team. The ids are the way
// forward, so they have to be in the reply.
func TestAnAmbiguousSubjectIsA409NamingTheIDs(t *testing.T) {
	t.Parallel()

	const (
		byName = "https://auth.example.com/application/o/openarity/"
		byIP   = "http://10.0.0.5:9000/application/o/openarity/"
	)

	id, first, second := uuid.New(), uuid.New(), uuid.New()
	s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{
		"alice": {
			{ID: first, Issuer: byName, Subject: "alice"},
			{ID: second, Issuer: byIP, Subject: "alice"},
		},
	}}

	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"alice","role":"member"}`)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	for _, want := range []string{first.String(), second.String(), "user_id"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the reply does not carry %s: %s", want, rec.Body)
		}
	}
	// The ids alone are unusable. Two uuids and no issuer gives an operator no
	// basis to choose, and the wrong choice grants a role to an identity
	// nobody can present a token for — a silent no-op.
	for _, want := range []string{byName, byIP} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("the reply gives no basis to choose — %q is missing: %s", want, rec.Body)
		}
	}
	if len(s.added) != 0 {
		t.Error("one of them was added anyway")
	}
}

// The lookup runs after the authorisation check, so somebody who may not write
// members here cannot use this endpoint to ask whether a person exists. The
// two statuses must be indistinguishable.
func TestAForbiddenCallerCannotProbeForSubjects(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{
		"alice": {{ID: uuid.New(), Subject: "alice"}},
	}}

	real := call(t, s, &fakeAuthz{allowed: false}, memberOf(id, "member"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"alice","role":"member"}`)
	fake := call(t, s, &fakeAuthz{allowed: false}, memberOf(id, "member"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"nobody","role":"member"}`)

	if real.Code != http.StatusForbidden || fake.Code != http.StatusForbidden {
		t.Fatalf("a subject that exists gives %d and one that does not gives %d, want 403 for both",
			real.Code, fake.Code)
	}
	if real.Body.String() != fake.Body.String() {
		t.Errorf("the bodies differ: %q against %q", real.Body, fake.Body)
	}
	if len(s.subjectArgs) != 0 {
		t.Errorf("the directory was searched %d times for a forbidden caller", len(s.subjectArgs))
	}
}

// A failed lookup is unknown, not "no such person". Reporting it as a 404
// would have an admin retyping a name that was correct all along.
func TestAFailedSubjectLookupIsA500(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{err: errors.New("connection refused")}

	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"alice","role":"member"}`)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

// The bound exists so one misconfigured deployment cannot build an error
// message out of a table scan.
func TestASubjectLookupIsBounded(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	rows := make([]db.FindUsersBySubjectRow, 50)
	for i := range rows {
		rows[i] = db.FindUsersBySubjectRow{ID: uuid.New(), Subject: "alice"}
	}
	s := &fakeStore{bySubject: map[string][]db.FindUsersBySubjectRow{"alice": rows}}

	call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"),
		http.MethodPost, "/teams/"+id.String()+"/members", `{"subject":"alice","role":"member"}`)

	if len(s.subjectArgs) != 1 {
		t.Fatalf("looked up %d times", len(s.subjectArgs))
	}
	if s.subjectArgs[0].PageSize <= 0 || s.subjectArgs[0].PageSize > 100 {
		t.Errorf("PageSize = %d, want a small bound", s.subjectArgs[0].PageSize)
	}
}

// --- DELETE /teams/{id}/members/{userID} ---------------------------------

func TestRemoveMemberRemovesTheUser(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New(), uuid.New()
	s := &fakeStore{}
	a := &fakeAuthz{allowed: true}

	path := fmt.Sprintf("/teams/%s/members/%s", id, userID)
	rec := call(t, s, a, memberOf(id, "admin"), http.MethodDelete, path, "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if len(s.removed) != 1 || s.removed[0].TeamID != id || s.removed[0].UserID != userID {
		t.Errorf("removed %+v", s.removed)
	}
	if !slices.Contains(a.asked, authz.Action("membership:write")) {
		t.Errorf("asked for %v, want membership:write", a.asked)
	}
}

func TestRemoveMemberIsRefusedWithoutTheAction(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{}
	path := fmt.Sprintf("/teams/%s/members/%s", id, uuid.New())

	rec := call(t, s, &fakeAuthz{allowed: false}, memberOf(id, "member"), http.MethodDelete, path, "")

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want 403", rec.Code)
	}
	if len(s.removed) != 0 {
		t.Error("the store was written to anyway")
	}
}

func TestRemoveMemberRejectsAMalformedUserID(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	for _, userID := range []string{"abc", "123", "not-a-uuid"} {
		s := &fakeStore{}
		path := fmt.Sprintf("/teams/%s/members/%s", id, userID)
		rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"), http.MethodDelete, path, "")

		if rec.Code != http.StatusBadRequest {
			t.Errorf("user id %q = %d, want 400", userID, rec.Code)
		}
		if len(s.removed) != 0 {
			t.Errorf("user id %q reached the store", userID)
		}
	}
}

func TestRemoveMemberReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{err: errors.New("connection refused")}
	path := fmt.Sprintf("/teams/%s/members/%s", id, uuid.New())

	rec := call(t, s, &fakeAuthz{allowed: true}, memberOf(id, "admin"), http.MethodDelete, path, "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection refused") {
		t.Errorf("the reply leaked the database error: %s", rec.Body)
	}
}

// --- the shape of every route --------------------------------------------

// Without the middleware there is no user on the context. That is a wiring
// bug — the route is on the wrong mux — so it must fail loudly rather than
// serve as an anonymous caller.
func TestEveryRouteRefusesARequestWithNoUser(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New(), uuid.New()
	for name, tc := range map[string]struct{ method, path, body string }{
		"create":  {http.MethodPost, "/teams", `{"name":"platform"}`},
		"list":    {http.MethodGet, "/teams", ""},
		"get":     {http.MethodGet, "/teams/" + id.String(), ""},
		"members": {http.MethodGet, "/teams/" + id.String() + "/members", ""},
		"add":     {http.MethodPost, "/teams/" + id.String() + "/members", `{"user_id":"` + userID.String() + `","role":"admin"}`},
		"remove":  {http.MethodDelete, "/teams/" + id.String() + "/members/" + userID.String(), ""},
		"delete":  {http.MethodDelete, "/teams/" + id.String(), ""},
		"restore": {http.MethodPost, "/teams/" + id.String() + "/restore", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{}
			rec := call(t, s, &fakeAuthz{super: true, allowed: true}, nil, tc.method, tc.path, tc.body)

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500", rec.Code)
			}
			if s.getTeamCalls != 0 || len(s.teamArgs) != 0 || len(s.memberArgs) != 0 || len(s.calls) != 0 ||
				s.listedUser != 0 || len(s.created) != 0 || len(s.added) != 0 || len(s.removed) != 0 {
				t.Error("the handler reached the store without a user")
			}
		})
	}
}

// The verbs are part of the contract. A route answering a verb it never
// declared is how a read endpoint quietly becomes a write one.
func TestUndeclaredMethodsDoNotAnswer(t *testing.T) {
	t.Parallel()

	id, userID := uuid.New().String(), uuid.New().String()
	for name, tc := range map[string]struct{ method, path string }{
		"PUT on the collection": {http.MethodPut, "/teams"},
		"GET on restore":        {http.MethodGet, "/teams/" + id + "/restore"},
		"DELETE on restore":     {http.MethodDelete, "/teams/" + id + "/restore"},
		"POST on one team":      {http.MethodPost, "/teams/" + id},
		"PATCH on one team":     {http.MethodPatch, "/teams/" + id},
		"DELETE on members":     {http.MethodDelete, "/teams/" + id + "/members"},
		"PUT on members":        {http.MethodPut, "/teams/" + id + "/members"},
		"GET on one member":     {http.MethodGet, "/teams/" + id + "/members/" + userID},
		"POST on one member":    {http.MethodPost, "/teams/" + id + "/members/" + userID},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{}
			rec := call(t, s, &fakeAuthz{super: true, allowed: true}, outsider(), tc.method, tc.path, "")

			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("status = %d, want 405", rec.Code)
			}
			if s.getTeamCalls != 0 || len(s.calls) != 0 || len(s.created) != 0 || len(s.added) != 0 || len(s.removed) != 0 {
				t.Error("an undeclared method reached the store")
			}
		})
	}
}

// The wire shape is a contract. This fails when a struct grows a field, rather
// than when a client notices the extra key.
func TestOnlyContractedFieldsAreSerialised(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String(), "")

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not an object: %v", err)
	}

	want := map[string]bool{"id": true, "name": true, "role": true}
	for key := range got {
		if !want[key] {
			t.Errorf("unexpected field %q in the response: %s", key, rec.Body)
		}
	}
	for key := range want {
		if _, present := got[key]; !present {
			t.Errorf("field %q is missing", key)
		}
	}
}

func TestOnlyContractedMemberFieldsAreSerialised(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	email := "alice@example.com"
	s := &fakeStore{
		teams:   []db.Team{{ID: id, Name: "platform"}},
		members: []db.ListTeamMembersRow{{ID: uuid.New(), Subject: "alice", Email: &email, Role: "admin"}},
	}

	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String()+"/members", "")

	var got struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page: %v", err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("got %d members, want 1", len(got.Items))
	}

	want := map[string]bool{"user_id": true, "subject": true, "email": true, "role": true, "name": true, "channel_user": true}
	for key := range got.Items[0] {
		if !want[key] {
			t.Errorf("unexpected field %q: %s", key, rec.Body)
		}
	}
}

// created_at is only available on the ListTeams path. Publishing it would make
// the response shape depend on who is asking.
func TestTimestampsAreNotPublished(t *testing.T) {
	t.Parallel()

	s := &fakeStore{teams: []db.Team{{ID: uuid.New(), Name: "platform", CreatedAt: time.Unix(100, 0)}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams", "")

	if body := rec.Body.String(); strings.Contains(body, "created_at") || strings.Contains(body, "updated_at") {
		t.Errorf("a timestamp reached the wire: %s", body)
	}
}

func TestEveryResponseIsJSON(t *testing.T) {
	t.Parallel()

	id := uuid.New()

	for name, tc := range map[string]struct{ method, path, body string }{
		"create":  {http.MethodPost, "/teams", `{"name":"platform"}`},
		"list":    {http.MethodGet, "/teams", ""},
		"get":     {http.MethodGet, "/teams/" + id.String(), ""},
		"members": {http.MethodGet, "/teams/" + id.String() + "/members", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			// Its own store: fakeStore records every call, so sharing one
			// across parallel subtests is a data race.
			s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
			rec := call(t, s, &fakeAuthz{super: true}, outsider(), tc.method, tc.path, tc.body)
			if ct := rec.Result().Header.Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", ct)
			}
		})
	}
}

// makeTeams builds n teams with distinct, descending timestamps.
func makeTeams(n int) []db.Team {
	teams := make([]db.Team, n)
	for i := range teams {
		teams[i] = db.Team{
			ID:        uuid.New(),
			Name:      fmt.Sprintf("team-%d", i),
			CreatedAt: time.Unix(int64(1000-i), 0),
		}
	}
	return teams
}

// A super admin sees every team, their own included. Leaving the role off
// there is invisible from the API alone and obvious from the CLI: `oa teams
// list` printed "not a member" for a team `oa whoami` reported the same caller
// as an admin of. Found the first time a real OIDC token reached the API.
func TestListGivesASuperAdminTheirOwnRole(t *testing.T) {
	t.Parallel()

	mine, theirs := uuid.New(), uuid.New()
	s := &fakeStore{teams: []db.Team{
		{ID: mine, Name: "platform", CreatedAt: time.Unix(200, 0)},
		{ID: theirs, Name: "payments", CreatedAt: time.Unix(100, 0)},
	}}

	rec := call(t, s, &fakeAuthz{super: true}, memberOf(mine, "admin"), http.MethodGet, "/teams", "")
	got := teamsPage(t, rec)

	if len(got.Items) != 2 {
		t.Fatalf("got %d teams, want 2", len(got.Items))
	}

	roles := make(map[uuid.UUID]*string, len(got.Items))
	for _, tm := range got.Items {
		roles[tm.ID] = tm.Role
	}

	if roles[mine] == nil {
		t.Error("the caller's own team carries no role, so a client cannot tell it apart from one they only administer")
	} else if *roles[mine] != "admin" {
		t.Errorf("Role = %q for the caller's own team, want admin", *roles[mine])
	}

	// The other half of the contract: a role that is not there must stay
	// absent rather than becoming an empty string.
	if roles[theirs] != nil {
		t.Errorf("Role = %q for a team the caller does not belong to", *roles[theirs])
	}
}

// --- GET /teams/{id}/permissions ------------------------------------------

func permissionsOf(t *testing.T, rec *httptest.ResponseRecorder) permissions {
	t.Helper()

	var got permissions
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not permissions: %v (%s)", err, rec.Body)
	}
	return got
}

// What a member's role grants in this team, sorted, so a client can offer
// only what the brain will allow. Which role holds what is data: the handler
// asks for the role it found, and returns what the store says.
func TestPermissionsAreWhatTheCallersRoleGrants(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{actions: map[string][]string{
		"member": {"tool:write", "agent:write", "skill:write"},
		"admin":  {"membership:write"},
	}}
	rec := call(t, s, &fakeAuthz{}, memberOf(teamID, "member"), http.MethodGet, "/teams/"+teamID.String()+"/permissions", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	got := permissionsOf(t, rec)
	if !slices.Equal(got.Actions, []string{"agent:write", "skill:write", "tool:write"}) || got.SuperAdmin {
		t.Errorf("got %+v", got)
	}
	if !slices.Equal(s.askedFor, []string{"member"}) {
		t.Errorf("roles looked up = %v, want the caller's own", s.askedFor)
	}
}

// The role is the one in this team. Somebody who is an admin elsewhere and a
// member here holds a member's permissions here.
func TestPermissionsAreForTheTeamInThePath(t *testing.T) {
	t.Parallel()

	here, elsewhere := uuid.New(), uuid.New()
	u := memberOf(here, "member")
	u.Teams = append(u.Teams, auth.Membership{TeamID: elsewhere, Name: "other", Role: "admin"})
	s := &fakeStore{actions: map[string][]string{"member": {"skill:write"}, "admin": {"membership:write"}}}

	got := permissionsOf(t, call(t, s, &fakeAuthz{}, u, http.MethodGet, "/teams/"+here.String()+"/permissions", ""))
	if !slices.Equal(got.Actions, []string{"skill:write"}) {
		t.Errorf("actions = %v, want the member role's", got.Actions)
	}
}

// A super admin may do everything in every team. The flag says so, and a
// super admin who is not a member holds no role here, so lists nothing.
func TestASuperAdminIsSaidToBeOne(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{actions: map[string][]string{"member": {"skill:write"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+teamID.String()+"/permissions", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	got := permissionsOf(t, rec)
	if !got.SuperAdmin || len(got.Actions) != 0 {
		t.Errorf("got %+v", got)
	}
	if len(s.askedFor) != 0 {
		t.Errorf("a role was looked up for somebody with none here: %v", s.askedFor)
	}
	// An empty list, not null: a client reads it with .includes.
	if !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Errorf("body = %s", rec.Body)
	}
}

func TestARoleWithNoPermissionsListsNone(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	rec := call(t, &fakeStore{}, &fakeAuthz{}, memberOf(teamID, "viewer"), http.MethodGet, "/teams/"+teamID.String()+"/permissions", "")
	if !strings.Contains(rec.Body.String(), `"actions":[]`) {
		t.Errorf("body = %s", rec.Body)
	}
}

// A team you do not belong to is not confirmed to exist, here as on every
// member route.
func TestPermissionsOfAnotherTeamAreNotFound(t *testing.T) {
	t.Parallel()

	s := &fakeStore{actions: map[string][]string{"member": {"skill:write"}}}
	rec := call(t, s, &fakeAuthz{}, memberOf(uuid.New(), "member"), http.MethodGet, "/teams/"+uuid.NewString()+"/permissions", "")
	if rec.Code != http.StatusNotFound || len(s.askedFor) != 0 {
		t.Errorf("status = %d, roles looked up = %v", rec.Code, s.askedFor)
	}
}

func TestPermissionsThatCannotBeReadAreAnError(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	s := &fakeStore{err: errors.New("the database went away")}
	rec := call(t, s, &fakeAuthz{}, memberOf(teamID, "member"), http.MethodGet, "/teams/"+teamID.String()+"/permissions", "")
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "database") {
		t.Errorf("status = %d, body = %s", rec.Code, rec.Body)
	}
}

// --- Deleting and restoring a team ---------------------------------------

// Not the default week, so a handler that hardcodes 168h fails.
const testPurgeAfter = 72 * time.Hour

// deletedAt is when every team the fake deletes was deleted.
var deletedAt = time.Date(2026, 11, 1, 9, 30, 0, 0, time.UTC)

func deletedTeam(id uuid.UUID, name string) db.Team {
	at := deletedAt
	return db.Team{ID: id, Name: name, CreatedAt: time.Unix(100, 0), DeletedAt: &at}
}

// lifecycle is the wire shape of a team with its two dates, decoded here
// rather than through team so these tests say what the client receives.
type lifecycle struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	DeletedAt *time.Time `json:"deleted_at"`
	PurgeAt   *time.Time `json:"purge_at"`
}

func decodeLifecycle(t *testing.T, rec *httptest.ResponseRecorder) lifecycle {
	t.Helper()

	var got lifecycle
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a team: %v (%s)", err, rec.Body)
	}
	return got
}

func lifecyclePage(t *testing.T, rec *httptest.ResponseRecorder) api.Page[lifecycle] {
	t.Helper()

	var got api.Page[lifecycle]
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not a page of teams: %v (%s)", err, rec.Body)
	}
	return got
}

func errorBody(rec *httptest.ResponseRecorder) string {
	return strings.TrimSpace(rec.Body.String())
}

// --- DELETE /teams/{id} ---------------------------------------------------

func TestDeleteMarksTheTeamDeleted(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+id.String(), "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204: %s", rec.Code, rec.Body)
	}
	if !slices.Equal(s.softDeleted, []uuid.UUID{id}) {
		t.Errorf("soft deleted %v, want [%s]", s.softDeleted, id)
	}
	if rec.Body.Len() != 0 {
		t.Errorf("a 204 carries a body: %q", rec.Body)
	}
}

// Deleting is platform-scoped, like creating. A team's own admin may not
// delete it in this slice.
func TestDeleteIsRefusedToEveryoneElse(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	for name, u := range map[string]*auth.User{
		"an outsider":          outsider(),
		"the team's own admin": memberOf(id, "admin"),
		"a member of it":       memberOf(id, "member"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
			rec := call(t, s, &fakeAuthz{allowed: true}, u, http.MethodDelete, "/teams/"+id.String(), "")

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
			if len(s.calls) != 0 {
				t.Errorf("the store was reached anyway: %v", s.calls)
			}
		})
	}
}

// A repeat must not move the purge date: if it did, calling delete again
// every few days would postpone an erasure for ever.
func TestDeletingADeletedTeamKeepsItsPurgeDate(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}

	for i := range 2 {
		rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+id.String(), "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("delete %d: status = %d, want 204: %s", i+1, rec.Code, rec.Body)
		}
	}
	if len(s.softDeleted) != 1 {
		t.Errorf("the team was marked deleted %d times, want once", len(s.softDeleted))
	}
	if got := s.teams[0].DeletedAt; got == nil || !got.Equal(deletedAt) {
		t.Errorf("deleted_at = %v, want the first delete's %v", got, deletedAt)
	}
}

func TestDeleteOfAMissingTeamIsNotFound(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+uuid.NewString(), "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
}

// A delete refuses work in progress rather than cancelling it.
func TestDeleteOfATeamWithRunsInProgressIsAConflict(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}, liveRuns: map[uuid.UUID]bool{id: true}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+id.String(), "")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	if got := errorBody(rec); got != "the team has runs in progress" {
		t.Errorf("body = %q, want %q", got, "the team has runs in progress")
	}
	if s.teams[0].DeletedAt != nil {
		t.Error("the team was deleted with runs in progress")
	}
}

// The update decides; a read only explains a refusal. A read taken first
// could be stale by the time the update runs, and answer 204 for a team a
// run has just started in.
func TestDeleteReadsTheTeamOnlyAfterTheUpdate(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	for name, s := range map[string]*fakeStore{
		"a live team":           {teams: []db.Team{{ID: id, Name: "platform"}}},
		"a deleted team":        {teams: []db.Team{deletedTeam(id, "platform")}},
		"a missing team":        {},
		"a team with live runs": {teams: []db.Team{{ID: id, Name: "platform"}}, liveRuns: map[uuid.UUID]bool{id: true}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+id.String(), "")

			if len(s.calls) == 0 || s.calls[0] != "SoftDeleteTeam" {
				t.Errorf("calls = %v, want SoftDeleteTeam first", s.calls)
			}
		})
	}
}

func TestDeleteRejectsAMalformedID(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/not-a-uuid", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(s.calls) != 0 {
		t.Errorf("the store was reached with a malformed id: %v", s.calls)
	}
}

func TestDeleteReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	s := &fakeStore{err: errors.New("connection reset")}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodDelete, "/teams/"+uuid.NewString(), "")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection reset") {
		t.Errorf("the store's error reached the caller: %s", rec.Body)
	}
}

// --- POST /teams/{id}/restore ---------------------------------------------

func TestRestoreBringsADeletedTeamBack(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if !slices.Equal(s.restored, []uuid.UUID{id}) {
		t.Errorf("restored %v, want [%s]", s.restored, id)
	}
	got := decodeLifecycle(t, rec)
	if got.ID != id || got.Name != "platform" {
		t.Errorf("team = %+v, want %s platform", got, id)
	}
	if got.DeletedAt != nil || got.PurgeAt != nil {
		t.Errorf("a restored team still carries deletion dates: %s", rec.Body)
	}
}

// Restoring a live team answers with the team and touches nothing: there is
// nothing to restore, and a write would only move updated_at.
func TestRestoringALiveTeamWritesNothing(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if slices.Contains(s.calls, "RestoreTeam") {
		t.Errorf("a live team was written to: %v", s.calls)
	}
	if got := decodeLifecycle(t, rec); got.ID != id || got.Name != "platform" {
		t.Errorf("team = %+v, want %s platform", got, id)
	}
}

func TestRestoreIsRefusedToEveryoneElse(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	for name, u := range map[string]*auth.User{
		"an outsider":          outsider(),
		"the team's own admin": memberOf(id, "admin"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}}
			rec := call(t, s, &fakeAuthz{allowed: true}, u, http.MethodPost, "/teams/"+id.String()+"/restore", "")

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want 403", rec.Code)
			}
			if len(s.calls) != 0 {
				t.Errorf("the store was reached anyway: %v", s.calls)
			}
		})
	}
}

func TestRestoreOfAMissingTeamIsNotFound(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+uuid.NewString()+"/restore", "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
}

// A purge tick can land between the handler's read and its write. The team
// is gone, which is a 404, not a 500.
func TestRestoreOfATeamPurgedMeanwhileIsNotFound(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}, purgedOnRestore: true}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
}

// A deleted team's name is free at once, so a new team may hold it by the
// time the old one is restored. The old one stays deleted.
func TestRestoreWhenANewTeamHasTheNameIsAConflict(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{
		teams:      []db.Team{deletedTeam(id, "platform")},
		restoreErr: pgErr(codeUniqueViolation, "teams_live_name_key"),
	}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	if got := errorBody(rec); got != "a team with that name already exists" {
		t.Errorf("body = %q, want %q", got, "a team with that name already exists")
	}
	if s.teams[0].DeletedAt == nil {
		t.Error("the team was restored anyway")
	}
}

// A team one of whose bots another team connected while it was deleted is
// not restored: the two would share one webhook. It stays deleted.
func TestRestoreWhenABotIsConnectedElsewhereIsAConflict(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}, restoreErr: fmt.Errorf("restore: %w", store.ErrBotTaken)}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	if got := errorBody(rec); !strings.HasPrefix(got, "a bot of this team is connected in another team now") {
		t.Errorf("body = %q, want it to say a bot is connected elsewhere", got)
	}
	if s.teams[0].DeletedAt == nil {
		t.Error("the team was restored anyway")
	}
}

func TestRestoreReportsAStoreFailureAsInternal(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}, restoreErr: errors.New("connection reset")}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/"+id.String()+"/restore", "")

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "connection reset") {
		t.Errorf("the store's error reached the caller: %s", rec.Body)
	}
}

func TestRestoreRejectsAMalformedID(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodPost, "/teams/not-a-uuid/restore", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if len(s.calls) != 0 {
		t.Errorf("the store was reached with a malformed id: %v", s.calls)
	}
}

// --- Reading a deleted team -----------------------------------------------

// purge_at is computed from the setting, never stored, so it moves when the
// setting does.
func TestGetShowsASuperAdminWhenADeletedTeamIsPurged(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+id.String(), "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	got := decodeLifecycle(t, rec)
	if got.DeletedAt == nil || !got.DeletedAt.Equal(deletedAt) {
		t.Errorf("deleted_at = %v, want %v", got.DeletedAt, deletedAt)
	}
	if want := deletedAt.Add(testPurgeAfter); got.PurgeAt == nil || !got.PurgeAt.Equal(want) {
		t.Errorf("purge_at = %v, want %v", got.PurgeAt, want)
	}
}

// The guard already hides it in production, because memberships leave a
// deleted team out. This is the handler not relying on that alone.
func TestGetHidesADeletedTeamFromItsMembers(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(id, "platform")}}
	rec := call(t, s, &fakeAuthz{}, memberOf(id, "admin"), http.MethodGet, "/teams/"+id.String(), "")

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404: %s", rec.Code, rec.Body)
	}
}

func TestALiveTeamCarriesNoDeletionDates(t *testing.T) {
	t.Parallel()

	id := uuid.New()
	s := &fakeStore{teams: []db.Team{{ID: id, Name: "platform"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams/"+id.String(), "")

	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("body is not an object: %v", err)
	}
	for _, key := range []string{"deleted_at", "purge_at"} {
		if _, present := got[key]; present {
			t.Errorf("%s is present on a live team: %s", key, rec.Body)
		}
	}
}

// --- GET /teams?deleted=true ----------------------------------------------

func TestListDeletedGivesASuperAdminOnlyDeletedTeams(t *testing.T) {
	t.Parallel()

	gone := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(gone, "gone"), {ID: uuid.New(), Name: "live"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?deleted=true", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	page := lifecyclePage(t, rec)
	if len(page.Items) != 1 || page.Items[0].ID != gone {
		t.Fatalf("items = %+v, want only the deleted team", page.Items)
	}
	if want := deletedAt.Add(testPurgeAfter); page.Items[0].PurgeAt == nil || !page.Items[0].PurgeAt.Equal(want) {
		t.Errorf("purge_at = %v, want %v", page.Items[0].PurgeAt, want)
	}
	if len(s.teamArgs) != 0 {
		t.Error("the live list was asked as well")
	}
}

func TestListDeletedPagesThroughEveryDeletedTeamExactlyOnce(t *testing.T) {
	t.Parallel()

	all := makeTeams(7)
	var deleted []uuid.UUID
	for i := range all {
		if i%3 != 0 {
			at := deletedAt
			all[i].DeletedAt = &at
			deleted = append(deleted, all[i].ID)
		}
	}
	s := &fakeStore{teams: all}

	seen := map[uuid.UUID]int{}
	path := "/teams?deleted=true&limit=2"
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging did not terminate")
		}

		rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", rec.Code, rec.Body)
		}
		page := lifecyclePage(t, rec)
		for _, tm := range page.Items {
			seen[tm.ID]++
		}
		if page.NextCursor == nil {
			break
		}
		path = "/teams?deleted=true&limit=2&cursor=" + *page.NextCursor
	}

	if len(seen) != len(deleted) {
		t.Errorf("saw %d distinct teams, want the %d deleted ones", len(seen), len(deleted))
	}
	for _, id := range deleted {
		if seen[id] != 1 {
			t.Errorf("deleted team %s appeared %d times", id, seen[id])
		}
	}
	if len(s.teamArgs) != 0 {
		t.Error("a page was read from the live list")
	}
}

// Everyone else's list is their memberships, which never include a deleted
// team. The parameter changes nothing for them.
func TestListDeletedIsIgnoredForEveryoneElse(t *testing.T) {
	t.Parallel()

	mine := uuid.New()
	s := &fakeStore{
		teams:     []db.Team{deletedTeam(uuid.New(), "gone")},
		userTeams: []db.ListUserTeamsRow{{ID: mine, Name: "platform", Role: "admin"}},
	}
	rec := call(t, s, &fakeAuthz{}, memberOf(mine, "admin"), http.MethodGet, "/teams?deleted=true", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if page := teamsPage(t, rec); len(page.Items) != 1 || page.Items[0].ID != mine {
		t.Errorf("items = %+v, want only their own team", page.Items)
	}
	if len(s.deletedArgs) != 0 {
		t.Error("the deleted list was read for a non-admin")
	}
}

func TestListLeavesDeletedTeamsOutByDefault(t *testing.T) {
	t.Parallel()

	live := uuid.New()
	s := &fakeStore{teams: []db.Team{deletedTeam(uuid.New(), "gone"), {ID: live, Name: "live"}}}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams", "")

	if page := teamsPage(t, rec); len(page.Items) != 1 || page.Items[0].ID != live {
		t.Errorf("items = %+v, want only the live team", page.Items)
	}
	if len(s.deletedArgs) != 0 {
		t.Error("the deleted list was read without being asked for")
	}
}

func TestListRejectsADeletedThatIsNotABoolean(t *testing.T) {
	t.Parallel()

	s := &fakeStore{}
	rec := call(t, s, &fakeAuthz{super: true}, outsider(), http.MethodGet, "/teams?deleted=maybe", "")

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
	if len(s.teamArgs) != 0 || len(s.deletedArgs) != 0 {
		t.Error("a list was read with a malformed parameter")
	}
}

// liveTeams answers that no team is deleted. The guard's read-only rule for a
// deleted team is tested once, in internal/api; here it must not get in the way.
type liveTeams struct{}

func (liveTeams) TeamDeleted(context.Context, uuid.UUID) (bool, error) { return false, nil }
