package store

import (
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// connected is a channel of provider made as the API makes one, with its
// first bot for agent.
func connected(t *testing.T, s *Store, team uuid.UUID, provider, name string, agent uuid.UUID) db.Channel {
	t.Helper()
	ch, _, err := s.CreateChannelWithBot(t.Context(), db.CreateChannelParams{TeamID: team, Provider: provider, Name: name},
		&db.CreateBotParams{AgentID: &agent})
	if err != nil {
		t.Fatalf("CreateChannelWithBot: %v", err)
	}
	return ch
}

func botArg(ch db.Channel, agent uuid.UUID, name string) db.CreateOwnBotParams {
	return db.CreateOwnBotParams{TeamID: ch.TeamID, ChannelID: ch.ID, AgentID: &agent, Name: name}
}

// A channel with no account takes the first one a bot is in, and refuses a
// bot in another: nothing is added.
func TestABotTakesItsChannelsAccountOrIsRefused(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "slack", "acme slack", f.agent)

	if _, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), "T0ACME", nil); err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	if got := scalar[*string](t, s, `SELECT account_ref FROM channels WHERE id = $1`, ch.ID); deref(got) != "T0ACME" {
		t.Fatalf("the channel's account = %q, want the bot's", deref(got))
	}
	_, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "ops"), "ops"), "T0OTHER", nil)
	var other *OtherAccountError
	if !errors.As(err, &other) || other.Channel != "T0ACME" || other.Bot != "T0OTHER" {
		t.Fatalf("AddBot in another workspace = %v, want OtherAccountError", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, ch.ID); n != 2 {
		t.Errorf("%d bots, want the first and billing only", n)
	}
}

// The word check sees every other bot of the channel, and a refusal adds
// nothing.
func TestTheWordCheckSeesTheOtherBots(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "whatsapp", "support line", f.agent)

	refused := errors.New("taken")
	var seen []db.Bot
	_, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), "",
		func(siblings []db.Bot, sharers []db.ListWhatsAppSharersRow) error {
			seen = siblings
			return refused
		})
	if !errors.Is(err, refused) {
		t.Fatalf("AddBot = %v, want the check's refusal", err)
	}
	if len(seen) != 1 || seen[0].ID != ch.ID {
		t.Errorf("the check saw %v, want the channel's first bot", seen)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, ch.ID); n != 1 {
		t.Errorf("%d bots after a refusal, want 1", n)
	}
}

// Custom and dashboard channels take no bots.
func TestAChannelWithNoBotsIsRefusedOne(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	custom := insertCustomChannel(t, s, f.team, "orders", &f.agent)
	_, err := s.AddBot(t.Context(), db.CreateOwnBotParams{TeamID: f.team, ChannelID: custom, AgentID: &f.agent, Name: "x"}, "", nil)
	if !errors.Is(err, ErrNoBots) {
		t.Errorf("AddBot on a custom channel = %v, want ErrNoBots", err)
	}
}

// A bot is changed only through its own channel and team; another's is
// not found, and nothing changes.
func TestABotIsChangedOnlyThroughItsChannel(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	other := connected(t, s, f.team, "telegram", "sales tg", insertAgent(t, s, f.team, "sales"))

	name := "renamed"
	if _, err := s.ChangeBot(t.Context(), other.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, "", nil); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("ChangeBot through another channel = %v, want ErrNoRows", err)
	}
	ref := "SupportBot"
	got, err := s.ChangeBot(t.Context(), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name, BotRef: &ref}, "", nil)
	if err != nil || got.Name != name || deref(got.BotRef) != ref {
		t.Fatalf("ChangeBot = %+v, %v; want the new name and user", got, err)
	}
}

// The first bot, with its channel's id, is never removed alone; one of its
// own is.
func TestOnlyABotOfItsOwnIsDeleted(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	own, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), "", nil)
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	if n, err := s.DeleteOwnBot(t.Context(), db.DeleteOwnBotParams{ID: ch.ID, ChannelID: ch.ID, TeamID: f.team}); err != nil || n != 0 {
		t.Errorf("deleting the first bot = %d, %v; want nothing deleted", n, err)
	}
	if n, err := s.DeleteOwnBot(t.Context(), db.DeleteOwnBotParams{ID: own.ID, ChannelID: ch.ID, TeamID: f.otherTeam}); err != nil || n != 0 {
		t.Errorf("deleting through another team = %d, %v; want nothing deleted", n, err)
	}
	if n, err := s.DeleteOwnBot(t.Context(), db.DeleteOwnBotParams{ID: own.ID, ChannelID: ch.ID, TeamID: f.team}); err != nil || n != 1 {
		t.Errorf("deleting a bot of its own = %d, %v; want it deleted", n, err)
	}
}

// A channel's bots are listed oldest first, the first bot first, and the
// channel list says how many it has and whose they are.
func TestAChannelsBotsAreListedAndCounted(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	for _, n := range []string{"billing", "ops", "sales"} {
		if _, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, n), n), "", nil); err != nil {
			t.Fatalf("AddBot %s: %v", n, err)
		}
	}
	rows, err := s.ListChannelBots(t.Context(), db.ListChannelBotsParams{ChannelID: ch.ID, TeamID: f.team, PageSize: 10})
	if err != nil || len(rows) != 4 || rows[0].Bot.ID != ch.ID || rows[0].AgentName != "ledger" || rows[3].AgentName != "sales" {
		t.Fatalf("ListChannelBots = %+v, %v; want the first bot first, then each in order", rows, err)
	}
	list, err := s.ListChannelsByTeam(t.Context(), db.ListChannelsByTeamParams{TeamID: f.team, PageSize: 10, Moderator: true})
	if err != nil {
		t.Fatalf("ListChannelsByTeam: %v", err)
	}
	for _, r := range list {
		if r.Channel.ID != ch.ID {
			continue
		}
		if r.BotCount != 4 || len(r.BotAgents) != 3 || r.BotAgents[0] != "ledger" || r.BotAgents[2] != "ops" {
			t.Errorf("listed with %d bots, agents %v; want 4 and the first three", r.BotCount, r.BotAgents)
		}
		return
	}
	t.Fatal("the channel is not listed")
}
