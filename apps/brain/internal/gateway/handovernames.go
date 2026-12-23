// A post's names: the ones its hand_to decides, and how each @Name it
// writes is drawn as the channel's mention.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// mention is how name is written in a post on this channel when it names
// one of the team's agents (through its bot here), exactly one person or
// other bot in the chat, or exactly one person with an account on the
// channel; "" leaves it as written.
func (d *decider) mention(ctx context.Context, name string) (string, error) {
	n, err := d.names.lookup(ctx, name)
	switch {
	case err != nil || n.shared || n.agent == nil && n.person == nil:
		return "", err
	case n.agent != nil:
		m := OutMention{Kind: MentionBot, Name: n.agent.Name}
		if n.bot != nil {
			m.Ref, m.Trigger = deref(n.bot.BotRef), deref(n.bot.TriggerWord)
		}
		return d.ho.Mention(m), nil
	}
	return d.ho.Mention(n.person.mention(name)), nil
}

// person is someone a name is, in the chat or with an account on its channel.
type person struct {
	ref, mentionRef string
	bot, letIn      bool
	// here is whether they are in the chat, as far as is known.
	here bool
}

func (p *person) mention(name string) OutMention {
	m := OutMention{Kind: MentionPerson, Ref: p.ref, Name: name}
	if p.bot {
		m.Kind = MentionBot
	}
	if p.mentionRef != "" {
		m.Ref = p.mentionRef
	}
	return m
}

// nameReader finds who a post's names are, each read once however often the
// post writes it, and the team's agents at most once.
type nameReader struct {
	q       HandoverReads
	c       db.HandoverContextRow
	channel uuid.UUID
	found   map[string]*named
	// chat is the chat the conversation is in, "" for none, and people who
	// is in it, read for the first name that is no agent's.
	chat       string
	people     []db.ChatPeopleRow
	peopleRead bool
	// team is the team's agents, read for the first name that is none of
	// theirs as written.
	team     []db.HandoverAgentNamesRow
	teamRead bool
}

func newNameReader(q HandoverReads, reg Registry, c db.HandoverContextRow, channel uuid.UUID) *nameReader {
	return &nameReader{q: q, c: c, channel: channel, chat: chatOf(reg, c), found: map[string]*named{}}
}

// chatOf is the chat a run's conversation is in, "" for none.
func chatOf(reg Registry, c db.HandoverContextRow) string {
	return reg.ChatOf(deref(c.Provider), SessionKind(c.SessionKind), deref(c.Conversation))
}

// handTo is a post's hand_to, trimmed, a person's without the mark the list
// gave it, each agent and person once by whichever of its names came first:
// the first MaxHandTo to decide, the rest, which are only mentioned, and how
// many names were empty.
func (r *nameReader) handTo(ctx context.Context, names []string) (hand, past []string, empty int, err error) {
	seen := map[string]bool{}
	agents, people := map[uuid.UUID]bool{}, map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "@"))
		k := strings.ToLower(name)
		if name == "" {
			empty++
			continue
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		n, err := r.lookup(ctx, name)
		if err != nil {
			return nil, nil, 0, err
		}
		if n.agent != nil {
			if agents[n.agent.ID] {
				continue
			}
			agents[n.agent.ID] = true
		}
		if n.agent == nil {
			name = unmarked(name)
		}
		if n.person != nil {
			if people[n.person.ref] {
				continue
			}
			people[n.person.ref] = true
		}
		if len(hand) < MaxHandTo {
			hand = append(hand, name)
		} else {
			past = append(past, name)
		}
	}
	return hand, past, empty, nil
}

// lookup is name in the run's team, with its agent's bot on the channel; else
// who it is in the chat. An agent always wins over a person of its name.
func (r *nameReader) lookup(ctx context.Context, name string) (*named, error) {
	k := strings.ToLower(name)
	if n, ok := r.found[k]; ok {
		return n, nil
	}
	n, err := r.agent(ctx, name)
	if err != nil {
		return nil, fmt.Errorf("find agent %q: %w", name, err)
	}
	if n.agent != nil && r.channel != uuid.Nil {
		switch b, err := r.q.HandoverAgentBot(ctx, db.HandoverAgentBotParams{
			SessionID: r.c.SessionID, ChannelID: r.channel, AgentID: n.agent.ID,
		}); {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, fmt.Errorf("find %s's bot: %w", n.agent.Name, err)
		default:
			n.bot = &b
		}
	}
	if n.agent == nil && !n.shared && r.channel != uuid.Nil {
		if err := r.personNamed(ctx, name, n); err != nil {
			return nil, fmt.Errorf("find who %q is: %w", name, err)
		}
	}
	r.found[k] = n
	return n, nil
}

