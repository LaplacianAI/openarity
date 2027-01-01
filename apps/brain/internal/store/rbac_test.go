package store

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// rbac.json is the product's defaults, not the last word: an enterprise
// composing its own roles in a dashboard has to survive every deploy. These
// tests hold the four rules that makes true — permissions upserted, only the
// roles named in the file touched, routes replaced wholesale, and the whole
// load atomic.

// scalar reads a single value, so a test can assert on a count without three
// lines of Scan.
func scalar[T any](t *testing.T, s *Store, sql string, args ...any) T {
	t.Helper()

	var v T
	if err := s.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("query %.60s…: %v", sql, err)
	}
	return v
}

// deref is a string a pointer holds, or <nil>, for a failure message.
func deref(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// aDay is how far back, as an interval, a test puts a session it wants to
// see moved.
const aDay = "1 day"

// nearlyADay is how far forward a session put aDay back must come to count as
// moved to now. It is an hour short of aDay, so the gap between the
// database's clock and the statements that read it cannot fail the test.
const nearlyADay = 23 * time.Hour

// backdateSession moves a session's last_message_at back by an interval on
// the database's clock, as backdateMessage does a message, and returns it as
// the database holds it, so a test compares on one clock.
func backdateSession(t *testing.T, s *Store, id uuid.UUID, by string) time.Time {
	t.Helper()
	return scalar[time.Time](t, s,
		`UPDATE sessions SET last_message_at = now() - $2::interval WHERE id = $1 RETURNING last_message_at`, id, by)
}

func grantsOf(t *testing.T, s *Store, role string) []string {
	t.Helper()

	got, err := s.ListRolePermissions(t.Context(), role)
	if err != nil {
		t.Fatalf("ListRolePermissions(%s): %v", role, err)
	}
	slices.Sort(got)
	return got
}

// withRoutes edits the embedded file for a test that needs a shape the real
// one does not have. Parsing and re-encoding rather than hand-writing JSON
// keeps these tests honest about the format the loader actually reads.
func withRoutes(t *testing.T, edit func(*rbacFile)) []byte {
	t.Helper()

	var f rbacFile
	if err := json.Unmarshal(rbacJSON, &f); err != nil {
		t.Fatalf("unmarshal rbac.json: %v", err)
	}
	edit(&f)

	data, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// The file is the input to everything below, so a bad edit should fail here
// with a sentence rather than downstream as a foreign key violation.
func TestTheShippedFileIsValid(t *testing.T) {
	if _, err := parseRBAC(rbacJSON); err != nil {
		t.Fatalf("rbac.json: %v", err)
	}
}

func TestEveryPermissionCarriesADescription(t *testing.T) {
	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	for _, p := range f.Permissions {
		if strings.TrimSpace(p.Description) == "" {
			t.Errorf("%q has no description — a dashboard would show the name", p.Name)
		}
	}
}

// A route naming a permission the file does not define would require something
// nobody can hold, which reads as "forbidden" to everybody.
func TestARouteMayNotNameAnUnknownPermission(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		p := "no:such"
		f.Routes = append(f.Routes, rbacRoute{
			Method: "GET", Path: "/nowhere", Permission: &p, Scope: "team",
		})
	})

	_, err := parseRBAC(data)
	if err == nil {
		t.Fatal("accepted a route requiring a permission that is not defined")
	}
	if !strings.Contains(err.Error(), "no:such") {
		t.Errorf("error does not name the permission: %v", err)
	}
}

func TestARoleMayNotGrantAnUnknownPermission(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		f.Roles[0].Permissions = append(f.Roles[0].Permissions, "report:read")
	})

	_, err := parseRBAC(data)
	if err == nil {
		t.Fatal("accepted a grant of a permission that is not defined")
	}
	if !strings.Contains(err.Error(), "report:read") {
		t.Errorf("error does not name the permission: %v", err)
	}
}

func TestAScopeOutsideTheFiveIsRejected(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		f.Routes = append(f.Routes, rbacRoute{
			Method: "GET", Path: "/nowhere", Scope: "everywhere",
		})
	})

	_, err := parseRBAC(data)
	if err == nil {
		t.Fatal("accepted a scope that maps to no check")
	}
	if !strings.Contains(err.Error(), "everywhere") {
		t.Errorf("error does not name the scope: %v", err)
	}
}

