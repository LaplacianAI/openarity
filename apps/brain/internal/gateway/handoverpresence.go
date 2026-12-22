package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A bot is on record in a conversation once a message of it was delivered
// through that bot. The first message of a Slack thread never is, for a bot
// it does not name: that copy is no conversation of that bot's, and the
// answering bot's own post is never read back. So before a post's hand-overs
// are decided, the platform is asked about each agent whose bot is not on
// record: apart from the decision, whose transaction holds the conversation
// and must not wait on a platform.

// presenceFor bounds asking, every name at once: the reply is sent after it.
const presenceFor = 3 * time.Second

// Presence is what the platforms said of bots not on record in a
// conversation, by bot. One with no entry was not asked about, or is not in
// the chat.
type Presence map[uuid.UUID]BotPresence

// BotPresence is one bot's place in a conversation.
type BotPresence int

const (
	// BotPresent is a bot the platform says is in the chat.
	BotPresent BotPresence = iota + 1
	// BotUnknown is one the platform would not or could not say of.
	BotUnknown
)

// InChatAsker is whether a bot is in a conversation, as its platform tells
// that bot (Chats). ErrCannot is a platform with no way to ask.
type InChatAsker interface {
	InChat(ctx context.Context, team, channel, bot uuid.UUID, provider, conversation string) (bool, error)
}

// AskPresence asks the platform about the bots of the agents a post names in
// its hand_to, only where the answer decides whether the agent can be handed
// to. Not knowing is kept and logged, never an error: the reply is sent
// whatever a platform does.
func AskPresence(
	ctx context.Context, logger *slog.Logger, q HandoverReads, ask InChatAsker, reg Registry, runID uuid.UUID, names []string,
) (Presence, error) {
	hand, _, _ := uniqueNames(names)
	if len(hand) == 0 {
		return Presence{}, nil
	}
	c, err := handoverContext(ctx, q, runID)
	if err != nil {
		return nil, err
	}
	ho, channel := handoverOf(reg, c)
	if ho == nil || !c.Handovers || !c.TopLevel || c.ChainStoppedAt != nil {
		return Presence{}, nil
	}
	var bots []uuid.UUID
	for _, name := range hand {
		n, err := lookupNamed(ctx, q, c, channel, name)
		if err != nil {
			return nil, err
		}
		if n.bot != nil && presenceDecides(ho, SessionKind(c.SessionKind), *n.bot) {
			bots = append(bots, n.bot.ID)
		}
	}

	ctx, cancel := context.WithTimeout(ctx, presenceFor)
	defer cancel()
	said := make([]BotPresence, len(bots))
	var wg sync.WaitGroup
	for i, bot := range bots {
		wg.Go(func() {
			in, err := inChat(ctx, ask, c, channel, bot)
			switch {
			case errors.Is(err, ErrCannot):
			case err != nil:
				said[i] = BotUnknown
				logger.WarnContext(ctx, "gateway: whether a bot is in the chat could not be checked",
					"run", runID, "bot", bot, "err", err)
			case in:
				said[i] = BotPresent
			}
		})
	}
	wg.Wait()
	out := Presence{}
	for i, bot := range bots {
		if said[i] != 0 {
			out[bot] = said[i]
		}
	}
	return out, nil
}

// inChat asks about one bot. A panic reading an answer is not knowing: it is
// on a goroutine of its own, which nothing else recovers.
func inChat(ctx context.Context, ask InChatAsker, c db.HandoverContextRow, channel, bot uuid.UUID) (in bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			in, err = false, fmt.Errorf("asking the platform: %v", r)
		}
	}()
	return ask.InChat(ctx, c.TeamID, channel, bot, deref(c.Provider), deref(c.Conversation))
}

// presenceDecides is whether the agent could be handed to if its bot were in
// the chat, and cannot be as things are on record.
func presenceDecides(ho Handover, kind SessionKind, b db.HandoverAgentBotRow) bool {
	bot := handoverBot(b, 0)
	if ok, _ := ho.CanHandTo(kind, bot); ok {
		return false
	}
	bot.InChat = true
	ok, _ := ho.CanHandTo(kind, bot)
	return ok
}
