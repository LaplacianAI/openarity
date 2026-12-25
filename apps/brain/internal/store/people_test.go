package store

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/dbkeys"
)

// peopleFixture is a team with two channels and three people: Priya, who
// signs in and is on both channels; Ravi, whom the WhatsApp channel let in;
// and one who signs in with an email and no name, on no channel. Priya is
// also in another team, where she has an account and spoke later.
type peopleFixture struct {
	team, other             db.Team
	slack, whatsapp, theirs db.Channel
	priya, ravi, nameless   uuid.UUID
	priyaSpoke, priyaTapped time.Time
}

func newPeopleFixture(t *testing.T, s *Store) peopleFixture {
	t.Helper()
	f := peopleFixture{
		team:  mustCreate(t, s, "people-"+uuid.NewString()[:8]),
		other: mustCreate(t, s, "people-other-"+uuid.NewString()[:8]),
	}
	f.slack = mustCreateChannel(t, s, f.team.ID, "slack", "Acme Slack")
	f.whatsapp = mustCreateChannel(t, s, f.team.ID, "whatsapp", "Support line")
	f.theirs = mustCreateChannel(t, s, f.other.ID, "slack", "Their Slack")

	f.priya = insertUser(t, s, "https://auth.example.com/", "priya-"+uuid.NewString()[:8])
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'Priya', email = 'priya@acme.test' WHERE id = $1`, f.priya); err != nil {
		t.Fatalf("name Priya: %v", err)
	}
	f.nameless = insertUser(t, s, "https://auth.example.com/", "zed-"+uuid.NewString()[:8])
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET email = 'Zed@example.com' WHERE id = $1`, f.nameless); err != nil {
		t.Fatalf("email zed: %v", err)
	}
	addMember(t, s, f.team.ID, f.priya, "admin")
	addMember(t, s, f.team.ID, f.nameless, "member")
	addMember(t, s, f.other.ID, f.priya, "member")

	bind := func(ch db.Channel, ref string, user uuid.UUID) {
		t.Helper()
		if _, err := s.BindSender(t.Context(), db.ApproveSenderParams{ChannelID: ch.ID, SenderRef: ref, UserID: user}, readsAll); err != nil {
			t.Fatalf("BindSender(%s): %v", ref, err)
		}
	}
	bind(f.slack, "U0PRIYA", f.priya)
	bind(f.whatsapp, "919800000001", f.priya)
	bind(f.theirs, "U9PRIYA", f.priya)
	f.ravi = approveNew(t, s, f.whatsapp, "919800000002", nil).UserID

	// Priya spoke on Slack, then tapped a button, which is no saying; she
	// spoke later still in the other team, which is not this team's.
	base := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	f.priyaSpoke = base.Add(time.Hour)
	f.priyaTapped = base.Add(2 * time.Hour)
	speak(t, s, f.team.ID, f.slack.ID, f.priya, base, false)
	speak(t, s, f.team.ID, f.slack.ID, f.priya, f.priyaSpoke, false)
	speak(t, s, f.team.ID, f.slack.ID, f.priya, f.priyaTapped, true)
	speak(t, s, f.other.ID, f.theirs.ID, f.priya, base.Add(3*time.Hour), false)
	return f
}

// speak stores a message of user's on a channel, received at when; answer is a
// tap or a vote rather than something said.
func speak(t *testing.T, s *Store, team, channel, user uuid.UUID, when time.Time, answer bool) {
	t.Helper()
	id := insertMessage(t, s, db.InsertMessageParams{
		ChannelID: channel, SessionID: insertSession(t, s, team), UserID: user,
		ExternalID: uuid.NewString(), Text: "hello", Answer: answer,
	})
	if _, err := s.pool.Exec(t.Context(), `UPDATE messages SET received_at = $2 WHERE id = $1`, id, when); err != nil {
		t.Fatalf("date the message: %v", err)
	}
}

func people(t *testing.T, s *Store, arg db.ListTeamPeopleParams) []db.ListTeamPeopleRow {
	t.Helper()
	if arg.PageSize == 0 {
		arg.PageSize = 100
	}
	rows, err := s.ListTeamPeople(t.Context(), arg)
	if err != nil {
		t.Fatalf("ListTeamPeople: %v", err)
	}
	return rows
}

