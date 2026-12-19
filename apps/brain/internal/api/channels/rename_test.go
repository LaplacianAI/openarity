package channels

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A channel is renamed by a PATCH of its name, trimmed, and nothing else
// changes; a name past the rules, or one for the dashboard's channel, is
// refused before anything is written; a name another channel of the team has
// is the name key's 409.
func TestAChannelIsRenamed(t *testing.T) {
	t.Parallel()

	teamID := uuid.New()
	patch := func(s *pairStore, ch db.Channel, body string) (int, string) {
		rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPatch, channelPath(teamID, ch.ID), body)
		return rec.Code, rec.Body.String()
	}
	slack := func() (*pairStore, db.Channel) {
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "telegram", Name: "Support TG"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		s.keep(&db.Bot{ID: ch.ID, TeamID: teamID, ChannelID: ch.ID, Name: "triage", AnswersIn: "everywhere"})
		return s, ch
	}

	t.Run("renamed", func(t *testing.T) {
		t.Parallel()
		s, ch := slack()
		code, got := patch(s, ch, `{"name":"  Orders bot  "}`)
		if code != http.StatusOK || !strings.Contains(got, `"name":"Orders bot"`) {
			t.Fatalf("PATCH = %d %s, want 200 with the trimmed name", code, got)
		}
		if len(s.updates) != 1 || s.updates[0].Name == nil || *s.updates[0].Name != "Orders bot" {
			t.Fatalf("updates %+v, want one naming Orders bot", s.updates)
		}
		u := s.updates[0]
		if u.SetReplyUrl || u.NotifyStrangers.Valid || u.ReplyMode != nil || u.DefaultAgentID != nil {
			t.Errorf("the rename changed more than the name: %+v", u)
		}
		if b := s.bot(ch.ID); b.Name != "triage" {
			t.Errorf("the bot is now %q, want it kept as triage", b.Name)
		}
	})

	t.Run("200 characters of any width", func(t *testing.T) {
		t.Parallel()
		s, ch := slack()
		name := strings.Repeat("名", names.Max)
		code, got := patch(s, ch, `{"name":"`+name+`"}`)
		if code != http.StatusOK || len(s.updates) != 1 || *s.updates[0].Name != name {
			t.Fatalf("PATCH = %d %s, want 200 naming %d characters", code, got, names.Max)
		}
	})

	for name, c := range map[string]struct {
		provider, body, want string
	}{
		"empty":            {"telegram", `{"name":"   "}`, api.NameRule},
		"too long":         {"telegram", `{"name":"` + strings.Repeat("a", 201) + `"}`, api.NameRule},
		"201 characters":   {"telegram", `{"name":"` + strings.Repeat("名", 201) + `"}`, api.NameRule},
		"a NUL":            {"telegram", `{"name":"Acme\u0000Slack"}`, api.NameRule},
		"a newline":        {"telegram", `{"name":"Acme\nSlack"}`, api.NameRule},
		"the dashboard's":  {"dashboard", `{"name":"Web"}`, "the dashboard channel keeps its name"},
		"with other parts": {"dashboard", `{"name":"Web","reply_mode":"thread"}`, "the dashboard channel keeps its name"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: c.provider, Name: "was"}
			s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
			code, got := patch(s, ch, c.body)
			if code != http.StatusBadRequest || !strings.Contains(got, c.want) || len(s.updates) != 0 {
				t.Errorf("PATCH = %d %q, wrote %d; want 400 %q and nothing written", code, got, len(s.updates), c.want)
			}
		})
	}

	t.Run("taken", func(t *testing.T) {
		t.Parallel()
		s, ch := slack()
		s.updateErr = &pgconn.PgError{Code: "23505", ConstraintName: "channels_team_name_key"}
		code, got := patch(s, ch, `{"name":"Acme Slack"}`)
		if code != http.StatusConflict || !strings.Contains(got, "a channel with that name already exists") {
			t.Errorf("PATCH = %d %q, want 409 saying the name is taken", code, got)
		}
	})
}
