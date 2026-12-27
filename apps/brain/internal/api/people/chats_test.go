package people

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/authz"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/storetest"
)

func TestMain(m *testing.M) { os.Exit(storetest.Main(m)) }

// chatWorld is a team with two channels, on a database of its own.
type chatWorld struct {
	store       *store.Store
	raw         *pgx.Conn
	team        uuid.UUID
	slack, wapp uuid.UUID
}

func newChatWorld(t *testing.T) *chatWorld {
	t.Helper()
	dsn := storetest.Migrated(t, func(ctx context.Context, dsn string) error {
		s, err := store.New(ctx, dsn)
		if err != nil {
			return err
		}
		defer s.Close()
		_, err = s.Migrate(ctx)
		return err
	})
	s, err := store.New(t.Context(), dsn)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(s.Close)
	raw, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.WithoutCancel(t.Context())) })
	w := &chatWorld{store: s, raw: raw}
	w.team = w.id(t, `INSERT INTO teams (name) VALUES ('ops') RETURNING id`)
	w.slack = w.id(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Acme Slack') RETURNING id`, w.team)
	w.wapp = w.id(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'whatsapp', 'Acme WhatsApp') RETURNING id`, w.team)
	return w
}

func (w *chatWorld) id(t *testing.T, sql string, args ...any) (id uuid.UUID) {
	t.Helper()
	if err := w.raw.QueryRow(t.Context(), sql, args...).Scan(&id); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
	return id
}

// joins puts someone in a chat of a channel, called chat, and answers who they
// are there.
func (w *chatWorld) joins(t *testing.T, channel uuid.UUID, ref, chat, sender, name string) uuid.UUID {
	t.Helper()
	there := w.id(t, `INSERT INTO chats (team_id, channel_id, provider_ref, name) SELECT team_id, id, $2, $3 FROM channels WHERE id = $1
		ON CONFLICT (channel_id, provider_ref) DO UPDATE SET name = excluded.name RETURNING id`, channel, ref, chat)
	return w.id(t, `INSERT INTO chat_people (chat_id, sender_ref, name) VALUES ($1, $2, $3) RETURNING id`, there, sender, name)
}

// letIn has accounts be user's.
func (w *chatWorld) letIn(t *testing.T, user, channel uuid.UUID, ref string) {
	t.Helper()
	w.id(t, `INSERT INTO channel_senders (channel_id, sender_ref, user_id) VALUES ($1, $2, $3) RETURNING user_id`, channel, ref, user)
}

// chatRights holds all but what it lacks.
type chatRights struct {
	fakeAuthz
	lacks authz.Action
}

func (c *chatRights) Can(_ context.Context, _ *auth.User, a authz.Action, _ authz.Resource) (bool, error) {
	return a != c.lacks, nil
}

func (w *chatWorld) get(t *testing.T, reads bool, query string) *httptest.ResponseRecorder {
	t.Helper()
	return w.getPath(t, reads, "/teams/{id}/chats/people", query)
}

func (w *chatWorld) getPath(t *testing.T, reads bool, path, query string) *httptest.ResponseRecorder {
	t.Helper()
	lacks := api.ReadEveryConversation
	if reads {
		lacks = ""
	}
	return w.getLacking(t, lacks, path, query)
}

func (w *chatWorld) getLacking(t *testing.T, lacks authz.Action, path, query string) *httptest.ResponseRecorder {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mux := http.NewServeMux()
	rights := &chatRights{lacks: lacks}
	New(logger, w.store, rights).Register(mux, api.NewGuard(theRoutes(t), rights, liveTeams{}, logger))
	req := httptest.NewRequestWithContext(auth.WithUser(t.Context(), &auth.User{ID: uuid.New(), Teams: []auth.Membership{{TeamID: w.team, Name: "ops", Role: "member"}}}), http.MethodGet,
		strings.Replace(path, "{id}", w.team.String(), 1)+"?"+query, http.NoBody)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func (w *chatWorld) list(t *testing.T, query string) api.Page[chatPerson] {
	t.Helper()
	rec := w.get(t, true, query)
	var page api.Page[chatPerson]
	if err := json.Unmarshal(rec.Body.Bytes(), &page); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("%s = %d %s, %v", query, rec.Code, rec.Body, err)
	}
	return page
}

// rows is each entry as "name in chat".
func rows(p api.Page[chatPerson]) []string {
	out := []string{}
	for _, c := range p.Items {
		chat := "?"
		if c.Chat != nil {
			chat = *c.Chat
		}
		out = append(out, c.Name+" in "+chat)
	}
	return out
}

// Someone is listed once for each chat they are in, by the name they go by
// there; one person's entries are found from any of them, whichever channel's,
// and two of one name are told apart. No account is given: here it is a phone
// number.
func TestWhoIsInChatsIsListedOnceAChat(t *testing.T) {
	w := newChatWorld(t)
	raj := w.joins(t, w.slack, "C1", "#finance", "U1", "Raj")
	w.joins(t, w.slack, "C2", "#sales", "U1", "Raj")
	family := w.joins(t, w.wapp, "91980000-1@g.us", "", "919800000001@s.whatsapp.net", "Raju")
	other := w.joins(t, w.slack, "C2", "#sales", "U2", "raj")
	w.joins(t, w.slack, "C1", "#finance", "U3", "")
	w.joins(t, w.slack, "C1", "#finance", "U9", "Scout")
	user := w.id(t, `INSERT INTO users (issuer, subject, name) VALUES ('dev', 'raj', 'Raj K') RETURNING id`)
	w.letIn(t, user, w.slack, "U1")
	w.letIn(t, user, w.wapp, "919800000001@s.whatsapp.net")
	agent := w.id(t, `INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps) VALUES ($1, 'scout', 'm', 1024, 'react', 5) RETURNING id`, w.team)
	w.id(t, `INSERT INTO bots (team_id, channel_id, agent_id, name, bot_ref) VALUES ($1, $2, $3, 'Scout', 'u9') RETURNING id`, w.team, w.slack, agent)
	theirs := w.id(t, `INSERT INTO teams (name) VALUES ('others') RETURNING id`)
	elsewhere := w.id(t, `INSERT INTO channels (team_id, provider, name) VALUES ($1, 'slack', 'Theirs') RETURNING id`, theirs)
	stranger := w.joins(t, elsewhere, "C1", "#secret", "U1", "Raj")
	w.letIn(t, user, elsewhere, "U1") // One user of both teams.

	for query, want := range map[string][]string{
		"":                                   {"raj in #sales", "Raj in #finance", "Raj in #sales", "Raju in ?"},
		"q=RAJU":                             {"Raju in ?"},
		"q=nobody":                           {},
		"name=RAJ":                           {"raj in #sales", "Raj in #finance", "Raj in #sales"},
		"name=ra":                            {},
		"name=raj+k":                         {},
		"name=raju&q=raj":                    {"Raju in ?"},
		"person=" + raj.String():             {"Raj in #finance", "Raj in #sales", "Raju in ?"},
		"person=" + family.String():          {"Raj in #finance", "Raj in #sales", "Raju in ?"},
		"person=" + other.String():           {"raj in #sales"},
		"person=" + stranger.String():        {},
		"person=" + raj.String() + "&q=raju": {"Raju in ?"},
		"person=" + uuid.NewString():         {},
	} {
		got := rows(w.list(t, query))
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("%q lists %q, want %q", query, got, want)
		}
	}

	all := w.list(t, "")
	accounts := map[uuid.UUID]int{}
	for _, p := range all.Items {
		accounts[p.AccountID]++
		if (p.UserID != nil) != (p.PersonID != other) {
			t.Errorf("%s is let in as %v", p.Name, p.UserID)
		}
	}
	if len(accounts) != 3 || accounts[raj] != 2 {
		t.Errorf("accounts = %v, want Raj's two entries as one account and two more", accounts)
	}
	body := w.get(t, true, "").Body.String()
	for _, secret := range []string{"919800000001", "@g.us", "U1", "C2", "#secret"} {
		if strings.Contains(body, secret) {
			t.Errorf("the list says %q: %s", secret, body)
		}
	}

	var paged []string
	query := "limit=1"
	for range len(all.Items) + 1 {
		page := w.list(t, query)
		paged = append(paged, rows(page)...)
		if page.NextCursor == nil {
			break
		}
		query = "limit=1&cursor=" + *page.NextCursor
	}
	if !slices.Equal(paged, rows(all)) {
		t.Errorf("a page at a time lists %q, want %q", paged, rows(all))
	}
}

// When someone last wrote, and that they left, are said, as nothing more is
// written of one who did.
func TestWhoIsInChatsSaysWhoWroteAndWhoLeft(t *testing.T) {
	w := newChatWorld(t)
	raj := w.joins(t, w.slack, "C1", "#finance", "U1", "Raj")
	if _, err := w.raw.Exec(t.Context(), `UPDATE chat_people SET title = 'Lead', is_bot = true, wrote_at = now(), left_at = now() WHERE id = $1`, raj); err != nil {
		t.Fatal(err)
	}
	w.joins(t, w.slack, "C1", "#finance", "U2", "Tom")
	got := w.list(t, "").Items
	if len(got) != 2 || got[0].LastWroteAt == nil || !got[0].Left || got[0].Title != "Lead" || !got[0].Bot || got[0].Provider != "slack" || got[0].Channel != "Acme Slack" {
		t.Errorf("Raj = %+v", got[0])
	}
	if got[1].LastWroteAt != nil || got[1].Left || got[1].Bot {
		t.Errorf("Tom = %+v", got[1])
	}
}

// Which chats there are is for those who may read every conversation.
func TestWhoIsInChatsNeedsEveryConversation(t *testing.T) {
	w := newChatWorld(t)
	w.joins(t, w.slack, "C1", "#finance", "U1", "Raj")
	if rec := w.get(t, false, ""); rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "finance") {
		t.Errorf("GET = %d %s, want a 403 that names no chat", rec.Code, rec.Body)
	}
	for query, says := range map[string]string{"person=raj": "person must be a uuid", "cursor=%25": "invalid cursor", "limit=0": "limit must be", "name=" + strings.Repeat("x", 201): "name is at most"} {
		if rec := w.get(t, true, query); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), says) {
			t.Errorf("%s = %d %s, want 400 saying %q", query, rec.Code, rec.Body, says)
		}
	}
}
