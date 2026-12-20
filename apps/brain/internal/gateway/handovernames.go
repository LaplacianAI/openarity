package gateway

import (
	"context"
	"fmt"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// A post's names: the ones its hand_to decides, and how each @Name it
// writes is drawn as the channel's mention.

// mention is how name is written in a post on this channel when it names
// one of the team's agents (through its bot here) or exactly one person with
// an account here; "" leaves it as written.
func (d *decider) mention(ctx context.Context, name string) (string, error) {
	n, err := d.lookup(ctx, name)
	if err != nil {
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

// uniqueNames is names trimmed, once each in any case: the first MaxHandTo
// to decide, the rest, which are only mentioned, and how many were empty.
func uniqueNames(names []string) (hand, past []string, empty int) {
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(n), "@"))
		k := strings.ToLower(n)
		if n == "" {
			empty++
			continue
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		if len(hand) < MaxHandTo {
			hand = append(hand, n)
		} else {
			past = append(past, n)
		}
	}
	return hand, past, empty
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
