package store

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// 20270102110000_who_can_use_tools.sql, and the version before.
const (
	whoCanUseTools       = 20270102110000
	beforeWhoCanUseTools = 20270102100000
)

// read scans the one value sql returns.
func read[T any](t *testing.T, s *Store, sql string, args ...any) (v T) {
	t.Helper()
	if err := s.pool.QueryRow(t.Context(), sql, args...).Scan(&v); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return v
}

// A team's servers become its members' as it comes, so a guest loses them and
// nobody else does: a role made by hand that may approve its own calls among
// them. Going back leaves nothing of it.
func TestWhoCanUseToolsComesAndGoes(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), beforeWhoCanUseTools); err != nil {
		t.Fatalf("UpTo(%d): %v", beforeWhoCanUseTools, err)
	}
	exec(t, s, `INSERT INTO permissions (name) VALUES ('approval:self'), ('run:write') ON CONFLICT DO NOTHING`)
	exec(t, s, `INSERT INTO roles (name) VALUES ('builder'), ('reader')`)
	exec(t, s, `INSERT INTO role_permissions (role, action) VALUES ('builder', 'approval:self'), ('reader', 'run:write')`)
	team := read[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('old') RETURNING id`)
	server := read[uuid.UUID](t, s, `INSERT INTO mcp_servers (team_id, name, url) VALUES ($1, 'mail', 'https://x.example/mcp') RETURNING id`, team)
	people := map[string]uuid.UUID{}
	for _, role := range []string{"builder", "reader"} {
		id := read[uuid.UUID](t, s, `INSERT INTO users (issuer, subject) VALUES ('dev', $1) RETURNING id`, role)
		exec(t, s, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, $3)`, team, id, role)
		people[role] = id
	}

	for range 2 {
		if _, err := p.UpTo(t.Context(), whoCanUseTools); err != nil {
			t.Fatalf("UpTo(%d): %v", whoCanUseTools, err)
		}
		if level := read[string](t, s, `SELECT used_by FROM mcp_servers WHERE id = $1`, server); level != "members" {
			t.Errorf("an old server is for %s, want members", level)
		}
		for role, want := range map[string]bool{"builder": true, "reader": false} {
			if may := read[bool](t, s, `SELECT may_use('members', $1, $2)`, team, people[role]); may != want {
				t.Errorf("a %s may use it: %t, want %t", role, may, want)
			}
		}
		if _, err := p.DownTo(t.Context(), beforeWhoCanUseTools); err != nil {
			t.Fatalf("DownTo(%d): %v", beforeWhoCanUseTools, err)
		}
		if left := read[int](t, s, `SELECT (SELECT count(*) FROM role_permissions WHERE action = 'tool:use') + (SELECT count(*) FROM permissions WHERE name = 'tool:use')`); left != 0 {
			t.Errorf("%d rows of it are left", left)
		}
	}
}

// Every role the brain ships but a guest has agents use the team's tools.
func TestEveryRoleButAGuestUsesTools(t *testing.T) {
	d, err := parseRBAC(rbacJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range d.Roles {
		if got := slices.Contains(r.Permissions, "tool:use"); got != (r.Name != "guest") {
			t.Errorf("%s has tool:use: %t", r.Name, got)
		}
	}
}
