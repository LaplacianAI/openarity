package channels

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type identifyStore struct {
	rows     []db.ListBotsToIdentifyRow
	refs     map[uuid.UUID]string
	accounts map[uuid.UUID]string
	taken    map[string]bool
}

func (s *identifyStore) ListBotsToIdentify(context.Context, []string) ([]db.ListBotsToIdentifyRow, error) {
	return s.rows, nil
}

// NameBot keeps the user unless taken marks it another bot's already.
func (s *identifyStore) NameBot(_ context.Context, id uuid.UUID, _, ref string) (bool, error) {
	if s.taken[ref] {
		return false, nil
	}
	s.refs[id] = ref
	return true, nil
}

func (s *identifyStore) SetChannelAccount(_ context.Context, arg db.SetChannelAccountParams) error {
	s.accounts[arg.ID] = arg.AccountRef
	return nil
}

// A bot connected before the brain kept who it is is named once at start,
// and its channel given the workspace it is in; a channel that already
// holds another is left as it is, and the log says so.
func TestABotConnectedBeforeIsNamedOnce(t *testing.T) {
	t.Parallel()

	team := uuid.New()
	fresh := db.ListBotsToIdentifyRow{ID: uuid.New(), ChannelID: uuid.New(), TeamID: team, Provider: "slack"}
	elsewhere := db.ListBotsToIdentifyRow{ID: uuid.New(), ChannelID: uuid.New(), TeamID: team, Provider: "slack", AccountRef: new("T0OTHER99")}
	s := &identifyStore{rows: []db.ListBotsToIdentifyRow{fresh, elsewhere}, refs: map[uuid.UUID]string{}, accounts: map[uuid.UUID]string{}}
	sec := newFakeSecrets()
	for _, r := range s.rows {
		sec.put[gateway.BotSecretPath(team, r.ID)] = map[string]string{slack.KeyBotToken: "xoxb-1-2-abc"}
	}
	var logged bytes.Buffer
	n, err := Identify(t.Context(), slog.New(slog.NewTextHandler(&logged, nil)), s, sec,
		providers{"slack": slack.New(), "telegram": telegram.New()}, []string{"slack", "telegram"}, knownSlackBot().client())
	if err != nil || n != 2 {
		t.Fatalf("Identify = %d, %v; want both named", n, err)
	}
	if s.refs[fresh.ID] != "U0BOT1234" || s.accounts[fresh.ChannelID] != "T061EG9R6" {
		t.Errorf("refs %v accounts %v: want the bot's user and its channel's workspace", s.refs, s.accounts)
	}
	if _, set := s.accounts[elsewhere.ChannelID]; set || !strings.Contains(logged.String(), "another account") {
		t.Errorf("a channel holding another workspace was changed, or not logged: %v\n%s", s.accounts, logged.String())
	}
}

// A Telegram bot is named by its username, and has no account to give.
func TestATelegramBotIsNamedByItsUsername(t *testing.T) {
	t.Parallel()

	row := db.ListBotsToIdentifyRow{ID: uuid.New(), ChannelID: uuid.New(), TeamID: uuid.New(), Provider: "telegram"}
	s := &identifyStore{rows: []db.ListBotsToIdentifyRow{row}, refs: map[uuid.UUID]string{}, accounts: map[uuid.UUID]string{}}
	sec := newFakeSecrets()
	sec.put[gateway.BotSecretPath(row.TeamID, row.ID)] = map[string]string{telegram.KeyBotToken: botToken}
	n, err := Identify(t.Context(), discardLogger(), s, sec, providers{"telegram": telegram.New()}, []string{"telegram"},
		knownBot().client())
	if err != nil || n != 1 || s.refs[row.ID] != "OpenarityBot" || len(s.accounts) != 0 {
		t.Errorf("Identify = %d, %v; refs %v accounts %v", n, err, s.refs, s.accounts)
	}
}

// A bot is left unnamed, and counted as such, when its credentials cannot be
// read, its platform does not answer, or another bot on the platform is its
// user already.
func TestABotThatCannotBeNamedIsLeftAsItIs(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		secrets bool
		tg      *telegramAPI
		taken   bool
	}{
		"no credentials":   {false, knownBot(), false},
		"a platform error": {true, &telegramAPI{status: http.StatusBadGateway, body: "busy"}, false},
		"taken":            {true, knownBot(), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row := db.ListBotsToIdentifyRow{ID: uuid.New(), ChannelID: uuid.New(), TeamID: uuid.New(), Provider: "telegram"}
			s := &identifyStore{
				rows: []db.ListBotsToIdentifyRow{row}, refs: map[uuid.UUID]string{},
				accounts: map[uuid.UUID]string{}, taken: map[string]bool{"OpenarityBot": c.taken},
			}
			sec := newFakeSecrets()
			if c.secrets {
				sec.put[gateway.BotSecretPath(row.TeamID, row.ID)] = map[string]string{telegram.KeyBotToken: botToken}
			}
			n, err := Identify(t.Context(), discardLogger(), s, sec, providers{"telegram": telegram.New()}, []string{"telegram"},
				c.tg.client())
			if err != nil || n != 0 || len(s.refs) != 0 {
				t.Errorf("Identify = %d, %v, refs %v; want none named", n, err, s.refs)
			}
		})
	}
}
