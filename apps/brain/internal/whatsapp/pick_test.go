package whatsapp

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func botWith(word string) db.Bot {
	b := db.Bot{ID: uuid.New(), AnswersIn: "everywhere"}
	if word != "" {
		b.TriggerWord = &word
	}
	return b
}

func ids(bots []db.Bot) []uuid.UUID {
	var out []uuid.UUID
	for _, b := range bots {
		out = append(out, b.ID)
	}
	return out
}

// A message goes to each bot whose word it holds; with none, to the bot
// with no word; a channel's only bot gets every message, as before.
func TestAMessageGoesToTheBotsItsWordsCall(t *testing.T) {
	t.Parallel()

	help, bill, rest := botWith("@help"), botWith("@bill"), botWith("")
	bots := []db.Bot{help, bill, rest}
	for _, c := range []struct {
		text string
		want []db.Bot
	}{
		{"@help my order", []db.Bot{help}},
		{"@help and @bill, both", []db.Bot{help, bill}},
		{"@Bill?", []db.Bot{bill}},
		{"hello", []db.Bot{rest}},
		{"@billing is not @bill", []db.Bot{bill}},
	} {
		if got := pick(bots, c.text); !slices.Equal(ids(got), ids(c.want)) {
			t.Errorf("pick(%q) = %v, want %v", c.text, ids(got), ids(c.want))
		}
	}
	if got := pick([]db.Bot{help, bill}, "hello"); len(got) != 0 {
		t.Errorf("no word and no wordless bot picked %v, want none", ids(got))
	}
	only := botWith("@help")
	if got := pick([]db.Bot{only}, "hello"); !slices.Equal(ids(got), []uuid.UUID{only.ID}) {
		t.Errorf("a channel's only bot was not given the message: %v", ids(got))
	}
}

// The lease carries the channel's other bots; one it cannot read leaves the
// first bot answering alone.
func TestTheLeaseCarriesTheChannelsOtherBots(t *testing.T) {
	t.Parallel()

	other := uuid.New()
	raw, _ := json.Marshal([]map[string]any{{"id": other, "answers_in": "groups", "trigger_word": "@bill"}})
	r := db.LeaseWhatsAppAccountsRow{ChannelID: uuid.New(), TeamID: uuid.New(), BotID: uuid.New(), OtherBots: raw}
	got := settingsOf(r).others
	if len(got) != 1 || got[0].ID != other || deref(got[0].TriggerWord) != "@bill" || got[0].ChannelID != r.ChannelID {
		t.Errorf("others = %+v", got)
	}
	r.OtherBots = []byte("not json")
	if got := settingsOf(r).others; len(got) != 0 {
		t.Errorf("unreadable others = %+v, want none", got)
	}
}

// On a number other channels share, a bot answers only by a word of its own
// that no other channel's could share.
func TestOnASharedNumberOnlyABotWithItsOwnWordIsAddressed(t *testing.T) {
	t.Parallel()

	first := "@help"
	c := &conn{channel: db.Channel{ID: uuid.New(), TeamID: uuid.New()}}
	c.setSettings(settings{botID: uuid.New(), triggerWord: &first, others: []db.Bot{botWith("")}, sharedWords: []string{"@sales"}})
	targets, shared := c.addressed("hello")
	if !shared || len(targets) != 0 {
		t.Errorf("a wordless bot on a shared number was addressed: %d targets", len(targets))
	}
	targets, _ = c.addressed("@help please")
	if len(targets) != 1 || targets[0].Bot.ID != c.settings.botID {
		t.Errorf("targets = %+v, want the first bot", targets)
	}
}
