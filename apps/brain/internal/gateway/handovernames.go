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
// one of the team's agents (through its bot here) or exactly one person with
// an account here; "" leaves it as written.
func (d *decider) mention(ctx context.Context, name string) (string, error) {
	n, err := d.names.lookup(ctx, name)
	if err != nil || n.shared {
		return "", err
	}
	if n.agent != nil {
		m := OutMention{Kind: MentionBot, Name: n.agent.Name}
		if n.bot != nil {
			m.Ref, m.Trigger = deref(n.bot.BotRef), deref(n.bot.TriggerWord)
		}
		return d.ho.Mention(m), nil
	}
	people, err := d.q.PeopleNamed(ctx, db.PeopleNamedParams{ChannelID: d.channel, Name: name})
	if err != nil {
		return "", fmt.Errorf("find who %q is: %w", name, err)
	}
	if len(people) != 1 {
		// Nobody here, or two by the name: which one is a guess, so neither.
		return "", nil
	}
	return d.ho.Mention(OutMention{Kind: MentionPerson, Ref: people[0].SenderRef, Name: name}), nil
}

// nameReader finds who a post's names are, each read once however often the
// post writes it, and the team's agents at most once.
type nameReader struct {
	q       HandoverReads
	c       db.HandoverContextRow
	channel uuid.UUID
	found   map[string]*named
	// team is the team's agents, read for the first name that is none of
	// theirs as written.
	team     []db.HandoverAgentNamesRow
	teamRead bool
}

func newNameReader(q HandoverReads, c db.HandoverContextRow, channel uuid.UUID) *nameReader {
	return &nameReader{q: q, c: c, channel: channel, found: map[string]*named{}}
}

// handTo is a post's hand_to, trimmed, each agent once by whichever of its
// names came first: the first MaxHandTo to decide, the rest, which are only
// mentioned, and how many names were empty.
func (r *nameReader) handTo(ctx context.Context, names []string) (hand, past []string, empty int, err error) {
	seen := map[string]bool{}
	agents := map[uuid.UUID]bool{}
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
		if len(hand) < MaxHandTo {
			hand = append(hand, name)
		} else {
			past = append(past, name)
		}
	}
	return hand, past, empty, nil
}

// lookup is name in the run's team, with its agent's bot on the channel.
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
	r.found[k] = n
	return n, nil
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
