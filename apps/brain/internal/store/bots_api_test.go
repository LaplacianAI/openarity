package store

import (
	"encoding/json"
	"errors"
	"fmt"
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

func botArg(ch db.Channel, agent uuid.UUID, name string) db.CreateAddedBotParams {
	return db.CreateAddedBotParams{TeamID: ch.TeamID, ChannelID: ch.ID, AgentID: &agent, Name: name}
}

// A channel with no account takes the first one a bot is in, and refuses a
// bot in another: nothing is added.
func TestABotTakesItsChannelsAccountOrIsRefused(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "slack", "acme slack", f.agent)

	if _, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), BotGuard{Account: "T0ACME"}); err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	if got := scalar[*string](t, s, `SELECT account_ref FROM channels WHERE id = $1`, ch.ID); deref(got) != "T0ACME" {
		t.Fatalf("the channel's account = %q, want the bot's", deref(got))
	}
	_, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "ops"), "ops"), BotGuard{Account: "T0OTHER"})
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
	_, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), BotGuard{
		Check: func(siblings []db.Bot, sharers []db.ListWhatsAppSharersRow) error {
			seen = siblings
			return refused
		},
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
	_, err := s.AddBot(t.Context(), db.CreateAddedBotParams{TeamID: f.team, ChannelID: custom, AgentID: &f.agent, Name: "x"}, BotGuard{})
	if !errors.Is(err, ErrProviderHasNoBots) {
		t.Errorf("AddBot on a custom channel = %v, want ErrProviderHasNoBots", err)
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
	if _, err := s.ChangeBot(t.Context(), other.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, BotGuard{}); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("ChangeBot through another channel = %v, want ErrNoRows", err)
	}
	ref := "SupportBot"
	got, err := s.ChangeBot(t.Context(), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name, BotRef: &ref}, BotGuard{})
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
	own, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), BotGuard{})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	if n, err := s.DeleteAddedBot(t.Context(), db.DeleteAddedBotParams{ID: ch.ID, ChannelID: ch.ID, TeamID: f.team}); err != nil || n != 0 {
		t.Errorf("deleting the first bot = %d, %v; want nothing deleted", n, err)
	}
	if n, err := s.DeleteAddedBot(t.Context(), db.DeleteAddedBotParams{ID: own.ID, ChannelID: ch.ID, TeamID: f.otherTeam}); err != nil || n != 0 {
		t.Errorf("deleting through another team = %d, %v; want nothing deleted", n, err)
	}
	if n, err := s.DeleteAddedBot(t.Context(), db.DeleteAddedBotParams{ID: own.ID, ChannelID: ch.ID, TeamID: f.team}); err != nil || n != 1 {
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
		if _, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, n), n), BotGuard{}); err != nil {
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

// A bot's platform user is one bot, in whichever team: a second bot that is
// the same user on the platform is refused, however it is made; the same
// user on another platform is another bot.
func TestABotUserIsOneBotOnItsPlatform(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ref := "SupportBot"
	first := connected(t, s, f.team, "telegram", "support tg", f.agent)
	if _, err := s.ChangeBot(t.Context(), first.ID, db.UpdateBotParams{ID: first.ID, TeamID: f.team, BotRef: &ref}, BotGuard{}); err != nil {
		t.Fatalf("naming the first bot: %v", err)
	}

	other := connected(t, s, f.otherTeam, "telegram", "legal tg", f.outside)
	arg := botArg(other, insertAgent(t, s, f.otherTeam, "clerk"), "clerk")
	arg.BotRef = &ref
	if _, err := s.AddBot(t.Context(), arg, BotGuard{}); !errors.Is(err, ErrBotTaken) {
		t.Errorf("adding the same user in another team = %v, want ErrBotTaken", err)
	}
	_, _, err := s.CreateChannelWithBot(t.Context(), db.CreateChannelParams{TeamID: f.otherTeam, Provider: "telegram", Name: "legal tg 2"},
		&db.CreateBotParams{AgentID: &f.outside, BotRef: &ref})
	if !errors.Is(err, ErrBotTaken) {
		t.Errorf("connecting a channel with the same user = %v, want ErrBotTaken", err)
	}
	if _, err := s.ChangeBot(t.Context(), other.ID, db.UpdateBotParams{ID: other.ID, TeamID: f.otherTeam, BotRef: &ref}, BotGuard{}); !errors.Is(err, ErrBotTaken) {
		t.Errorf("changing a bot to a taken user = %v, want ErrBotTaken", err)
	}
	if kept, err := s.NameBot(t.Context(), other.ID, "telegram", ref); err != nil || kept {
		t.Errorf("NameBot with a taken user = %v, %v; want not kept", kept, err)
	}

	slackCh := connected(t, s, f.otherTeam, "slack", "legal slack", insertAgent(t, s, f.otherTeam, "paralegal"))
	if kept, err := s.NameBot(t.Context(), slackCh.ID, "slack", ref); err != nil || !kept {
		t.Errorf("the same name on another platform = %v, %v; want kept", kept, err)
	}
}

// What runs before a bot's commit failing (its secret not kept) leaves no
// bot, and no change to one.
func TestABotWhoseSecretIsNotKeptIsNotSaved(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	sealed := errors.New("sealed")
	fail := func(db.Bot) error { return sealed }

	if _, err := s.AddBot(t.Context(), botArg(ch, insertAgent(t, s, f.team, "billing"), "billing"), BotGuard{After: fail}); !errors.Is(err, sealed) {
		t.Fatalf("AddBot = %v, want the after's error", err)
	}
	if n := scalar[int](t, s, `SELECT count(*) FROM bots WHERE channel_id = $1`, ch.ID); n != 1 {
		t.Errorf("%d bots, want the first alone", n)
	}
	name := "renamed"
	if _, err := s.ChangeBot(t.Context(), ch.ID, db.UpdateBotParams{ID: ch.ID, TeamID: f.team, Name: &name}, BotGuard{After: fail}); !errors.Is(err, sealed) {
		t.Fatalf("ChangeBot = %v, want the after's error", err)
	}
	if got := scalar[string](t, s, `SELECT name FROM bots WHERE id = $1`, ch.ID); got != ch.Name {
		t.Errorf("the bot is named %q, want it unchanged", got)
	}
}

// Two bots for one agent added at once: one is added, the other refused.
func TestTwoBotsForOneAgentAtOnceAddOne(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "telegram", "support tg", f.agent)
	agent := insertAgent(t, s, f.team, "billing")
	errs := make(chan error, 2)
	for i := range 2 {
		go func() {
			_, err := s.AddBot(t.Context(), botArg(ch, agent, fmt.Sprintf("billing %d", i)), BotGuard{})
			errs <- err
		}()
	}
	var added, refused int
	for range 2 {
		if err := <-errs; err == nil {
			added++
		} else {
			refused++
		}
	}
	if added != 1 || refused != 1 {
		t.Errorf("%d added, %d refused; want one each", added, refused)
	}
}