// The two halves have to agree. A team-scoped route with no permission checks
// nothing at all, and it is the worst shape available because the row exists,
// so the startup check is satisfied.
func TestATeamScopedRouteWithoutAPermissionIsRejected(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		f.Routes = append(f.Routes, rbacRoute{
			Method: "GET", Path: "/nowhere", Scope: "team",
		})
	})

	if _, err := parseRBAC(data); err == nil {
		t.Fatal("a team-scoped route was accepted with no permission")
	}
}

func TestAMembershipRouteWithAPermissionIsRejected(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		p := "user:read"
		f.Routes = append(f.Routes, rbacRoute{
			Method: "GET", Path: "/nowhere", Permission: &p, Scope: "member",
		})
	})

	if _, err := parseRBAC(data); err == nil {
		t.Fatal("a member-scoped route named a permission that is never checked")
	}
}

func TestTheSameRouteTwiceIsRejected(t *testing.T) {
	data := withRoutes(t, func(f *rbacFile) {
		f.Routes = append(f.Routes, f.Routes[0])
	})

	_, err := parseRBAC(data)
	if err == nil {
		t.Fatal("accepted the same method and path twice")
	}
	if !strings.Contains(err.Error(), "/teams") {
		t.Errorf("error does not name the route: %v", err)
	}
}

// Malformed JSON must not read as an empty file — that would clear every route
// and leave the startup check to refuse to start for a reason that is nowhere
// near the real one.
func TestMalformedJSONIsAnError(t *testing.T) {
	if _, err := parseRBAC([]byte("{")); err == nil {
		t.Fatal("accepted malformed JSON")
	}
}

