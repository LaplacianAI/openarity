package triggers

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A schedule speaks through its agent's own bot, as an agent handed work does:
// posted by another's, a person tagging whoever posted would reach an agent
// that never wrote it. So a place is one agent's to answer in, checked when a
// schedule is made and when its agent changes. A bot found to be in a place is
// kept with the schedule's own conversation (session_bots), which is what each
// run reads (CreateTriggeredRun): firing asks no platform.

// A speaker is an agent and the bot it answers through on each channel.
type speaker struct {
	id   uuid.UUID
	name string
	// bots is by channel, nil on one where it has no bot. A channel not in it
	// has no bots at all: any agent answers there.
	bots map[uuid.UUID]*uuid.UUID
}

// speakerOf is agent's bots in the team, on one channel when it is set. nil
// is no agent named, whose schedule the hub runs: no bot is checked for it.
func (s *Service) speakerOf(ctx context.Context, team uuid.UUID, agent, channel *uuid.UUID) (*speaker, error) {
	if agent == nil {
		return nil, nil
	}
	a, err := s.store.GetAgent(ctx, *agent)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && a.TeamID != team) {
		return nil, refuse(Invalid, "no such agent in this team")
	}
	if err != nil {
		return nil, fmt.Errorf("read the agent: %w", err)
	}
	rows, err := s.store.ListAgentVoices(ctx, db.ListAgentVoicesParams{AgentID: a.ID, TeamID: team, ChannelID: channel})
	if err != nil {
		return nil, fmt.Errorf("read the agent's bots: %w", err)
	}
	sp := &speaker{id: a.ID, name: a.Name, bots: make(map[uuid.UUID]*uuid.UUID, len(rows))}
	for _, r := range rows {
		sp.bots[r.ChannelID] = r.BotID
	}
	return sp, nil
}

// on is the bot a channel's platform is asked as: the speaker's, or the
// channel's own, which has the channel's id. mute is a speaker with no bot on
// a channel that has some.
func (sp *speaker) on(channel uuid.UUID) (bot uuid.UUID, mute bool) {
	if sp == nil {
		return channel, false
	}
	b, has := sp.bots[channel]
	switch {
	case !has:
		return channel, false
	case b == nil:
		return channel, true
	}
	return *b, false
}

// checked is the bot to keep as one the speaker answers through on a channel,
// nil when none was checked.
func (sp *speaker) checked(channel uuid.UUID) *uuid.UUID {
	if sp == nil {
		return nil
	}
	return sp.bots[channel]
}

// whyNotIn is why a chat on a channel cannot be picked for the speaker, "" for
// one it can. in is whether its bot is on record there.
func (sp *speaker) whyNotIn(channel uuid.UUID, in bool) string {
	switch _, mute := sp.on(channel); {
	case mute:
		return ReasonAgentNoBot
	case sp.checked(channel) != nil && !in:
		return ReasonAgentNotInChat
	}
	return ""
}

func (sp *speaker) noBot(channelName string) error {
	return refuse(Invalid, "%s has no bot on %s; give it one there, or choose an agent that has one", sp.name, channelName)
}

// heard is which of these conversations the speaker's bot is known to be in.
func (s *Service) heard(ctx context.Context, team uuid.UUID, sp *speaker, sessions []uuid.UUID) (map[uuid.UUID]bool, error) {
	in := make(map[uuid.UUID]bool, len(sessions))
	if sp == nil || len(sessions) == 0 {
		return in, nil
	}
	rows, err := s.store.ListSessionsWithAgent(ctx, db.ListSessionsWithAgentParams{AgentID: sp.id, SessionIds: sessions, TeamID: team})
	if err != nil {
		return nil, fmt.Errorf("read which chats the agent's bot is in: %w", err)
	}
	for _, id := range rows {
		in[id] = true
	}
	return in, nil
}

// A spot is a conversation a schedule answers in, or a channel's top level.
type spot struct {
	channel               uuid.UUID
	channelName, provider string
	kind, ref             string
	// sessions are the conversations that say whose bots are there.
	sessions []uuid.UUID
}

// speaksIn refuses a speaker that cannot answer in a place. Its bot is in one
// it is on record in; elsewhere the platform is asked, where it can say. A
// direct conversation is with one bot, so there the record alone decides.
func (s *Service) speaksIn(ctx context.Context, team uuid.UUID, sp *speaker, at spot) error {
	bot, mute := sp.on(at.channel)
	if mute {
		return sp.noBot(at.channelName)
	}
	if sp.checked(at.channel) == nil {
		return nil
	}
	in, err := s.heard(ctx, team, sp, at.sessions)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(at.sessions, func(id uuid.UUID) bool { return in[id] }) {
		return nil
	}
	if at.kind == string(gateway.SessionDirect) {
		return refuse(Invalid, "these direct messages are with another agent's bot, so %s's cannot answer in them", sp.name)
	}
	switch there, err := s.chats.InChat(ctx, team, at.channel, bot, at.provider, at.ref); {
	case errors.Is(err, gateway.ErrCannot):
	case err != nil:
		s.logger.WarnContext(ctx, "Whether an agent's bot is in a chat could not be checked",
			"channel_id", at.channel, "bot_id", bot, "error", err)
		return refuse(Invalid, "whether %s's bot is in that chat could not be checked just now; try again in a moment", sp.name)
	case there:
		return nil
	}
	return refuse(Invalid, "%s's bot is not in that chat; add it there first, or choose an agent whose bot is", sp.name)
}

// newSpeaker checks that agent, taking over a schedule or a watcher made to
// answer in target, can answer there, and keeps its bot with it. The platform
// may be asked, so it runs before the transaction that changes the row. What
// it keeps is true of the place whether or not the change is then saved.
func (s *Service) newSpeaker(ctx context.Context, team, trigger uuid.UUID, target string, was, agent *uuid.UUID) error {
	if agent == nil || target == TargetOwn || (was != nil && *was == *agent) {
		return nil
	}
	p, err := s.store.GetTriggerPlace(ctx, db.GetTriggerPlaceParams{Target: target, TeamID: team, TriggerID: trigger})
	if err != nil {
		return fmt.Errorf("read where it answers: %w", err)
	}
	sp, err := s.speakerOf(ctx, team, agent, &p.ChannelID)
	if err != nil {
		return err
	}
	at := spot{
		channel: p.ChannelID, channelName: p.ChannelName, provider: p.Provider,
		kind: p.Kind, ref: p.ProviderRef, sessions: []uuid.UUID{p.Own, p.Chat},
	}
	if err := s.speaksIn(ctx, team, sp, at); err != nil {
		return err
	}
	return keepSpeaker(ctx, s.store, p.Own, sp.checked(p.ChannelID))
}

// keepSpeaker records a bot checked to be where a schedule answers, with the
// schedule's own conversation.
func keepSpeaker(ctx context.Context, q interface {
	SeeSessionBot(context.Context, db.SeeSessionBotParams) error
}, own uuid.UUID, bot *uuid.UUID,
) error {
	if bot == nil {
		return nil
	}
	if err := q.SeeSessionBot(ctx, db.SeeSessionBotParams{SessionID: own, BotID: *bot}); err != nil {
		return fmt.Errorf("keep the bot it answers through: %w", err)
	}
	return nil
}
