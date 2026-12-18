package channels

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A channel is given another agent to answer it by a PATCH: its bot's, or a
// custom channel's default. The dashboard channel names none, another team's
// agent is refused before anything is written, and an agent another bot of
// the channel already speaks for is a 409.
func TestAChannelIsGivenAnotherAgent(t *testing.T) {
	t.Parallel()

	teamID, next := uuid.New(), uuid.New()
	patch := func(s *pairStore, ch db.Channel, body string) (int, string) {
		rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
			http.MethodPatch, channelPath(teamID, ch.ID), body)
		return rec.Code, rec.Body.String()
	}
	body := `{"agent_id":"` + next.String() + `"}`

	t.Run("a bot's", func(t *testing.T) {
		t.Parallel()
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "number"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		if code, got := patch(s, ch, body); code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", code, got)
		}
		if b := s.bot(ch.ID); b.AgentID == nil || *b.AgentID != next || s.channels[0].DefaultAgentID != nil {
			t.Errorf("bot speaks for %v, channel default %v; want the bot given %s", b.AgentID, s.channels[0].DefaultAgentID, next)
		}
	})

	t.Run("a custom channel's default", func(t *testing.T) {
		t.Parallel()
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "orders"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		if code, got := patch(s, ch, body); code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", code, got)
		}
		if got := s.channels[0].DefaultAgentID; got == nil || *got != next {
			t.Errorf("default %v, want %s", got, next)
		}
	})

	// A null or malformed agent is no change and no agent: refused, nothing
	// written.
	for name, bad := range map[string]string{"null": `{"agent_id":null}`, "not an id": `{"agent_id":"triage"}`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "number"}
			s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
			if code, got := patch(s, ch, bad); code != http.StatusBadRequest || len(s.updates) != 0 {
				t.Errorf("PATCH %s = %d %q, wrote %d; want 400 and nothing written", bad, code, got, len(s.updates))
			}
		})
	}

	// An edit that leaves agent_id out keeps the agent, on a custom channel's
	// default and a bot's alike: only what was sent changes.
	t.Run("left out", func(t *testing.T) {
		t.Parallel()
		was := uuid.New()
		custom := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "orders", DefaultAgentID: &was}
		number := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "number"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{custom, number}}}
		s.keep(&db.Bot{ID: number.ID, TeamID: teamID, ChannelID: number.ID, Name: "number", AnswersIn: "everywhere", AgentID: &was})
		if code, got := patch(s, custom, `{"reply_mode":"events"}`); code != http.StatusOK {
			t.Fatalf("PATCH custom = %d %s", code, got)
		}
		if code, got := patch(s, number, `{"answers_in":"groups"}`); code != http.StatusOK {
			t.Fatalf("PATCH number = %d %s", code, got)
		}
		if c := s.channels[0]; c.ReplyMode != "events" || c.DefaultAgentID == nil || *c.DefaultAgentID != was {
			t.Errorf("custom: reply mode %q, default %v; want events and %s kept", c.ReplyMode, c.DefaultAgentID, was)
		}
		if b := s.bot(number.ID); b.AnswersIn != "groups" || b.AgentID == nil || *b.AgentID != was {
			t.Errorf("bot answers in %q for %v; want groups and %s kept", b.AnswersIn, b.AgentID, was)
		}
	})

	// A bot channel found with no bot as it is written is a fault: a 500,
	// and the store changed nothing (store.ErrNoBot rolls it back).
	t.Run("its bot gone", func(t *testing.T) {
		t.Parallel()
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "number"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		s.updateErr = store.ErrNoBot
		if code, got := patch(s, ch, body); code != http.StatusInternalServerError {
			t.Errorf("PATCH = %d %q; want 500", code, got)
		}
	})

	// null beside another change is no change of agent: the other is made,
	// and the agent stays.
	t.Run("null beside another change", func(t *testing.T) {
		t.Parallel()
		was := uuid.New()
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "custom", Name: "orders", DefaultAgentID: &was}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		if code, got := patch(s, ch, `{"agent_id":null,"reply_mode":"events"}`); code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", code, got)
		}
		if c := s.channels[0]; c.ReplyMode != "events" || c.DefaultAgentID == nil || *c.DefaultAgentID != was {
			t.Errorf("reply mode %q, default %v; want events and %s kept", c.ReplyMode, c.DefaultAgentID, was)
		}
	})

	t.Run("null beside another change, on a bot's channel", func(t *testing.T) {
		t.Parallel()
		ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: "whatsapp", Name: "number"}
		s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
		if code, got := patch(s, ch, `{"agent_id":null,"answers_in":"groups"}`); code != http.StatusOK {
			t.Fatalf("PATCH = %d %s", code, got)
		}
		if b := s.bot(ch.ID); b.AnswersIn != "groups" || b.AgentID != nil {
			t.Errorf("bot answers in %q for %v; want groups, its agent not sent", b.AnswersIn, b.AgentID)
		}
	})

	for name, c := range map[string]struct {
		provider string
		setup    func(*pairStore)
		code     int
		why      string
	}{
		"the dashboard's": {"dashboard", func(*pairStore) {}, http.StatusBadRequest, "names no agent"},
		"another team's": {
			"whatsapp", func(s *pairStore) { s.foreign = map[uuid.UUID]bool{next: true} },
			http.StatusBadRequest, "not an agent of this team",
		},
		"gone once read": {"whatsapp", func(s *pairStore) {
			s.updateErr = &pgconn.PgError{Code: "23503", ConstraintName: "bots_agent_fkey"}
		}, http.StatusBadRequest, "not an agent of this team"},
		"another bot's": {"whatsapp", func(s *pairStore) {
			s.updateErr = &pgconn.PgError{Code: "23505", ConstraintName: "bots_channel_agent_key"}
		}, http.StatusConflict, "already speaks for"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ch := db.Channel{ID: uuid.New(), TeamID: teamID, Provider: c.provider, Name: "x"}
			s := &pairStore{fakeStore: &fakeStore{channels: []db.Channel{ch}}}
			c.setup(s)
			code, got := patch(s, ch, body)
			if code != c.code || !strings.Contains(got, c.why) {
				t.Errorf("PATCH = %d %q; want %d saying %q", code, got, c.code, c.why)
			}
			if s.updateErr == nil && len(s.updates) != 0 {
				t.Errorf("a refused agent was written: %+v", s.updates)
			}
		})
	}
}

// Another team's agent is refused before the credentials are checked, so the
// provider is never asked about a channel that will not be made.
func TestAChannelOfAnotherTeamsAgentAsksNoProvider(t *testing.T) {
	t.Parallel()

	teamID, foreign := uuid.New(), uuid.New()
	s := &pairStore{fakeStore: &fakeStore{foreign: map[uuid.UUID]bool{foreign: true}}}
	rec := callWith(t, answersProviders(), "", s, newFakeSecrets(), &fakeAuthz{allowed: true}, memberOf(teamID, "admin"),
		http.MethodPost, "/teams/"+teamID.String()+"/channels",
		`{"agent_id":"`+foreign.String()+`","provider":"telegram","name":"x","credentials":{"bot_token":"1:a"}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not an agent of this team") || len(s.created) != 0 {
		t.Errorf("POST = %d %q, made %d; want 400 and nothing made", rec.Code, rec.Body, len(s.created))
	}
}