// Migrate applies the schema and the file together. Anything less means a
// deployment that migrated but has no route mapping, which the startup check
// reports as a missing route rather than a load that never ran.
func TestMigrateLoadsTheFile(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	if n := scalar[int](t, s, `SELECT count(*) FROM route_permissions`); n != len(f.Routes) {
		t.Errorf("route_permissions has %d rows, rbac.json has %d routes", n, len(f.Routes))
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM permissions`); n < len(f.Permissions) {
		t.Errorf("permissions has %d rows, rbac.json defines %d", n, len(f.Permissions))
	}
}

func TestARouteIsLoadedWithItsScopeAndPermission(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	scope := scalar[string](t, s,
		`SELECT scope FROM route_permissions WHERE method = 'GET' AND path = '/users'`)
	if scope != "any_team" {
		t.Errorf("GET /users scope = %q, want any_team", scope)
	}

	perm := scalar[string](t, s,
		`SELECT permission FROM route_permissions WHERE method = 'GET' AND path = '/users'`)
	if perm != "user:read" {
		t.Errorf("GET /users permission = %q, want user:read", perm)
	}
}

// A route needing no permission stores null rather than an empty string, so
// "requires nothing" and "requires a permission named ”" stay distinct.
func TestARouteThatNeedsNoPermissionStoresNull(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	null := scalar[bool](t, s,
		`SELECT permission IS NULL FROM route_permissions WHERE method = 'GET' AND path = '/whoami'`)
	if !null {
		t.Error("GET /whoami stored a permission")
	}
}

// Every boot runs this. A second load that changes anything means restarting
// the brain is a write, and two brains booting together would fight.
func TestLoadingTwiceChangesNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	before := snapshot(t, s)
	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("second load: %v", err)
	}
	if after := snapshot(t, s); after != before {
		t.Errorf("a second load changed the tables:\n%s\nwant\n%s", after, before)
	}
}

// snapshot reduces the three tables to a comparable string, so an idempotency
// failure reports what moved rather than "not equal".
func snapshot(t *testing.T, s *Store) string {
	t.Helper()

	return scalar[string](t, s, `
		SELECT
			(SELECT coalesce(string_agg(name || '=' || description, ',' ORDER BY name), '') FROM permissions)
			|| ' | ' ||
			(SELECT coalesce(string_agg(role || ':' || action, ',' ORDER BY role, action), '') FROM role_permissions)
			|| ' | ' ||
			(SELECT coalesce(string_agg(method || path || coalesce(permission, '-') || scope, ',' ORDER BY method, path), '') FROM route_permissions)`)
}

func TestADescriptionEditedInTheDatabaseIsRestored(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	exec(t, s, `UPDATE permissions SET description = 'nonsense' WHERE name = 'user:read'`)

	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}

	got := scalar[string](t, s, `SELECT description FROM permissions WHERE name = 'user:read'`)
	if got == "nonsense" || got == "" {
		t.Errorf("description = %q, want the one from rbac.json", got)
	}
}

// A permission the file no longer mentions stays. An enterprise may have
// granted it, and the foreign key would refuse the delete anyway — so the
// loader must not try and fail the whole load.
func TestAPermissionTheFileDoesNotMentionSurvives(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	exec(t, s, `INSERT INTO permissions (name, description) VALUES ('report:read', 'Read reports')`)

	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}

	if n := scalar[int](t, s, `SELECT count(*) FROM permissions WHERE name = 'report:read'`); n != 1 {
		t.Error("the loader deleted a permission it did not create")
	}
}

// The roles the product ships are its own: a grant added by hand is not a
// customisation, it is drift, and the file is what says what admin means.
func TestARoleInTheFileGetsExactlyTheGrantsItLists(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	exec(t, s, `INSERT INTO permissions (name) VALUES ('report:read')`)
	exec(t, s, `INSERT INTO role_permissions (role, action) VALUES ('member', 'report:read')`)
	exec(t, s, `DELETE FROM role_permissions WHERE role = 'member' AND action = 'tool:write'`)

	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}

	want := []string{
		"agent:write", "approval:read", "approval:self", "memory:read", "memory:write", "run:write",
		"schedule:read", "schedule:write", "skill:write", "tool:use", "tool:write",
	}
	if got := grantsOf(t, s, "member"); !slices.Equal(got, want) {
		t.Errorf("member grants = %v, want %v", got, want)
	}
}

// And the other half of the same rule: a role the file never names belongs to
// whoever made it. Rewriting it would undo an enterprise's own work on every
// deploy, which is the failure this whole design exists to avoid.
func TestARoleTheFileDoesNotNameIsUntouched(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	exec(t, s, `INSERT INTO roles (name, description) VALUES ('auditor', 'Reads everything')`)
	exec(t, s, `INSERT INTO role_permissions (role, action) VALUES ('auditor', 'user:read')`)

	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}

	if got := grantsOf(t, s, "auditor"); !slices.Equal(got, []string{"user:read"}) {
		t.Errorf("auditor grants = %v, want [user:read]", got)
	}

	desc := scalar[string](t, s, `SELECT description FROM roles WHERE name = 'auditor'`)
	if desc != "Reads everything" {
		t.Errorf("auditor description = %q, want the operator's", desc)
	}
}

// Routes come from code, so a row for a route the mux no longer serves is
// stale rather than somebody's configuration. Left behind, it would satisfy
// the startup check for a route that does not exist and hide the removal.
func TestAStaleRouteIsRemoved(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	exec(t, s, `
		INSERT INTO route_permissions (method, path, permission, scope)
		VALUES ('GET', '/removed-last-release', 'user:read', 'any_team')`)

	if err := s.LoadRBAC(t.Context()); err != nil {
		t.Fatalf("LoadRBAC: %v", err)
	}

	n := scalar[int](t, s,
		`SELECT count(*) FROM route_permissions WHERE path = '/removed-last-release'`)
	if n != 0 {
		t.Error("a route the file no longer maps survived the load")
	}
}

// Half a load is worse than none: permissions and grants applied without the
// routes leaves the mapping from the previous release guarding the new one.
func TestAFailedLoadChangesNothing(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	// Make the last step of the load fail, after the permissions and grants
	// have already been written inside the transaction.
	exec(t, s, `ALTER TABLE route_permissions RENAME TO route_permissions_moved`)
	exec(t, s, `DELETE FROM role_permissions WHERE role = 'admin' AND action = 'user:read'`)

	if err := s.LoadRBAC(t.Context()); err == nil {
		t.Fatal("LoadRBAC succeeded with no route_permissions table")
	}

	if got := grantsOf(t, s, "admin"); slices.Contains(got, "user:read") {
		t.Errorf("the grant was committed despite the failure: %v", got)
	}
}

// The loader reports the file it could not apply. Without this the operator
// sees a foreign key violation and has to guess which of three inputs it came
// from.
func TestLoadRejectsAFileItCannotParse(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	err := s.loadRBAC(t.Context(), []byte(`{"permissions": [`))
	if err == nil {
		t.Fatal("loaded a file that does not parse")
	}
	if !strings.Contains(err.Error(), "rbac") {
		t.Errorf("error does not say what failed to load: %v", err)
	}
}

// A route requiring a permission no shipped role holds is a route nobody can
// reach in a fresh deployment. Nothing fails, nothing logs — every request
// simply gets a 403, and the cause is three files away. This is the test that
// replaced the one asking whether every Go constant was granted; the file is
// the vocabulary now, so the file is what gets checked.
func TestEveryPermissionARouteRequiresIsHeldBySomeRole(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	for _, rt := range f.Routes {
		if rt.Permission == nil {
			continue
		}

		holders := scalar[int](t, s,
			`SELECT count(*) FROM role_permissions WHERE action = $1`, *rt.Permission)
		if holders == 0 {
			t.Errorf("%s %s requires %q, which no role holds — the route is unreachable",
				rt.Method, rt.Path, *rt.Permission)
		}
	}
}

// admin is "full access within a team". A permission it does not hold is
// either a mistake in the file or a sign the description is no longer true,
// and both are worth failing over.
func TestAdminHoldsEveryPermissionTheFileDefines(t *testing.T) {
	t.Parallel()

	s := queryStore(t)

	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	granted := grantsOf(t, s, "admin")
	for _, p := range f.Permissions {
		if !slices.Contains(granted, p.Name) {
			t.Errorf("admin does not hold %q", p.Name)
		}
	}
}

// The waiting queue is a stranger's text, shown only to an audience that can
// act on it. A shipped role that could read the queue and not approve anyone
// would be shown names it can do nothing about, which is the exposure the
// permission exists to avoid.
func TestEveryRoleThatReadsTheQueueCanActOnIt(t *testing.T) {
	t.Parallel()

	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}
	for _, r := range f.Roles {
		if slices.Contains(r.Permissions, "channel:read") && !slices.Contains(r.Permissions, "sender:approve") {
			t.Errorf("%s may read the waiting senders and may not approve one", r.Name)
		}
	}
}

// The mapping itself, pinned. Every other test here checks that the file is
// internally consistent and that the loader applies it faithfully — none of
// them would notice a route being given the wrong scope, which is the change
// most likely to be both quiet and serious.
//
// any_team on a route with {id} in it is the specific mistake this catches: an
// admin of one team passes it, so it would grant them every team.
func TestTheRouteMappingIsWhatWeIntend(t *testing.T) {
	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	want := map[string]string{
		"POST /teams":                         "super_admin",
		"GET /teams":                          "authenticated",
		"GET /teams/{id}":                     "member",
		"DELETE /teams/{id}":                  "super_admin",
		"POST /teams/{id}/restore":            "super_admin",
		"GET /teams/{id}/members":             "member",
		"POST /teams/{id}/members":            "team membership:write",
		"DELETE /teams/{id}/members/{userID}": "team membership:write",
		// A role changes in place; only an admin holds membership:write.
		"PATCH /teams/{id}/members/{userID}": "team membership:write",

		// Listing is `member` and not `team channel:read`: a channel id is
		// the routing key in its own hook URL, not a secret, and everyone in
		// the team needs to see which channels exist. Connecting one is an
		// admin act, so writes carry a permission.
		"GET /teams/{id}/channels":                "member",
		"POST /teams/{id}/channels":               "team channel:write",
		"PATCH /teams/{id}/channels/{channelID}":  "team channel:write",
		"DELETE /teams/{id}/channels/{channelID}": "team channel:write",

		// A channel's bots are listed as its channels are; adding, changing
		// and removing one is connecting part of a channel.
		"GET /teams/{id}/channels/{channelID}/bots":            "member",
		"POST /teams/{id}/channels/{channelID}/bots":           "team channel:write",
		"GET /teams/{id}/channels/{channelID}/bots/{botID}":    "member",
		"PATCH /teams/{id}/channels/{channelID}/bots/{botID}":  "team channel:write",
		"DELETE /teams/{id}/channels/{channelID}/bots/{botID}": "team channel:write",

		// Pairing links a phone to the channel, and the QR or code it shows is
		// what lets a phone link: whoever reads it can make the bot their own
		// number. So reading it is channel:write too, not channel:read.
		"POST /teams/{id}/channels/{channelID}/pairing": "team channel:write",
		"GET /teams/{id}/channels/{channelID}/pairing":  "team channel:write",

		// Senders have permissions of their own, apart from channel:write.
		// Approving a stranger lets them instruct an agent as a named user,
		// which an approver may do without being trusted to rewire the
		// channel and its signing secret. The reads are channel:read rather
		// than member-wide: the pending queue is attacker-controlled text —
		// anyone who finds the hook URL can put fifty display names of their
		// choosing in front of whoever reads it — so it goes to the smallest
		// audience that can act on it. Every shipped role with channel:read
		// also holds sender:approve; rbac_test asserts the pairing.
		"GET /teams/{id}/channels/{channelID}/senders/pending": "team channel:read",
		"GET /teams/{id}/channels/{channelID}/senders":         "team channel:read",
		"POST /teams/{id}/channels/{channelID}/senders":        "team sender:approve",
		"DELETE /teams/{id}/channels/{channelID}/senders":      "team sender:approve",
		// Linking a device is talking to the agents from it. Its owner lists
		// and signs out their own, so both are a member's; the handler shows
		// everyone's to who may change the channel.
		"POST /teams/{id}/channels/{channelID}/devices":              "team run:write",
		"GET /teams/{id}/channels/{channelID}/devices":               "member",
		"DELETE /teams/{id}/channels/{channelID}/devices/{deviceID}": "member",
		"GET /me/device-channels":                                    "authenticated",
		// Every channel's queue as one: the same strangers' text, so the
		// same audience as each channel's.
		"GET /teams/{id}/senders/pending": "team channel:read",
		// A team's people carry their accounts, phone numbers among them:
		// read as a channel's senders are.
		"GET /teams/{id}/people": "team channel:read",
		// Which chats there are and who is in them is what conversations say.
		"GET /teams/{id}/chats/people": "team session:read_all",

		// Reading is `member`, unlike the sender routes above. A session is
		// the conversation the team is already having in the provider — the
		// same words, in a second place. Requiring channel:write would mean
		// an admin reads every conversation on everybody else's behalf.
		"GET /teams/{id}/channels/{channelID}/sessions": "member",
		"GET /teams/{id}/sessions":                      "member",
		"GET /teams/{id}/sessions/{sessionID}":          "member",
		"GET /teams/{id}/sessions/{sessionID}/messages": "member",
		// What a person asked in a conversation, and what each run did: the
		// session's own visibility rule decides, as it does for its messages.
		"GET /teams/{id}/sessions/{sessionID}/runs":   "member",
		"GET /teams/{id}/sessions/{sessionID}/chains": "member",
		// Following a conversation is reading it, under the same rule.
		"GET /teams/{id}/sessions/{sessionID}/events": "member",
		// Anyone who reads the conversation sees an app's page; only its
		// person, with run:write, acts through it (checked by the handler).
		"GET /teams/{id}/sessions/{sessionID}/apps/{ref}/page":   "member",
		"POST /teams/{id}/sessions/{sessionID}/apps/{ref}/calls": "team run:write",
		// Saying something on the dashboard asks the hub, so it takes what
		// starting a run takes. Whose conversation it is, the handler decides:
		// only the person it is with writes in it.
		"POST /teams/{id}/sessions":                      "team run:write",
		"POST /teams/{id}/sessions/{sessionID}/messages": "team run:write",

		// Attachments are the session's, on purpose. There is deliberately no
		// attachment:read permission: a role holding one without session:read
		// could read the file sent in a private conversation it may not open.
		// Deriving the check from the session — the same `visible` the message
		// route uses — makes that combination unrepresentable rather than
		// merely unconfigured.
		"GET /teams/{id}/sessions/{sessionID}/attachments":                "member",
		"GET /teams/{id}/sessions/{sessionID}/attachments/{attachmentID}": "member",

		// Reading a skill is member-wide for the reason channels are: granting
		// one to an agent starts with seeing which exist. Writing one is a
		// member's job as well as an admin's — a skill is part of what an
		// agent is made of, and agent:write is already both of theirs.
		"GET /teams/{id}/skills":                           "member",
		"POST /teams/{id}/skills":                          "team skill:write",
		"GET /teams/{id}/skills/{skillID}":                 "member",
		"PUT /teams/{id}/skills/{skillID}":                 "team skill:write",
		"DELETE /teams/{id}/skills/{skillID}":              "team skill:write",
		"GET /teams/{id}/skills/{skillID}/files/{path...}": "member",
		"GET /teams/{id}/skills/builtin":                   "member",
		"POST /teams/{id}/skills/import":                   "team skill:write",
		"POST /teams/{id}/skills/{skillID}/sync":           "team skill:write",

		// Reading an agent is member-wide: it is what a member runs. Writing
		// one is agent:write, which both shipped roles hold.
		"GET /teams/{id}/agents":              "member",
		"POST /teams/{id}/agents":             "team agent:write",
		"GET /teams/{id}/agents/{agentID}":    "member",
		"PUT /teams/{id}/agents/{agentID}":    "team agent:write",
		"DELETE /teams/{id}/agents/{agentID}": "team agent:write",

		// A plan only reads, so it is member-wide. An apply writes servers,
		// skills and agents, each needing its own permission, which the
		// handler checks for what the plan writes: one permission on the route
		// would either let a blueprint write what its holder could not, or
		// refuse one that writes only what they can.
		"GET /teams/{id}/blueprint":                     "member",
		"GET /teams/{id}/proposals":                     "member",
		"GET /teams/{id}/proposals/{proposalID}":        "member",
		"POST /teams/{id}/proposals/{proposalID}/apply": "member",
		"POST /teams/{id}/blueprints/plan":              "member",
		"POST /teams/{id}/blueprints/apply":             "member",

		// The loops are the values an agent's pattern takes, so anyone who
		// can read an agent can read what its pattern may be.
		"GET /teams/{id}/loops": "member",

		// Reading a run is `member` because the handler applies the session
		// rule to the row: someone else's direct run is a 404 to everyone but
		// a moderator. Starting and cancelling one spend tokens, so they are
		// run:write.
		"GET /teams/{id}/runs":                 "member",
		"POST /teams/{id}/runs":                "team run:write",
		"GET /teams/{id}/runs/{runID}":         "member",
		"GET /teams/{id}/runs/{runID}/events":  "member",
		"POST /teams/{id}/runs/{runID}/cancel": "team run:write",
		// A person's word on an answer is something said in the team, as a
		// message is; reading your own on a session you may read is open.
		"PUT /teams/{id}/runs/{runID}/feedback":         "team run:write",
		"DELETE /teams/{id}/runs/{runID}/feedback":      "team run:write",
		"GET /teams/{id}/sessions/{sessionID}/feedback": "member",

		// Every member reads the settings: which model answers them and
		// whether search is on is not a secret, and the key never leaves the
		// secret store. Changing them is its own permission rather than
		// agent:write — choosing the model every message runs on is a cost
		// decision for the team, held by admin alone in what ships.
		"GET /teams/{id}/settings": "member",
		"PUT /teams/{id}/settings": "team team:settings",

		// A request quotes its call, so reading one is approval:read (no
		// guest); which ones a person sees follows their run. Answering
		// needs only approval:self: Decide refuses anyone who neither
		// decides the team's requests nor made this one. Approval settings,
		// rules, and believing a server's hints all loosen or tighten what
		// asks, so they are the team's settings.
		"GET /teams/{id}/approvals":                        "team approval:read",
		"GET /teams/{id}/approvals/{approvalID}":           "team approval:read",
		"POST /teams/{id}/approvals/{approvalID}/decision": "team approval:self",
		// Waiting proposals are narrowed to approvers in the handler.
		"GET /teams/{id}/improvements":                              "member",
		"GET /teams/{id}/improvements/passes":                       "team improvement:approve",
		"GET /teams/{id}/improvements/{proposalID}":                 "member",
		"GET /teams/{id}/improvements/{proposalID}/replays/{runID}": "member",
		"POST /teams/{id}/improvements/{proposalID}/decision":       "team improvement:approve",
		"GET /teams/{id}/approval-settings":                         "member",
		"PUT /teams/{id}/approval-settings":                         "team team:settings",
		"GET /teams/{id}/approval-rules":                            "member",
		"POST /teams/{id}/approval-rules":                           "team team:settings",
		"DELETE /teams/{id}/approval-rules/{ruleID}":                "team team:settings",
		// A person's own schedules: reading and changing them is the
		// member's; everyone's is schedule:manage, checked by the handler.
		"GET /teams/{id}/schedules":                          "team schedule:read",
		"POST /teams/{id}/schedules":                         "team schedule:write",
		"POST /teams/{id}/schedules/preview":                 "team schedule:read",
		"GET /teams/{id}/schedules/{scheduleID}":             "team schedule:read",
		"PATCH /teams/{id}/schedules/{scheduleID}":           "team schedule:write",
		"DELETE /teams/{id}/schedules/{scheduleID}":          "team schedule:write",
		"POST /teams/{id}/schedules/{scheduleID}/confirm":    "team schedule:write",
		"POST /teams/{id}/schedules/{scheduleID}/run":        "team schedule:write",
		"POST /teams/{id}/schedules/{scheduleID}/take-over":  "team schedule:manage",
		"GET /teams/{id}/schedules/{scheduleID}/fires":       "team schedule:read",
		"GET /teams/{id}/watchers":                           "team schedule:read",
		"POST /teams/{id}/watchers":                          "team schedule:write",
		"GET /teams/{id}/watchers/{watcherID}":               "team schedule:read",
		"PATCH /teams/{id}/watchers/{watcherID}":             "team schedule:write",
		"DELETE /teams/{id}/watchers/{watcherID}":            "team schedule:write",
		"POST /teams/{id}/watchers/{watcherID}/confirm":      "team schedule:write",
		"POST /teams/{id}/watchers/{watcherID}/run":          "team schedule:write",
		"POST /teams/{id}/watchers/{watcherID}/take-over":    "team schedule:manage",
		"POST /teams/{id}/watchers/{watcherID}/secret":       "team schedule:write",
		"GET /teams/{id}/watchers/{watcherID}/checks":        "team schedule:read",
		"GET /teams/{id}/scheduled/news":                     "team schedule:read",
		"POST /teams/{id}/scheduled/news/seen":               "team schedule:read",
		"GET /teams/{id}/schedule-targets":                   "team schedule:write",
		"GET /teams/{id}/schedule-settings":                  "member",
		"PUT /teams/{id}/schedule-settings":                  "team team:settings",
		"PUT /teams/{id}/mcp-servers/{serverID}/trust-hints": "team team:settings",
		// Who can use the team's servers and sandbox is for everyone in it to
		// see, a guest told they may not among them, and an admin's to set:
		// whoever edits servers could otherwise let themselves in.
		"GET /teams/{id}/access":                                 "member",
		"PUT /teams/{id}/access/sandbox":                         "team team:settings",
		"PUT /teams/{id}/access/servers/{serverID}":              "team team:settings",
		"PUT /teams/{id}/access/servers/{serverID}/tools/{tool}": "team team:settings",
		// A page is the server author's code beside the dashboard: the
		// team's setting, as trusting hints is.
		"PUT /teams/{id}/mcp-servers/{serverID}/apps": "team team:settings",

		// An MCP server is a tool source, so writing one is tool:write. Reading
		// is member-wide for the reason skills are: granting a server to an
		// agent starts with seeing which exist, and a row holds references,
		// never a secret.
		"GET /teams/{id}/mcp-servers":                  "member",
		"POST /teams/{id}/mcp-servers":                 "team tool:write",
		"GET /teams/{id}/mcp-servers/{serverID}":       "member",
		"PUT /teams/{id}/mcp-servers/{serverID}":       "team tool:write",
		"DELETE /teams/{id}/mcp-servers/{serverID}":    "team tool:write",
		"GET /teams/{id}/mcp-servers/{serverID}/tools": "member",
		// Reading what you may do, and what the graph holds, needs only to be in
		// the team: neither shows anything the member routes do not already.
		"GET /teams/{id}/permissions": "member",
		"GET /teams/{id}/graph":       "member",
		// The summary counts only what the caller could list, each count by
		// its list's rule, so being in the team is enough to read it.
		"GET /teams/{id}/summary": "member",
		// Discovery dials an address the team chose and rewrites what its
		// agents can call, so it is a write, not a read.
		"POST /teams/{id}/mcp-servers/{serverID}/discover": "team tool:write",
		// Beginning a sign-in is editing the server: whoever may change it may connect it.
		"DELETE /teams/{id}/mcp-servers/{serverID}/oauth":              "team tool:write",
		"POST /teams/{id}/mcp-servers/{serverID}/oauth/start":          "team tool:write",
		"DELETE /teams/{id}/mcp-servers/{serverID}/oauth/registration": "team tool:write",
		"PUT /teams/{id}/mcp-secrets/{name}":                           "team tool:write",

		// Reading memory takes memory:read and changing it memory:write; the
		// handler adds what a scope takes besides: agent:write for an agent's,
		// session:read_all for a group conversation's, to read it as well. A
		// person reads and deletes their own as any member, and writes it with
		// memory:write, which a guest does not hold.
		"GET /teams/{id}/memories":                     "team memory:read",
		"POST /teams/{id}/memories":                    "team memory:write",
		"GET /teams/{id}/memories/{memoryID}":          "team memory:read",
		"GET /teams/{id}/memories/{memoryID}/history":  "team memory:read",
		"PATCH /teams/{id}/memories/{memoryID}":        "team memory:write",
		"DELETE /teams/{id}/memories/{memoryID}":       "team memory:write",
		"POST /teams/{id}/memories/{memoryID}/restore": "team memory:write",
		"GET /teams/{id}/me/memories":                  "member",
		"POST /teams/{id}/me/memories":                 "team memory:write",
		"DELETE /teams/{id}/me/memories":               "member",
		"PATCH /teams/{id}/me/memories/{memoryID}":     "team memory:write",
		"DELETE /teams/{id}/me/memories/{memoryID}":    "member",

		// What was found in the caller's own private chats: theirs alone to see
		// and to turn down. Keeping one writes a memory, as adding one does.
		"GET /teams/{id}/me/memories/waiting":                      "member",
		"POST /teams/{id}/me/memories/waiting/{requestID}/keep":    "team memory:write",
		"POST /teams/{id}/me/memories/waiting/{requestID}/decline": "member",
		"GET /teams/{id}/me/memories/learning":                     "member",
		"PUT /teams/{id}/me/memories/learning":                     "member",

		"GET /users":  "any_team user:read",
		"GET /whoami": "authenticated",
		// Your own name, and only yours: the route takes no id.
		"PATCH /whoami": "authenticated",
	}

	got := make(map[string]string, len(f.Routes))
	for _, rt := range f.Routes {
		mapping := rt.Scope
		if rt.Permission != nil {
			mapping += " " + *rt.Permission
		}
		got[rt.Method+" "+rt.Path] = mapping
	}

	for route, mapping := range want {
		switch actual, mapped := got[route]; {
		case !mapped:
			t.Errorf("%s is no longer mapped", route)
		case actual != mapping:
			t.Errorf("%s is %q, want %q", route, actual, mapping)
		}
	}
	for route := range got {
		if _, expected := want[route]; !expected {
			t.Errorf("%s was added without a decision here", route)
		}
	}
}

// A route with a team in its path must never be any_team. The check above
// would catch it, but only for the eight routes named there — this one holds
// for every route added later.
func TestNoRouteWithATeamInItsPathIsAnyTeam(t *testing.T) {
	f, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatalf("rbac.json: %v", err)
	}

	for _, rt := range f.Routes {
		if rt.Scope == "any_team" && strings.Contains(rt.Path, "{id}") {
			t.Errorf("%s %s is any_team with a team in its path — an admin of "+
				"any one team would pass it, and so reach every team",
				rt.Method, rt.Path)
		}
	}
}
