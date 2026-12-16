package gateway

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

func noFiles(context.Context, []Attachment) ([]Stored, []string) { return nil, nil }

// The channel's scope goes with what is received: a stranger outside it is
// not queued, and the inbox decides answering by the same scope.
func TestAReceivedMessageIsTakenByItsChannelsScope(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	s, sink := newFakeSenders(), &fakeSink{}
	r := NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	p, _ := reg.Get("chat")
	agent := uuid.New()
	tg := botTarget(AnswersInGroups, new("@Fduv"))
	tg.Bot.AgentID = &agent
	ch := tg.Channel

	if err := r.Receive(t.Context(), p, tg, []Inbound{message("u-new", "Asha")}, noFiles); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if len(s.recorded) != 0 {
		t.Error("a stranger in a direct chat was queued by a channel that answers in groups")
	}

	s.link(ch.ID, "u-1", uuid.New())
	if err := r.Receive(t.Context(), p, tg, []Inbound{message("u-1", "Asha")}, noFiles); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if sink.channel.AnswersIn != AnswersInGroups || sink.channel.TriggerWord != "@Fduv" || sink.channel.ID != ch.ID {
		t.Errorf("the inbox was handed %+v; want the channel with its bot's scope and word", sink.channel)
	}
	if sink.channel.BotID == nil || *sink.channel.BotID != tg.Bot.ID ||
		sink.channel.AgentID == nil || *sink.channel.AgentID != agent {
		t.Errorf("the inbox was handed bot %v and agent %v; want the bot it was sent to and its agent",
			sink.channel.BotID, sink.channel.AgentID)
	}
}

// A channel with no bots, a custom one, is answered by the agent it names:
// the inbox is handed that agent and no bot.
func TestABotlessChannelIsAnsweredByItsDefaultAgent(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	s, sink := newFakeSenders(), &fakeSink{}
	r := NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	p, _ := reg.Get("chat")
	agent := uuid.New()
	tg := Target{Channel: db.Channel{ID: uuid.New(), TeamID: uuid.New(), Provider: "chat", DefaultAgentID: &agent}}
	s.link(tg.Channel.ID, "u-1", uuid.New())

	if err := r.Receive(t.Context(), p, tg, []Inbound{message("u-1", "Asha")}, noFiles); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if sink.channel.BotID != nil || sink.channel.AgentID == nil || *sink.channel.AgentID != agent {
		t.Errorf("the inbox was handed bot %v and agent %v; want no bot and the channel's agent %s",
			sink.channel.BotID, sink.channel.AgentID, agent)
	}
}

// A sender moved to another user between being resolved and delivered is
// resolved and delivered again here, once, as a Slack tap is never sent
// twice; the message's files are fetched once. A second move is left to the
// platform's retry.
func TestADeliveryWhoseSenderMovedIsResolvedAgainOnce(t *testing.T) {
	t.Parallel()

	reg, err := NewRegistry(stubProvider{name: "chat"})
	if err != nil {
		t.Fatal(err)
	}
	p, _ := reg.Get("chat")
	tg := botTarget(AnswersInDirect, nil)
	ch := tg.Channel
	fetches := 0
	files := func(context.Context, []Attachment) ([]Stored, []string) { fetches++; return nil, nil }

	s, sink := newFakeSenders(), &fakeSink{first: ErrSenderGone}
	s.link(ch.ID, "u-1", uuid.New())
	r := NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	if err := r.Receive(t.Context(), p, tg, []Inbound{message("u-1", "Asha")}, files); err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if len(sink.batches) != 2 || fetches != 1 {
		t.Errorf("delivered %d times, fetched files %d times; want twice, and once", len(sink.batches), fetches)
	}

	sink = &fakeSink{err: ErrSenderGone}
	r = NewReceiver(slog.New(slog.NewTextHandler(io.Discard, nil)), s, reg, sink, nil)
	if err := r.Receive(t.Context(), p, tg, []Inbound{message("u-1", "Asha")}, files); !errors.Is(err, ErrSenderGone) || len(sink.batches) != 2 {
		t.Errorf("moved twice: %v after %d tries; want ErrSenderGone after two", err, len(sink.batches))
	}
}

// botTarget is a channel and its bot, of the channel's id, answering where
// and called by word.
func botTarget(where AnswersIn, word *string) Target {
	ch := db.Channel{ID: uuid.New(), TeamID: uuid.New(), Provider: "chat", NotifyStrangers: true}
	return Target{Channel: ch, Bot: &db.Bot{
		ID: ch.ID, TeamID: ch.TeamID, ChannelID: ch.ID, AnswersIn: string(where), TriggerWord: word,
	}}
}