func personIDs(rows []db.ListTeamPeopleRow) []uuid.UUID {
	out := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

// A team's people are its members, by the name shown (an email when there
// is no name), each with their role, how they came in and when they last
// said something on the team's channels: not a tap, and not in another team.
func TestATeamsPeopleAreItsMembersByName(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	rows := people(t, s, db.ListTeamPeopleParams{TeamID: f.team.ID})

	if got, want := personIDs(rows), []uuid.UUID{f.priya, f.ravi, f.nameless}; !slices.Equal(got, want) {
		t.Fatalf("people %v, want Priya, Ravi, then the one known by email", got)
	}
	priya, ravi, nameless := rows[0], rows[1], rows[2]
	if *priya.Role != "admin" || priya.ChannelUser || *ravi.Role != "guest" || !ravi.ChannelUser || nameless.ChannelUser {
		t.Errorf("roles and kinds = %+v %+v %+v", priya, ravi, nameless)
	}
	if priya.LastSpokeAt == nil || !priya.LastSpokeAt.Equal(f.priyaSpoke) {
		t.Errorf("Priya last spoke %v, want %v: her tap and her other team's message are not it", priya.LastSpokeAt, f.priyaSpoke)
	}
	if ravi.LastSpokeAt != nil || nameless.LastSpokeAt != nil {
		t.Errorf("last spoke %v, %v for two who never spoke, want null", ravi.LastSpokeAt, nameless.LastSpokeAt)
	}
	if nameless.SortName != "zed@example.com" {
		t.Errorf("the nameless one sorts as %q, want their email in lower case", nameless.SortName)
	}
}

// Each person's accounts are theirs on this team's channels only, by
// channel name; the other team's Slack never shows.
func TestPeoplesAccountsAreOnTheTeamsChannels(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	got, err := s.ListPeopleAccounts(t.Context(), db.ListPeopleAccountsParams{
		TeamID: f.team.ID, UserIds: []uuid.UUID{f.priya, f.ravi, f.nameless},
	})
	if err != nil {
		t.Fatalf("ListPeopleAccounts: %v", err)
	}
	var priya, ravi []string
	for _, a := range got {
		entry := a.ChannelName + " " + a.Provider + " " + a.SenderRef
		switch a.UserID {
		case f.priya:
			priya = append(priya, entry)
		case f.ravi:
			ravi = append(ravi, entry)
		default:
			t.Errorf("an account %q for someone with none here", entry)
		}
	}
	if want := []string{"Acme Slack slack U0PRIYA", "Support line whatsapp 919800000001"}; !slices.Equal(priya, want) {
		t.Errorf("Priya's accounts = %q, want %q", priya, want)
	}
	if want := []string{"Support line whatsapp 919800000002"}; !slices.Equal(ravi, want) {
		t.Errorf("Ravi's accounts = %q, want %q", ravi, want)
	}
}

// Each filter keeps only its people: a channel, how they came in, and text
// in the name or the email, in any case.
func TestPeopleFilters(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	for _, c := range []struct {
		name string
		arg  db.ListTeamPeopleParams
		want []uuid.UUID
	}{
		{"on Slack", db.ListTeamPeopleParams{ChannelID: &f.slack.ID}, []uuid.UUID{f.priya}},
		{"on WhatsApp", db.ListTeamPeopleParams{ChannelID: &f.whatsapp.ID}, []uuid.UUID{f.priya, f.ravi}},
		{"on another team's channel", db.ListTeamPeopleParams{ChannelID: &f.theirs.ID}, nil},
		{"let in by a channel", db.ListTeamPeopleParams{ChannelUsers: pgtype.Bool{Bool: true, Valid: true}}, []uuid.UUID{f.ravi}},
		{"signing in", db.ListTeamPeopleParams{ChannelUsers: pgtype.Bool{Valid: true}}, []uuid.UUID{f.priya, f.nameless}},
		{"a name, in another case", db.ListTeamPeopleParams{Q: "PRI"}, []uuid.UUID{f.priya}},
		{"an email", db.ListTeamPeopleParams{Q: "zed@"}, []uuid.UUID{f.nameless}},
		{"a wildcard is a character", db.ListTeamPeopleParams{Q: "%"}, nil},
		{"never across the name and the email", db.ListTeamPeopleParams{Q: "priya priya@"}, nil},
		{"two filters at once", db.ListTeamPeopleParams{ChannelID: &f.whatsapp.ID, ChannelUsers: pgtype.Bool{Valid: true}}, []uuid.UUID{f.priya}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.arg.TeamID = f.team.ID
			if got := personIDs(people(t, s, c.arg)); !slices.Equal(got, c.want) {
				t.Errorf("people %v, want %v", got, c.want)
			}
		})
	}
}

