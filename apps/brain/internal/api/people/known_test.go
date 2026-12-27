package people

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
)

// everyone is the People page's list as one line a person: their name, how
// they are in the team and what is known of them.
func (w *chatWorld) everyone(t *testing.T, reads bool, query string) (api.Page[person], []string) {
	t.Helper()
	rec := w.getPath(t, reads, "/teams/{id}/people", query)
	var page api.Page[person]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("%s = %d %s, %v", query, rec.Code, rec.Body, err)
	}
	out := []string{}
	for _, p := range page.Items {
		line := p.Name
		if p.Bot {
			line += " bot"
		}
		if p.UserID == nil {
			line += " not in"
		}
		if p.Known != nil {
			line += fmt.Sprintf(" %d %s", p.Known.Total, p.Known.Latest)
		}
		out = append(out, strings.TrimSpace(line))
	}
	return page, out
}

func (w *chatWorld) knows(t *testing.T, person uuid.UUID, text, rest string) {
	t.Helper()
	w.id(t, `INSERT INTO memories (team_id, scope, person_id, text, source, `+strings.Split(rest, "=")[0]+`)
		VALUES ($1, 'about', $2, $3, 'run', `+strings.Split(rest, "=")[1]+`) RETURNING id`, w.team, person, text)
}

// The team's people are its members and whoever else is in its chats, each
// once, with how much agents know of them and the newest of it: across every
// chat and account of theirs, and nothing that is over.
func TestPeopleAreWhoeverIsInTheChatsToo(t *testing.T) {
	w := newChatWorld(t)
	member := w.id(t, `INSERT INTO users (issuer, subject, name) VALUES ('https://auth.example.com/', 'raj-1', 'Raj') RETURNING id`)
	desk := w.id(t, `INSERT INTO users (issuer, subject, name) VALUES ('https://auth.example.com/', 'zoe-1', 'Zoe') RETURNING id`)
	for _, u := range []uuid.UUID{member, desk} {
		w.id(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') RETURNING user_id`, w.team, u)
	}
	finance := w.joins(t, w.slack, "C1", "#finance", "U1", "Raj K")
	sales := w.joins(t, w.slack, "C2", "#sales", "U1", "Raj K")
	w.letIn(t, member, w.slack, "U1")
	w.knows(t, finance, "approves payouts", "created_at=now() - interval '2 days'")
	w.knows(t, sales, "works from Lisbon", "created_at=now() - interval '1 day'")
	w.knows(t, sales, "was away", "valid_until=(now() AT TIME ZONE 'UTC')::date - 1")
	w.knows(t, sales, "approves nothing", "status='dropped'")

	tom := w.joins(t, w.slack, "C1", "#finance", "U2", "Tom")
	w.joins(t, w.slack, "C2", "#sales", "U2", "Tommy")
	w.id(t, `UPDATE chat_people SET wrote_at = now() - interval '3 hours' WHERE id = $1 RETURNING id`, tom)
	w.knows(t, tom, "keeps the books", "created_at=now()")
	bot := w.joins(t, w.slack, "C1", "#finance", "U3", "TaxDesk")
	w.id(t, `UPDATE chat_people SET is_bot = true WHERE id = $1 RETURNING id`, bot)
	gone := w.joins(t, w.slack, "C1", "#finance", "U4", "Una")
	w.id(t, `UPDATE chat_people SET left_at = now() WHERE id = $1 RETURNING id`, gone)
	w.joins(t, w.slack, "C1", "#finance", "U5", "")
	w.joins(t, w.wapp, "91980000-1@g.us", "", "919800000009@s.whatsapp.net", "Vik")

	page, got := w.everyone(t, true, "")
	const all = "[Raj 2 works from Lisbon TaxDesk bot not in 0 Tom not in 1 keeps the books Vik not in 0 Zoe]"
	if s := strings.Join(got, " "); "["+s+"]" != all {
		t.Fatalf("people are [%s], want %s", s, all)
	}
	raj, tomNow, vik, zoe := page.Items[0], page.Items[2], page.Items[3], page.Items[4]
	if raj.PersonID == nil || *raj.PersonID != finance && *raj.PersonID != sales || raj.Role == nil || *raj.Role != "member" || len(raj.Accounts) != 1 || *raj.Accounts[0].SenderRef != "U1" {
		t.Errorf("Raj = %+v", raj)
	}
	if tomNow.PersonID == nil || tomNow.Role != nil || tomNow.LastSpokeAt == nil || len(tomNow.Accounts) != 1 || tomNow.Accounts[0].ChannelID != w.slack {
		t.Errorf("Tom = %+v, want one entry, no role, and when they wrote", tomNow)
	}
	if zoe.Known != nil || zoe.PersonID != nil || vik.LastSpokeAt != nil {
		t.Errorf("Zoe = %+v, Vik = %+v; want nothing of one in no chat, and one who never wrote to have never spoken", zoe, vik)
	}
	// An account not let in is never given: it can be a phone number.
	if raw := w.getPath(t, true, "/teams/{id}/people", "").Body.String(); strings.Contains(raw, "9198") || strings.Contains(raw, `"U2"`) {
		t.Errorf("an account of someone not let in is given: %s", raw)
	}

	for query, want := range map[string]string{
		"kind=bot":                            "TaxDesk bot not in 0",
		"kind=signin":                         "Raj 2 works from Lisbon Zoe",
		"kind=channel":                        "",
		"q=to":                                "Tom not in 1 keeps the books",
		"channel=" + w.wapp.String():          "Vik not in 0",
		"channel=" + w.slack.String():         "Raj 2 works from Lisbon TaxDesk bot not in 0 Tom not in 1 keeps the books",
		"kind=bot&q=raj":                      "",
		"kind=bot&channel=" + w.wapp.String(): "",
	} {
		if _, got := w.everyone(t, true, query); strings.Join(got, " ") != want {
			t.Errorf("%s lists %v, want %q", query, got, want)
		}
	}

	// Page by page, each once.
	var paged []string
	for cursor := ""; ; {
		page, got := w.everyone(t, true, "limit=2"+cursor)
		paged = append(paged, got...)
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *page.NextCursor
	}
	if s := strings.Join(paged, " "); "["+s+"]" != all {
		t.Errorf("by pages of two they are [%s]", s)
	}
}

// Someone who has left the team is still in its chats, let in or not, and so
// still listed: as one not let in, their account not given.
func TestOneWhoLeftTheTeamIsStillInItsChats(t *testing.T) {
	w := newChatWorld(t)
	left := w.id(t, `INSERT INTO users (issuer, subject, name) VALUES ('https://auth.example.com/', 'raj-1', 'Raj') RETURNING id`)
	raj := w.joins(t, w.slack, "C1", "#finance", "U1", "Raj K")
	w.letIn(t, left, w.slack, "U1")
	w.knows(t, raj, "approves payouts", "created_at=now()")
	const want = "Raj K not in 1 approves payouts"
	if page, got := w.everyone(t, true, ""); strings.Join(got, " ") != want || page.Items[0].UserID != nil || page.Items[0].Accounts[0].SenderRef != nil {
		t.Errorf("people are %v, %+v; want %q with no account", got, page.Items, want)
	}
	// A member of another team is no member of this one.
	other := w.id(t, `INSERT INTO teams (name) VALUES ('sales') RETURNING id`)
	w.id(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') RETURNING user_id`, other, left)
	if _, got := w.everyone(t, true, ""); strings.Join(got, " ") != want {
		t.Errorf("in another team, they are %v, want %q", got, want)
	}
}

// Who else is in the chats, and what is known of anyone, is what
// conversations say: without reading every one, the list is the members alone.
func TestPeopleInChatsTakeReadingEveryConversation(t *testing.T) {
	w := newChatWorld(t)
	member := w.id(t, `INSERT INTO users (issuer, subject, name) VALUES ('https://auth.example.com/', 'raj-1', 'Raj') RETURNING id`)
	w.id(t, `INSERT INTO team_members (team_id, user_id, role) VALUES ($1, $2, 'member') RETURNING user_id`, w.team, member)
	raj := w.joins(t, w.slack, "C1", "#finance", "U1", "Raj K")
	w.letIn(t, member, w.slack, "U1")
	w.knows(t, raj, "approves payouts", "created_at=now()")
	w.joins(t, w.slack, "C1", "#finance", "U2", "Tom")

	rec := w.getPath(t, false, "/teams/{id}/people", "")
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, "payouts") || strings.Contains(body, "Tom") || strings.Contains(body, raj.String()) {
		t.Errorf("GET = %d %s, want the member alone, with nothing known", rec.Code, body)
	}
	if _, got := w.everyone(t, false, ""); strings.Join(got, " ") != "Raj" {
		t.Errorf("people are %v, want Raj", got)
	}
	// What is known of someone is a memory, so it takes reading those too.
	rec = w.getLacking(t, "memory:read", "/teams/{id}/people", "")
	if body := rec.Body.String(); rec.Code != http.StatusOK || strings.Contains(body, "payouts") || !strings.Contains(body, "Tom") || !strings.Contains(body, `"known":null`) {
		t.Errorf("without memory:read GET = %d %s, want everyone, with nothing known", rec.Code, body)
	}
	if rec := w.getPath(t, false, "/teams/{id}/people", "kind=bot"); rec.Code != http.StatusForbidden {
		t.Errorf("the bots = %d, want 403", rec.Code)
	}
}
