package gateway_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/slack"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/telegram"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// reads is a Slack thread's run, with an agent for each name, whose bot is
// not on record there and has the id of its name in bots.
type reads struct {
	bots map[string]uuid.UUID
	ids  map[uuid.UUID]string
	// as changes the run's context, when set.
	as func(*db.HandoverContextRow)
	// made and spent are its chain's, when it has one.
	made  int32
	spent int64
	// teamReads is how often the team's agents were all read.
	teamReads int
}

func newReads(names ...string) *reads {
	r := &reads{bots: map[string]uuid.UUID{}, ids: map[uuid.UUID]string{}}
	for _, n := range names {
		r.bots[n] = uuid.New()
	}
	return r
}

func (r *reads) HandoverContext(context.Context, db.HandoverContextParams) (db.HandoverContextRow, error) {
	provider, conversation, channel := "slack", "C1:1.1", uuid.New()
	asking := uuid.New()
	c := db.HandoverContextRow{
		AgentID:     &asking,
		SessionKind: string(gateway.SessionThread), Conversation: &conversation, Provider: &provider,
		ChannelID: &channel, Handovers: true, TopLevel: true,
	}
	if r.as != nil {
		r.as(&c)
	}
	return c, nil
}

func (r *reads) HandoverAgent(_ context.Context, a db.HandoverAgentParams) (db.HandoverAgentRow, error) {
	id := uuid.New()
	r.ids[id] = a.Name
	if r.bots[a.Name] == uuid.Nil {
		return db.HandoverAgentRow{}, pgx.ErrNoRows
	}
	return db.HandoverAgentRow{ID: id, Name: a.Name}, nil
}

func (r *reads) HandoverAgentNames(context.Context, uuid.UUID) ([]db.HandoverAgentNamesRow, error) {
	r.teamReads++
	return nil, nil
}

func (r *reads) HandoverAgentBot(_ context.Context, a db.HandoverAgentBotParams) (db.HandoverAgentBotRow, error) {
	return db.HandoverAgentBotRow{ID: r.bots[r.ids[a.AgentID]]}, nil
}

func (r *reads) ChainHandovers(context.Context, uuid.UUID) (db.ChainHandoversRow, error) {
	return db.ChainHandoversRow{Made: r.made, NextHop: r.made + 1}, nil
}

func (r *reads) ChainSpent(context.Context, uuid.UUID) (int64, error) { return r.spent, nil }

func (r *reads) ChatPeople(context.Context, db.ChatPeopleParams) ([]db.ChatPeopleRow, error) {
	return nil, nil
}

func (r *reads) ChatReadAll(context.Context, db.ChatReadAllParams) (bool, error) {
	return false, pgx.ErrNoRows
}

func (r *reads) PeopleNamed(context.Context, db.PeopleNamedParams) ([]db.PeopleNamedRow, error) {
	return nil, nil
}

type askerFunc func(ctx context.Context, bot uuid.UUID) (bool, error)

func (f askerFunc) InChat(ctx context.Context, as gateway.ChannelBot, _ string) (bool, error) {
	return f(ctx, as.Bot)
}

func presence(t *testing.T, r *reads, log *bytes.Buffer, ask askerFunc, names ...string) gateway.Presence {
	t.Helper()
	reg, err := gateway.NewRegistry(slack.New())
	if err != nil {
		t.Fatal(err)
	}
	got, err := gateway.AskPresence(t.Context(), slog.New(slog.NewTextHandler(log, nil)), r, ask, reg, uuid.New(), names)
	if err != nil {
		t.Fatalf("AskPresence: %v", err)
	}
	return got
}

// Three bots are asked about at once, and one that never answers costs the
// reply three seconds and only itself.
func TestBotsAreAskedAboutAtOnceAndNotForLong(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReads("a", "b", "c")
		var log bytes.Buffer
		began := time.Now()
		got := presence(t, r, &log, func(ctx context.Context, bot uuid.UUID) (bool, error) {
			if bot == r.bots["c"] {
				<-ctx.Done()
				return false, ctx.Err()
			}
			time.Sleep(2 * time.Second)
			return true, nil
		}, "a", "b", "c")
		if took := time.Since(began); took != 3*time.Second {
			t.Errorf("asking took %s, want 3s", took)
		}
		want := gateway.Presence{r.bots["a"]: gateway.BotPresent, r.bots["b"]: gateway.BotPresent, r.bots["c"]: gateway.BotUnknown}
		if !maps.Equal(got, want) {
			t.Errorf("presence = %v, want %v", got, want)
		}
		if n := strings.Count(log.String(), "could not be checked"); n != 1 {
			t.Errorf("logged %d times, want once: %s", n, &log)
		}
	})
}

// A bot not in the chat, and a platform with no way to ask, are no entry: the
// name is the mention it was. A panic reading an answer is not knowing.
func TestWhatIsNotAPresenceIsNotKept(t *testing.T) {
	t.Parallel()
	r := newReads("a", "b", "c")
	got := presence(t, r, &bytes.Buffer{}, func(_ context.Context, bot uuid.UUID) (bool, error) {
		switch bot {
		case r.bots["a"]:
			return false, nil
		case r.bots["b"]:
			return false, errors.Join(errors.New("slack"), gateway.ErrCannot)
		}
		panic("an answer of no known shape")
	}, "a", "b", "c")
	if want := (gateway.Presence{r.bots["c"]: gateway.BotUnknown}); !maps.Equal(got, want) {
		t.Errorf("presence = %v, want %v", got, want)
	}
}