// The cursor goes on after the last person of a page, so two names alike
// are both listed, once each.
func TestPeoplePageOnByTheCursor(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)
	twin := insertUser(t, s, "https://auth.example.com/", "priya2-"+uuid.NewString()[:8])
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'priya' WHERE id = $1`, twin); err != nil {
		t.Fatalf("name the twin: %v", err)
	}
	addMember(t, s, f.team.ID, twin, "member")

	var seen []uuid.UUID
	arg := db.ListTeamPeopleParams{TeamID: f.team.ID, PageSize: 1}
	for range 10 {
		rows := people(t, s, arg)
		if len(rows) == 0 {
			break
		}
		last := rows[len(rows)-1]
		seen = append(seen, last.ID)
		arg.UseCursor, arg.AfterName, arg.AfterID = true, last.SortName, last.ID
	}
	if len(seen) != 4 || !slices.Contains(seen, twin) || !slices.Contains(seen, f.priya) {
		t.Fatalf("paged through %v, want all four, both Priyas once each", seen)
	}
	priyas := seen[:2]
	if !slices.Contains(priyas, twin) || !slices.Contains(priyas, f.priya) {
		t.Errorf("the two Priyas are not first: %v", seen)
	}
}

// Narrowed to a channel, when each last spoke is when they last spoke there,
// as a channel's own list of senders says it: Priya spoke on Slack only.
func TestPeopleOnAChannelLastSpokeThere(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	on := func(ch db.Channel) *time.Time {
		t.Helper()
		rows := people(t, s, db.ListTeamPeopleParams{TeamID: f.team.ID, ChannelID: &ch.ID})
		if len(rows) == 0 || rows[0].ID != f.priya {
			t.Fatalf("on %s: people %v, want Priya first", ch.Name, personIDs(rows))
		}
		return rows[0].LastSpokeAt
	}
	if got := on(f.slack); got == nil || !got.Equal(f.priyaSpoke) {
		t.Errorf("on Slack Priya last spoke %v, want %v", got, f.priyaSpoke)
	}
	if got := on(f.whatsapp); got != nil {
		t.Errorf("on WhatsApp Priya last spoke %v, want null: she never spoke there", got)
	}
}

// The name shown is the name, else the email, and that is what the list is
// ordered by: an empty email is no email, and the sign-in subject is never
// shown, nor carried in the cursor.
func TestPeopleAreKnownByTheirNameElseTheirEmail(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	team := mustCreate(t, s, "people-shown-"+uuid.NewString()[:8])
	subject := "subject-" + uuid.NewString()[:8]
	blank := insertUser(t, s, "https://auth.example.com/", subject)
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET email = '' WHERE id = $1`, blank); err != nil {
		t.Fatalf("blank the email: %v", err)
	}
	amy := insertUser(t, s, "https://auth.example.com/", "amy-"+uuid.NewString()[:8])
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET email = 'Amy@acme.test' WHERE id = $1`, amy); err != nil {
		t.Fatalf("email Amy: %v", err)
	}
	bob := insertUser(t, s, "https://auth.example.com/", "bob-"+uuid.NewString()[:8])
	if _, err := s.pool.Exec(t.Context(), `UPDATE users SET name = 'Bob', email = 'aaa@acme.test' WHERE id = $1`, bob); err != nil {
		t.Fatalf("name Bob: %v", err)
	}
	for _, u := range []uuid.UUID{blank, amy, bob} {
		addMember(t, s, team.ID, u, "member")
	}

	rows := people(t, s, db.ListTeamPeopleParams{TeamID: team.ID})
	if got, want := personIDs(rows), []uuid.UUID{blank, amy, bob}; !slices.Equal(got, want) {
		t.Fatalf("people %v, want the one with nothing to show, Amy by her email, then Bob by his name", got)
	}
	if rows[0].Name != "" || rows[0].SortName != "" {
		t.Errorf("the one with no name and an empty email shows %q, sorts as %q; want both empty, never %q", rows[0].Name, rows[0].SortName, subject)
	}
	if rows[1].Name != "Amy@acme.test" || rows[1].SortName != "amy@acme.test" {
		t.Errorf("Amy shows %q, sorts as %q; want her email, lower case to sort", rows[1].Name, rows[1].SortName)
	}
}

// Another team's member is never one of this team's people.
func TestAnotherTeamsMembersAreNotTheTeamsPeople(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)
	stranger := insertUser(t, s, "https://auth.example.com/", "stranger-"+uuid.NewString()[:8])
	addMember(t, s, f.other.ID, stranger, "admin")

	if got := personIDs(people(t, s, db.ListTeamPeopleParams{TeamID: f.other.ID})); !slices.Equal(got, []uuid.UUID{f.priya, stranger}) &&
		!slices.Equal(got, []uuid.UUID{stranger, f.priya}) {
		t.Errorf("the other team's people = %v, want Priya and its own admin", got)
	}
	if got := personIDs(people(t, s, db.ListTeamPeopleParams{TeamID: f.team.ID})); slices.Contains(got, stranger) {
		t.Errorf("the other team's admin is listed in this team: %v", got)
	}
}

// A channel's senders say when each last spoke on that channel: not on
// another of the team's channels, and not a tap.
func TestAChannelsSendersSayWhenTheyLastSpokeThere(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	last := func(ch db.Channel) map[string]*time.Time {
		t.Helper()
		rows, err := s.ListChannelSenders(t.Context(), db.ListChannelSendersParams{ChannelID: ch.ID, PageSize: 10})
		if err != nil {
			t.Fatalf("ListChannelSenders: %v", err)
		}
		out := map[string]*time.Time{}
		for _, r := range rows {
			out[r.ChannelSender.SenderRef] = r.LastSpokeAt
		}
		return out
	}
	if got := last(f.slack)["U0PRIYA"]; got == nil || !got.Equal(f.priyaSpoke) {
		t.Errorf("Priya last spoke on Slack %v, want %v", got, f.priyaSpoke)
	}
	wa := last(f.whatsapp)
	if wa["919800000001"] != nil || wa["919800000002"] != nil {
		t.Errorf("on WhatsApp, where nobody spoke: %v, want null for both", wa)
	}
}

// Last spoke is read down messages_user_spoke_idx, not by reading every
// message of the team; the planner is told to prefer any index so a small
// table is not simply read through.
func TestLastSpokeIsReadDownTheIndex(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	plan := explain(t, s, `
		SELECT m.id FROM messages m JOIN channels c ON c.id = m.channel_id
		WHERE m.user_id = $1 AND c.team_id = $2 AND NOT m.answer
		ORDER BY m.received_at DESC, m.id DESC LIMIT 1`, f.priya, f.team.ID)
	if !strings.Contains(plan, "messages_user_spoke_idx") {
		t.Errorf("the plan does not use the index:\n%s", plan)
	}
}

func explain(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var lines []string
	err := pgx.BeginFunc(t.Context(), s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `SET LOCAL enable_seqscan = off`); err != nil {
			return err
		}
		rows, err := tx.Query(t.Context(), "EXPLAIN (VERBOSE) "+query, args...)
		if err != nil {
			return err
		}
		lines, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		t.Fatalf("explain: %v", err)
	}
	return strings.Join(lines, "\n")
}

// A rename changes the name alone; a name another channel of the team has,
// in any case, is refused by the key dbkeys names, and changes nothing.
func TestARenameKeepsTheTeamsNamesApart(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newPeopleFixture(t, s)

	name := "Orders"
	got, _, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: f.slack.ID, TeamID: f.team.ID, Name: &name}, db.UpdateBotParams{})
	if err != nil || got.Name != "Orders" || got.Provider != "slack" {
		t.Fatalf("rename = %+v, %v; want the channel called Orders", got, err)
	}
	taken := "support LINE"
	_, _, err = s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: f.slack.ID, TeamID: f.team.ID, Name: &taken}, db.UpdateBotParams{})
	if !dbkeys.IsChannelNameTaken(err) {
		t.Fatalf("rename to another channel's name = %v, want the name key's refusal", err)
	}
	if n := scalar[string](t, s, `SELECT name FROM channels WHERE id = $1`, f.slack.ID); n != "Orders" {
		t.Errorf("after the refusal the name is %q, want Orders", n)
	}
	// Another team may have the name.
	theirs := "Orders"
	if _, _, err := s.UpdateChannelAndBot(t.Context(), db.UpdateChannelParams{ID: f.theirs.ID, TeamID: f.other.ID, Name: &theirs}, db.UpdateBotParams{}); err != nil {
		t.Errorf("another team's channel renamed to the same name: %v", err)
	}
}