// personNamed sets who name is in n: the one in the chat who goes by it
// there, else whose account does, else the one with an account on the channel
// not yet seen in the chat. Two by a name are neither: which is a guess.
func (r *nameReader) personNamed(ctx context.Context, name string, n *named) error {
	if r.chat != "" && !r.peopleRead {
		var err error
		if r.people, err = r.q.ChatPeople(ctx, db.ChatPeopleParams{
			ChannelID: r.channel, Chat: r.chat, MaxRows: chatPeopleCap,
		}); err != nil {
			return err
		}
		r.peopleRead = true
	}
	want := readName(unmarked(name))
	for _, goesBy := range []func(db.ChatPeopleRow) string{
		func(p db.ChatPeopleRow) string { return p.Name },
		func(p db.ChatPeopleRow) string { return p.AccountName },
	} {
		for _, p := range r.people {
			if by := goesBy(p); by == "" || readName(by) != want {
				continue
			}
			if n.person != nil {
				n.person, n.twice = nil, true
				return nil
			}
			n.person = &person{ref: p.SenderRef, mentionRef: deref(p.MentionRef), bot: p.IsBot, letIn: p.LetIn, here: true}
		}
		if n.person != nil {
			return nil
		}
	}
	accounts, err := r.q.PeopleNamed(ctx, db.PeopleNamedParams{ChannelID: r.channel, Name: name})
	if err != nil {
		return err
	}
	if len(accounts) != 1 {
		n.twice = len(accounts) > 1
		return nil
	}
	n.person = &person{ref: accounts[0].SenderRef, letIn: true}
	if r.chat != "" {
		// In the chat for all that is known, unless everyone in it is.
		everyone, err := r.q.ChatReadAll(ctx, db.ChatReadAllParams{ChannelID: r.channel, Chat: r.chat})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n.person.here = !everyone
	}
	return nil
}

// The marks a person's and a bot's name carry in the list an agent is given
// (runtime, takers.go), which it may write back with the name.
const (
	PersonMark = " (person)"
	BotMark    = " (bot)"
)

func unmarked(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, PersonMark), BotMark)
}

// agent is the team's agent called name: the one its team wrote so, in any
// case, whoever else reads alike; else the one that reads so to an agent
// shown it (readName), if only one does.
func (r *nameReader) agent(ctx context.Context, name string) (*named, error) {
	switch a, err := r.q.HandoverAgent(ctx, db.HandoverAgentParams{TeamID: r.c.TeamID, Name: name}); {
	case err == nil:
		return &named{agent: &a}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	if !r.teamRead {
		var err error
		if r.team, err = r.q.HandoverAgentNames(ctx, r.c.TeamID); err != nil {
			return nil, err
		}
		r.teamRead = true
	}
	n := &named{}
	for _, a := range r.team {
		if readName(a.Name) != readName(name) {
			continue
		}
		if n.agent != nil {
			return &named{shared: true}, nil
		}
		n.agent = &db.HandoverAgentRow{ID: a.ID, Name: a.Name}
	}
	return n, nil
}

// readName is what an agent's name is compared as: as an agent is shown it
// (db.AgentName), in any case, without the characters that show as nothing,
// which no one reading it writes back.
func readName(name string) string {
	return strings.ToLower(db.AgentName(strings.Map(func(r rune) rune {
		if db.Invisible(r) {
			return -1
		}
		return r
	}, name)))
}

// mentionNames are the names to write as mentions: hand_to's first, then
// the text's @Names, once each in any case, MaxMentionNames at most.
func mentionNames(hand, at []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range append(append([]string{}, hand...), at...) {
		k := strings.ToLower(n)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, n)
		if len(out) == MaxMentionNames {
			break
		}
	}
	return out
}
