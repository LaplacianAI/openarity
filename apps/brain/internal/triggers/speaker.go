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

// A voice is how a speaker is heard on one channel.
type voice struct {
	is voiceKind
	// bot is the one the channel's platform is asked as: the speaker's, or the
	// channel's own, which has the channel's id.
	bot uuid.UUID
}

type voiceKind int

const (
	// anyBot is a voice nothing is checked for: no agent is named, or the
	// channel has no bots.
	anyBot voiceKind = iota
	// noBot is an agent with no bot on a channel that has some.
	noBot
	// ownBot is an agent's own bot.
	ownBot
)

func (sp *speaker) on(channel uuid.UUID) voice {
	if sp == nil {
		return voice{is: anyBot, bot: channel}
	}
	b, has := sp.bots[channel]
	switch {
	case !has:
		return voice{is: anyBot, bot: channel}
	case b == nil:
		return voice{is: noBot, bot: channel}
	}
	return voice{is: ownBot, bot: *b}
}

// own is the bot to keep as one checked to be in a place, nil when none was.
func (v voice) own() *uuid.UUID {
	if v.is != ownBot {
		return nil
	}
	return &v.bot
}

func (v voice) asked(team, channel uuid.UUID, provider string) gateway.ChannelBot {
	return gateway.ChannelBot{Team: team, Channel: channel, Bot: v.bot, Provider: provider}
}

// whyNotIn is why a chat on a channel cannot be picked for the speaker, "" for
// one it can. in is whether its bot is on record there.
func (sp *speaker) whyNotIn(channel uuid.UUID, kind string, in bool) string {
	switch v := sp.on(channel); {
	case v.is == noBot:
		return ReasonAgentNoBot
	case v.is == anyBot || in:
		return ""
	case kind == string(gateway.SessionDirect):
		return ReasonAgentNotInDirect
	}
	return ReasonAgentNotInChat
}

func (sp *speaker) noBotOn(channelName string) error {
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
	// sessions are the conversations of this one place, which together say
	// whose bots are there.
	sessions []uuid.UUID
}

// botsIn is the bots known to be in a place. One with none on record in any of
// its conversations is from before they were kept, when a channel had only its
// own. The conversations are read as one: a chat a schedule's own post opened
// has no record until someone writes there, and the schedule's own has.
func (s *Service) botsIn(ctx context.Context, team uuid.UUID, at spot) ([]db.ListPlaceBotsRow, error) {
	bots, err := s.store.ListPlaceBots(ctx, db.ListPlaceBotsParams{SessionIds: at.sessions, TeamID: team})
	if err != nil {
		return nil, fmt.Errorf("read which bots are there: %w", err)
	}
	if len(bots) == 0 {
		return []db.ListPlaceBotsRow{{ID: at.channel}}, nil
	}
	return bots, nil
}

// speaksIn refuses a speaker that cannot answer in a place. Its bot is in one
// it is on record in; elsewhere the platform is asked, where it can say. A
// direct conversation is with one bot, so there the record alone decides.
func (s *Service) speaksIn(ctx context.Context, team uuid.UUID, sp *speaker, at spot) error {
	as := sp.on(at.channel)
	switch as.is {
	case noBot:
		return sp.noBotOn(at.channelName)
	case anyBot:
		return nil
	case ownBot:
	}
	bots, err := s.botsIn(ctx, team, at)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(bots, func(b db.ListPlaceBotsRow) bool { return b.ID == as.bot }) {
		return nil
	}
	if at.kind == string(gateway.SessionDirect) {
		return refuse(Invalid, "these direct messages are with another agent's bot, so %s's cannot answer in them", sp.name)
	}
	switch there, err := s.chats.InChat(ctx, as.asked(team, at.channel, at.provider), at.ref); {
	case errors.Is(err, gateway.ErrCannot):
		return refuse(Invalid, "%s's bot is not known to be in that chat; invite it and mention it there once, or choose an agent whose bot is", sp.name)
	case err != nil:
		s.logger.WarnContext(ctx, "Whether an agent's bot is in a chat could not be checked",
			"channel_id", at.channel, "bot_id", as.bot, "error", err)
		return refuse(Unavailable, "whether %s's bot is in that chat could not be checked just now; try again in a moment", sp.name)
	case there:
		return nil
	}
	return refuse(Invalid, "%s's bot is not in that chat; invite it there first, or choose an agent whose bot is", sp.name)
}

// A stay is a bot found to be where a trigger answers, to keep with the
// trigger's own conversation. No bot is none that was checked.
type stay struct {
	own uuid.UUID
	bot *uuid.UUID
}

// checkAgentChange checks that who a schedule or a watcher is given to, agent
// or the hub, can answer where it was made to, and is the bot to keep with it.
// The platform may be asked, so it runs before the transaction that changes
// the row.
func (s *Service) checkAgentChange(ctx context.Context, t trigger, agent *uuid.UUID, hub bool) (stay, error) {
	same := agent == nil || (t.agent != nil && *t.agent == *agent)
	if hub {
		same = t.hub
	}
	if same || t.target == TargetOwn {
		return stay{}, nil
	}
	p, err := s.store.GetTriggerPlace(ctx, db.GetTriggerPlaceParams{Target: t.target, TeamID: t.team, TriggerID: t.id})
	if err != nil {
		return stay{}, fmt.Errorf("read where it answers: %w", err)
	}
	at := spot{
		channel: p.ChannelID, channelName: p.ChannelName, provider: p.Provider,
		kind: p.Kind, ref: p.ProviderRef, sessions: []uuid.UUID{p.Own, p.Chat},
	}
	if hub {
		bot, err := s.hubSpeaksIn(ctx, t.team, at)
		return stay{own: p.Own, bot: bot}, err
	}
	sp, err := s.speakerOf(ctx, t.team, agent, &p.ChannelID)
	if err != nil {
		return stay{}, err
	}
	if err := s.speaksIn(ctx, t.team, sp, at); err != nil {
		return stay{}, err
	}
	return stay{own: p.Own, bot: sp.on(p.ChannelID).own()}, nil
}

// hubSpeaksIn refuses the hub direct messages that are with neither its
// agent's bot nor the channel's own, the two it answers through, and is the
// one they are with. It is checked nowhere else.
func (s *Service) hubSpeaksIn(ctx context.Context, team uuid.UUID, at spot) (*uuid.UUID, error) {
	if at.kind != string(gateway.SessionDirect) {
		return nil, nil
	}
	bots, err := s.botsIn(ctx, team, at)
	if err != nil {
		return nil, err
	}
	for _, its := range []func(db.ListPlaceBotsRow) bool{
		func(b db.ListPlaceBotsRow) bool { return b.OfHub },
		func(b db.ListPlaceBotsRow) bool { return b.ID == at.channel },
	} {
		if i := slices.IndexFunc(bots, its); i >= 0 {
			return &bots[i].ID, nil
		}
	}
	return nil, refuse(Invalid, "these direct messages are with another agent's bot, so the hub cannot answer in them")
}

type botKeeper interface {
	SeeSessionBot(ctx context.Context, arg db.SeeSessionBotParams) error
}

// keep records the bot with the trigger's own conversation, which is what each
// run reads.
func (st stay) keep(ctx context.Context, q botKeeper) error {
	if st.bot == nil {
		return nil
	}
	if err := q.SeeSessionBot(ctx, db.SeeSessionBotParams{SessionID: st.own, BotID: *st.bot}); err != nil {
		return fmt.Errorf("keep the bot it answers through: %w", err)
	}
	return nil
}
