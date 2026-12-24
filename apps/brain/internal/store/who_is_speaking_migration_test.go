package store

import (
	"strings"
	"testing"
	"unicode"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// 20261231094900_who_is_speaking.sql, and the version before it.
const (
	whoIsSpeaking       = 20261231094900
	beforeWhoIsSpeaking = 20261231094800
)

// A message kept with no name reads as its writer's account in the
// conversation, and as nobody going back.
func TestAMessageWithNoNameIsItsAccounts(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.UpTo(t.Context(), whoIsSpeaking); err != nil {
		t.Fatalf("UpTo(%d): %v", whoIsSpeaking, err)
	}
	team := scalar[uuid.UUID](t, s, `INSERT INTO teams (name) VALUES ('speaking') RETURNING id`)
	agent := scalar[uuid.UUID](t, s, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps) VALUES ($1, 'scout', 'test/model', 1024, 'react', 5) RETURNING id`, team)
	channel := scalar[uuid.UUID](t, s, `INSERT INTO channels (team_id, name, provider, default_agent_id) VALUES ($1, 'c', 'custom', $2) RETURNING id`, team, agent)
	session := scalar[uuid.UUID](t, s, `INSERT INTO sessions (team_id, channel_id, provider_ref, kind) VALUES ($1, $2, 'g-1', 'group') RETURNING id`, team, channel)
	user := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject, name) VALUES ('test', $1, 'Raj Kumar') RETURNING id`, uuid.NewString())
	nameless := scalar[uuid.UUID](t, s, `INSERT INTO users (issuer, subject, email) VALUES ('test', $1, 'raj@acme.test') RETURNING id`, uuid.NewString())
	scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text) VALUES ($1, $2, $3, 'email', 'email') RETURNING id`, channel, session, nameless)
	for id, sent := range map[string]string{"none": "", "named": "Raj", "number": "+91 98765 43210"} {
		scalar[uuid.UUID](t, s, `INSERT INTO messages (channel_id, session_id, user_id, external_id, text, sender_name) VALUES ($1, $2, $3, $4, $4, $5) RETURNING id`,
			channel, session, user, id, sent)
	}
	check := func(step string, want map[string]string) {
		t.Helper()
		for id, who := range want {
			if got := scalar[string](t, s, `SELECT who FROM conversation WHERE session_id = $1 AND text = $2`, session, id); got != who {
				t.Errorf("%s: %s is from %q, want %q", step, id, got, who)
			}
		}
	}
	after := map[string]string{"none": "Raj Kumar", "named": "Raj", "number": "Raj Kumar", "email": ""}
	check("up", after)
	// The rules for a name are folded into the read, not called for every
	// message of a chat, which made a long one's history many times slower.
	if plan := explain(t, s, `SELECT who FROM conversation WHERE session_id = $1`, session); strings.Contains(plan, "_name(") || strings.Contains(plan, "name_of(") {
		t.Errorf("a name is a call, not folded in:\n%s", plan)
	}
	if _, err := p.DownTo(t.Context(), beforeWhoIsSpeaking); err != nil {
		t.Fatalf("down: %v", err)
	}
	check("down", map[string]string{"none": "", "named": "Raj", "number": "+91 98765 43210", "email": "raj@acme.test"})
	if _, err := p.UpTo(t.Context(), whoIsSpeaking); err != nil {
		t.Fatalf("up again: %v", err)
	}
	check("up again", after)
}

// A sign-in id longer than a name is kept with is no name either, cut as a
// message keeps it; going back it is one again.
func TestALongSignInIDIsNoName(t *testing.T) {
	s := migrationStore(t)
	p, err := s.provider()
	if err != nil {
		t.Fatalf("provider: %v", err)
	}
	const longSignInIDs, before = 20261231095300, 20261231095200
	id := "oidc-" + strings.Repeat("abcdefg-", 10)
	for _, step := range []struct {
		version int64
		up      bool
		want    string
	}{{before, true, names.CleanName(id)}, {longSignInIDs, true, "Raj"}, {before, false, names.CleanName(id)}, {longSignInIDs, true, "Raj"}} {
		if step.up {
			_, err = p.UpTo(t.Context(), step.version)
		} else {
			_, err = p.DownTo(t.Context(), step.version)
		}
		if err != nil {
			t.Fatalf("to %d: %v", step.version, err)
		}
		if got := scalar[string](t, s, `SELECT speaker_name($1, 'Raj', 'https://id.test', $2)`, names.CleanName(id), id); got != step.want {
			t.Errorf("at %d the writer is %q, want %q", step.version, got, step.want)
		}
		for sent, want := range map[string]string{"Raj K": "Raj K", "": "Raj"} {
			if got := scalar[string](t, s, `SELECT speaker_name($1, 'Raj', 'https://id.test', $2)`, sent, id); got != want {
				t.Errorf("at %d %q is %q, want %q", step.version, sent, got, want)
			}
		}
	}
	// Folded into the read still, not called for every message.
	if plan := explain(t, s, `SELECT who FROM conversation WHERE session_id = $1`, uuid.New()); strings.Contains(plan, "_name(") {
		t.Errorf("a name is a call, not folded in:\n%s", plan)
	}
}

// What the improver's judge and digest read names people as the conversation
// does: by their account where the message has no name, or only a number.
func TestTheImproverReadsPeopleByTheConversationsNames(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	for _, sent := range []string{"", "+91 98765 43210", "Raj"} {
		f.sayAs(t, s, sent, "", "yes")
	}
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'Raj Kumar', email = 'raj@acme.test' WHERE id IN (SELECT user_id FROM messages WHERE session_id = $1)`, f.session); err != nil {
		t.Fatal(err)
	}
	after, err := s.ListMessagesAfter(t.Context(), db.ListMessagesAfterParams{SessionID: f.session, After: 0, PageSize: 9})
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ListMessagesBefore(t.Context(), db.ListMessagesBeforeParams{SessionID: f.session, Before: 1 << 62, PageSize: 9})
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 3 || len(before) != 3 {
		t.Fatalf("read %d after and %d before, want all 3", len(after), len(before))
	}
	for i, want := range []string{"Raj Kumar", "Raj Kumar", "Raj"} {
		if got := after[i].SenderName; got != want || before[2-i].SenderName != want {
			t.Errorf("message %d is from %q after and %q before, want %q", i+1, got, before[2-i].SenderName, want)
		}
	}
}