// A run that hands nothing over asks nothing.
func TestARunThatHandsNothingOverAsksNothing(t *testing.T) {
	t.Parallel()
	stopped, chain := time.Now(), uuid.New()
	inChain := func(c *db.HandoverContextRow) { c.ChainID, c.MaxHandovers, c.ChainBudget = &chain, 5, 100 }
	for name, as := range map[string]func(*db.HandoverContextRow){
		"a delegate":              func(c *db.HandoverContextRow) { c.TopLevel = false },
		"a chain that is stopped": func(c *db.HandoverContextRow) { inChain(c); c.ChainStoppedAt = &stopped },
		"a chain at its limit":    func(c *db.HandoverContextRow) { inChain(c); c.MaxHandovers = 2 },
		"a chain that is spent":   func(c *db.HandoverContextRow) { inChain(c); c.ChainBudget = 50 },
		"hand-overs off":          func(c *db.HandoverContextRow) { c.Handovers = false },
		"a direct chat":           func(c *db.HandoverContextRow) { c.SessionKind = string(gateway.SessionDirect) },
		"the orchestrator":        func(c *db.HandoverContextRow) { c.AgentID = nil },
		"no channel":              func(c *db.HandoverContextRow) { c.ChannelID = nil },
	} {
		r := newReads("a")
		r.as, r.made, r.spent = as, 2, 50
		presence(t, r, &bytes.Buffer{}, func(context.Context, uuid.UUID) (bool, error) {
			t.Errorf("%s: the platform was asked", name)
			return true, nil
		}, "a")
	}
}

// A chain with hand-overs and budget left is asked about as any other.
func TestAChainWithRoomIsAskedAbout(t *testing.T) {
	t.Parallel()
	r, chain := newReads("a"), uuid.New()
	r.as = func(c *db.HandoverContextRow) { c.ChainID, c.MaxHandovers, c.ChainBudget = &chain, 5, 100 }
	r.made, r.spent = 4, 99
	got := presence(t, r, &bytes.Buffer{}, func(context.Context, uuid.UUID) (bool, error) { return true, nil }, "a")
	if got[r.bots["a"]] != gateway.BotPresent {
		t.Errorf("presence = %v, want the bot in the chat", got)
	}
}

// refusing answers every request with an HTTP refusal, as Telegram does of a
// group the bot is not in.
type refusing struct{}

func (refusing) Post(_ context.Context, _ uuid.UUID, req gateway.OutboundRequest) error {
	return req.Refused(403, []byte(`{"ok":false,"error_code":403,"description":"Forbidden: bot was kicked"}`))
}

type anySecret struct{}

func (anySecret) Get(context.Context, string, string) (string, error) { return "102", nil }

// A platform's refusal reaches the provider that takes one for an answer.
func TestARefusalIsReadWhereItIsAnAnswer(t *testing.T) {
	t.Parallel()
	reg, err := gateway.NewRegistry(telegram.New())
	if err != nil {
		t.Fatal(err)
	}
	in, err := gateway.NewChats(anySecret{}, reg, refusing{}).
		InChat(t.Context(), gateway.ChannelBot{Team: uuid.New(), Channel: uuid.New(), Bot: uuid.New(), Provider: "telegram"}, "-100123")
	if in || err != nil {
		t.Errorf("InChat = %v, %v; want a clear no", in, err)
	}
}

// said is a platform that answers everything with one body.
type said string

func (b said) Post(_ context.Context, _ uuid.UUID, r gateway.OutboundRequest) error {
	return r.Accepted(http.StatusOK, []byte(b))
}

// A no that asking again would not change is a Refusal in words for a person;
// one that may pass is not.
func TestWhyABotsPlaceIsNotSaidIsToldApart(t *testing.T) {
	t.Parallel()
	reg, err := gateway.NewRegistry(slack.New())
	if err != nil {
		t.Fatal(err)
	}
	for body, want := range map[string]string{
		`{"ok":false,"error":"missing_scope","needed":"groups:read"}`: "slack said missing_scope (the app needs groups:read)",
		`{"ok":false,"error":"internal_error"}`:                       "",
	} {
		_, err := gateway.NewChats(anySecret{}, reg, said(body)).
			InChat(t.Context(), gateway.ChannelBot{Team: uuid.New(), Channel: uuid.New(), Bot: uuid.New(), Provider: "slack"}, "C0123ABCD")
		var refused *gateway.Refusal
		if err == nil || errors.As(err, &refused) != (want != "") || (refused != nil && refused.Msg != want) {
			t.Errorf("%s = %#v, want the refusal %q", body, err, want)
		}
	}
}

// The team's agents are read once a post, however many names are none of them.
func TestTheTeamIsReadOnceForNamesItDoesNotKnow(t *testing.T) {
	r := newReads("a")
	var log bytes.Buffer
	presence(t, r, &log, func(context.Context, uuid.UUID) (bool, error) { return true, nil }, "x", "y", "a", "z")
	if r.teamReads != 1 {
		t.Errorf("the team was read %d times, want once", r.teamReads)
	}
}