// The words a new or changed bot's must keep clear of are every bot's of
// the other channels on its number, not only their first bots'; and the
// channel's own word, changed through UpdateChannelOnItsNumber, is checked
// against its other bots.
func TestTheWordsOnANumberAreEveryBots(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	mine := connected(t, s, f.team, "whatsapp", "support line", f.agent)
	theirs := connected(t, s, f.otherTeam, "whatsapp", "legal line", f.outside)
	if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil {
		t.Fatalf("EnsureWhatsAppAccounts: %v", err)
	}
	phone := "9193" + uuid.NewString()[:8]
	onNumber(t, s, mine, phone, 1, new("@mine"))
	onNumber(t, s, theirs, phone, 2, new("@theirs"))
	word := "@bill"
	extra := botArg(theirs, insertAgent(t, s, f.otherTeam, "clerk"), "clerk")
	extra.TriggerWord = &word
	if _, err := s.AddBot(t.Context(), extra, BotGuard{}); err != nil {
		t.Fatalf("AddBot: %v", err)
	}

	var seen []db.ListWhatsAppSharersRow
	look := func(_ []db.Bot, sharers []db.ListWhatsAppSharersRow) error { seen = sharers; return nil }
	if _, err := s.AddBot(t.Context(), botArg(mine, insertAgent(t, s, f.team, "ops"), "ops"), BotGuard{Check: look}); err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	if len(seen) != 2 || deref(seen[1].TriggerWord) != "@bill" {
		t.Errorf("sharers = %+v, want both of the other channel's bots", seen)
	}

	var siblings []db.Bot
	sib := func(b []db.Bot, _ []db.ListWhatsAppSharersRow) error { siblings = b; return nil }
	if _, _, err := s.UpdateChannelOnItsNumber(t.Context(), db.UpdateChannelParams{ID: mine.ID, TeamID: f.team},
		db.UpdateBotParams{TriggerWord: &word}, sib); err != nil {
		t.Fatalf("UpdateChannelOnItsNumber: %v", err)
	}
	if len(siblings) != 1 || siblings[0].Name != "ops" {
		t.Errorf("the channel's word was checked against %+v, want its other bot", siblings)
	}
}

// A bot added to a WhatsApp channel through the bots API is one the linked
// device calls: the lease hands it to the connection with its agent and
// word, beside the first bot.
func TestABotAddedToAWhatsAppChannelIsLeased(t *testing.T) {
	t.Parallel()
	s := queryStore(t)
	f := newBotFixture(t, s)
	ch := connected(t, s, f.team, "whatsapp", "support line", f.agent)
	if err := s.EnsureWhatsAppAccounts(t.Context()); err != nil {
		t.Fatalf("EnsureWhatsAppAccounts: %v", err)
	}
	word := "@billing"
	arg := botArg(ch, insertAgent(t, s, f.team, "billing"), "billing")
	arg.TriggerWord = &word
	added, err := s.AddBot(t.Context(), arg, BotGuard{})
	if err != nil {
		t.Fatalf("AddBot: %v", err)
	}
	row := leased(t, s, "role-added-bot", 60, ch.ID)[ch.ID]
	var others []struct {
		AgentID     uuid.UUID `json:"agent_id"`
		TriggerWord string    `json:"trigger_word"`
	}
	if err := json.Unmarshal(row.OtherBots, &others); err != nil {
		t.Fatal(err)
	}
	if len(others) != 1 || others[0].AgentID != *added.AgentID || others[0].TriggerWord != word {
		t.Errorf("other bots = %+v, want the added bot with its agent and word", others)
	}
}