// What is a name is one rule, written in Go for a message coming in and in
// SQL for one kept: both say the same of each of these.
func TestANameIsOneInGoAndInSQL(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	for name, want := range map[string]bool{
		"Raj": true, "R": true, "Raj 123456": true, "Agent 007": true, "प्रिया": true, "प्रिया १२३": true, "😀": true, "Zoë": true,
		"": false, " ": false, "-": false, "12 34": false, "+91 98765 43210": false, "+91 ••• 10": false, "…": false,
		"Raj 98765 43210": false, "Raj 1234567": false, "१२३४५६७८९": false, "१२": false, "٠١٢٣": false, "９８７６５４３": false,
		"Priyā ९८७६५ 43210": false, "Priyā ९८": true, "•९•": false,
		"raj@acme.test": false, "Raj <raj@acme.test>": false, "raj@acme.test (Acme)": false, "प्रिया priya@acme.test": false,
		"@raj": true, "Raj @ Acme.io": true, "raj@acme": true, "a@b .c": true,
	} {
		if got := names.IsName(name); got != want {
			t.Errorf("Go: %q is a name: %t, want %t", name, got, want)
		}
		if got := scalar[bool](t, s, `SELECT real_name($1) IS NOT NULL`, name); got != want {
			t.Errorf("SQL: %q is a name: %t, want %t", name, got, want)
		}
	}
}

// A phone's worth of digits is a number in every script there is.
func TestANumberInAnyScriptIsNoName(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	var numbers []string
	each := func(lo, hi rune) {
		for zero := lo; zero+9 <= hi; zero += 10 {
			var b strings.Builder
			for i := range rune(7) {
				b.WriteRune(zero + i)
			}
			numbers = append(numbers, b.String(), "Raj "+b.String())
		}
	}
	for _, r := range unicode.Nd.R16 {
		each(rune(r.Lo), rune(r.Hi))
	}
	for _, r := range unicode.Nd.R32 {
		each(rune(r.Lo), rune(r.Hi)) //nolint:gosec // a code point
	}
	for _, n := range numbers {
		if names.IsName(n) {
			t.Errorf("Go: %q is a name", n)
		}
	}
	if got := scalar[string](t, s, `SELECT coalesce(string_agg(n, ' | '), '') FROM unnest($1::text[]) n WHERE real_name(n) IS NOT NULL`, numbers); got != "" || len(numbers) < 100 {
		t.Errorf("SQL: of %d numbers, these are names: %s", len(numbers), got)
	}
}

// A guest let in with no name has their address on the channel for one, which
// is nobody's name; one who has a name has it, and so does anyone signed in.
func TestAGuestsAddressIsNoName(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	channel := uuid.NewString()
	long := strings.Repeat("U0", 60)
	for _, tc := range []struct{ name, issuer, subject, want string }{
		{"U0RAJ0001", "openarity:channel", channel + ":U0RAJ0001", ""},
		{long[:64], "openarity:channel", channel + ":" + long, ""},
		{"Raj", "openarity:channel", channel + ":U0RAJ0001", "Raj"},
		{"+91 98765 43210", "openarity:channel", channel + ":x", ""},
		{"priya", "openarity:channel", channel + ":priya", "priya"},
		{"USLACKBOT", "openarity:channel", channel + ":USLACKBOT", ""},
		{"raj@acme.test", "openarity:channel", channel + ":raj@acme.test", ""},
		{"asha", "https://sso.example", channel + ":asha", "asha"},
		{"raj@acme.test", "https://sso.example", "raj", ""},
	} {
		if got := scalar[string](t, s, `SELECT coalesce(account_name($1, $2, $3), '')`, tc.name, tc.issuer, tc.subject); got != tc.want {
			t.Errorf("%q of %s is called %q, want %q", tc.name, tc.subject, got, tc.want)
		}
		if ref := strings.TrimPrefix(tc.subject, channel+":"); tc.issuer == "openarity:channel" && len(ref) <= 64 {
			if got := names.NameOf(tc.name, ref); got != tc.want {
				t.Errorf("Go: %q of %s is called %q, want %q", tc.name, ref, got, tc.want)
			}
		}
	}
}

// A message is its writer's by the name it was sent with, else the account's:
// not by an email, a sign-in id or an address sent for one.
func TestASpeakerIsNeverAnAddress(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	const guest, sso = "openarity:channel", "https://sso.example"
	ref := uuid.NewString() + ":U0RAJ0001"
	for _, tc := range []struct{ sent, name, issuer, subject, want string }{
		{"Raj", "Raj Kumar", sso, "auth0|x", "Raj"},
		{"raj@acme.test", "Raj Kumar", sso, "auth0|x", "Raj Kumar"},
		{"auth0|x", "Raj Kumar", sso, "auth0|x", "Raj Kumar"},
		{"auth0|x", "", sso, "auth0|x", ""},
		{"raj@acme.test", "raj@acme.test", sso, "auth0|x", ""},
		{"U0RAJ0001", "Raj Kumar", guest, ref, "Raj Kumar"},
		{"U0RAJ0001", "U0RAJ0001", guest, ref, ""},
		{"", "Raj Kumar", guest, ref, "Raj Kumar"},
	} {
		if got := scalar[string](t, s, `SELECT speaker_name($1, nullif($2, ''), $3, $4)`, tc.sent, tc.name, tc.issuer, tc.subject); got != tc.want {
			t.Errorf("%q sent by %q is from %q, want %q", tc.sent, tc.name, got, tc.want)
		}
	}
	if got := scalar[string](t, s, `SELECT speaker_name('Raj', NULL, NULL, NULL)`); got != "Raj" {
		t.Errorf("a name with no account is %q", got)
	}
}

// What the memory sorter reads names whoever asked by their account's name,
// never by its email or a guest's address.
func TestAMemoryRequestNamesWhoAskedByNameAlone(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newStreamFixture(t, s)
	r := createRun(t, s, f.runFixture)
	user := mustUser(t, s)
	if _, err := s.pool.Exec(t.Context(), `UPDATE runs SET user_id = $2 WHERE id = $1`, r.ID, user); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Raj": "Raj", "U0RAJ0001": "", "": ""} {
		if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = nullif($2, ''), email = 'raj@acme.test',
			issuer = 'openarity:channel', subject = $3 WHERE id = $1`, user, name, uuid.NewString()+":U0RAJ0001"); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetMemoryRequestInput(t.Context(), r.ID); err != nil || got.Speaker != want {
			t.Errorf("an account named %q is %q, %v; want %q", name, got.Speaker, err, want)
		}
	}
}
