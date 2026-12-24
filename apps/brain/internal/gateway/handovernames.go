// A post's names: the ones its hand_to decides, and how each @Name it
// writes is drawn as the channel's mention.

package gateway

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// called is a name as a post gives it: mark is names.PersonMark or
// names.BotMark for one written with it, which is then an agent's only if its
// team named it so, mark and all, before no new one could be; and "" for one
// that may be anyone's.
type called struct{ name, mark string }

func calledBy(written string) called {
	name, mark := names.Marked(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(written), "@")))
	return called{name: name, mark: mark}
}

func (c called) key() string { return strings.ToLower(c.name + c.mark) }

// target is one name of a post, and who it is.
type target struct {
	called
	who *named
}

// named is who a name is: agent, with its bot on this channel (nil for none),
// for oneAgent; person for onePerson.
type named struct {
	kind   nameKind
	agent  *db.HandoverAgentRow
	bot    *db.HandoverAgentBotRow
	person *person
}

type nameKind int

const (
	nobody nameKind = iota
	oneAgent
	// manyAgents is a name more than one agent is shown as, and none is
	// written as; manyPeople one that two in the chat go by. Which is a
	// guess, so it is no one's.
	manyAgents
	onePerson
	manyPeople
	// unread is a name past the most one post has looked up, which may be
	// anyone's.
	unread
)

// mention is how a name is written in a post on this channel when it is one
// of the team's agents (through its bot here), or a person or other bot; ""
// leaves it as written.
func (d *decider) mention(t target) string {
	switch t.who.kind {
	case oneAgent:
		m := OutMention{Kind: MentionBot, Name: t.who.agent.Name}
		if b := t.who.bot; b != nil {
			m.Ref, m.Trigger = deref(b.BotRef), deref(b.TriggerWord)
		}
		return d.ho.Mention(m)
	case onePerson:
		return d.ho.Mention(t.who.person.mention(t.name))
	case nobody, manyAgents, manyPeople, unread:
	}
	return ""
}

// person is someone a name is, in the chat or with an account on its channel.
type person struct {
	// id is them in the chat, and userID who they were let in as: only for
	// one known to be there.
	id              uuid.UUID
	userID          *uuid.UUID
	ref, mentionRef string
	bot, letIn      bool
	here            membership
}

// membership is whether someone is in the chat. hereUnknown is one with an
// account on the channel, in a chat not everyone in which is known.
type membership int

const (
	hereNo membership = iota
	hereUnknown
	hereYes
)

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
// post writes it, MaxMentionNames of them at most, and the team's agents at
// most once.
type nameReader struct {
	q       HandoverReads
	c       db.HandoverContextRow
	channel uuid.UUID
	found   map[string]*named
	// read is how many names were looked up.
	read int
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

// handTo is a post's hand_to and who each is, each agent and person once by
// whichever of its names came first: the first MaxHandTo to decide, the rest,
// which are only mentioned, and how many names were empty. One that names
// nobody is once too, however it is spelled.
func (r *nameReader) handTo(ctx context.Context, written []string) (hand, past []target, empty int, err error) {
	seen, agents, people, unknown := map[string]bool{}, map[uuid.UUID]bool{}, map[string]bool{}, map[string]bool{}
	for _, w := range written {
		t := target{called: calledBy(w)}
		if t.name == "" {
			empty++
			continue
		}
		if seen[t.key()] {
			continue
		}
		seen[t.key()] = true
		if t.who, err = r.lookup(ctx, t.called); err != nil {
			return nil, nil, 0, err
		}
		if t.mark != "" && t.who.kind == oneAgent {
			// An agent named so before no new one could be: all of it is
			// its name.
			t.called = called{name: t.who.agent.Name}
		}
		switch t.who.kind {
		case oneAgent:
			if agents[t.who.agent.ID] {
				continue
			}
			agents[t.who.agent.ID] = true
		case onePerson:
			if people[t.who.person.ref] {
				continue
			}
			people[t.who.person.ref] = true
		case nobody, manyAgents, manyPeople, unread:
			reads := names.ReadName(t.name) + t.mark
			if unknown[reads] {
				continue
			}
			unknown[reads] = true
		}
		if len(hand) < MaxHandTo {
			hand = append(hand, t)
		} else {
			past = append(past, t)
		}
	}
	return hand, past, empty, nil
}

// lookup is who c is: one of the run's team, with its bot on the channel, else
// someone in the chat. An agent wins over a person of its name. A name marked
// as a person's or a bot's is an agent's only when the mark is part of the
// agent's own name, which no new one's is. Past MaxMentionNames it is unread:
// a post that lists hundreds, in hand_to or in its text, costs no more reads.
func (r *nameReader) lookup(ctx context.Context, c called) (*named, error) {
	if n, ok := r.found[c.key()]; ok {
		return n, nil
	}
	if r.read == MaxMentionNames {
		return &named{kind: unread}, nil
	}
	r.read++
	n, err := r.agent(ctx, c)
	if err != nil {
		return nil, fmt.Errorf("find agent %q: %w", c.name, err)
	}
	if n.kind == oneAgent && r.channel != uuid.Nil {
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
	if n.kind == nobody && r.channel != uuid.Nil {
		all, err := r.peopleNamed(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("find who %q is: %w", c.name, err)
		}
		n = thePerson(all)
	}
	r.found[c.key()] = n
	return n, nil
}

// thePerson is who a name is of those who go by it. A name in a chat is its
// owner's to choose, so two accounts by one name are neither, however each is
// known: taking someone's name redirects nothing. One known not to be in the
// chat is not meant where another who is let in is, or may be; a stranger there
// under their name may have taken it.
func thePerson(all []person) *named {
	absent := func(p person) bool { return p.here == hereNo }
	anyHere := slices.ContainsFunc(all, func(p person) bool { return !absent(p) && p.letIn })
	n := &named{}
	for _, p := range all {
		switch {
		case anyHere && absent(p):
		case n.person == nil:
			n.kind, n.person = onePerson, &p
		case n.person.ref != p.ref:
			return &named{kind: manyPeople}
		}
	}
	return n
}

// peopleNamed is everyone c may be: those in the chat who go by it there or
// whose account does, then those with an account of that name on the channel,
// seen in the chat or not.
func (r *nameReader) peopleNamed(ctx context.Context, c called) ([]person, error) {
	if r.chat != "" && !r.peopleRead {
		var err error
		if r.people, err = r.q.ChatPeople(ctx, db.ChatPeopleParams{
			ChannelID: r.channel, Chat: r.chat, MaxRows: chatPeopleCap,
		}); err != nil {
			return nil, err
		}
		r.peopleRead = true
	}
	want := names.ReadName(c.name)
	is := func(name string) bool { return name != "" && names.ReadName(name) == want }
	var out []person
	for _, p := range r.people {
		if (is(p.Name) || is(p.AccountName)) && (c.mark == "" || p.IsBot == (c.mark == names.BotMark)) {
			out = append(out, person{id: p.ID, userID: p.UserID, ref: p.SenderRef, mentionRef: deref(p.MentionRef), bot: p.IsBot, letIn: p.LetIn, here: hereYes})
		}
	}
	if c.mark == names.BotMark {
		// An account is a person's.
		return out, nil
	}
	accounts, err := r.q.PeopleNamed(ctx, db.PeopleNamedParams{ChannelID: r.channel, Name: c.name, Unread: names.UnreadChars})
	if err != nil || len(accounts) == 0 {
		return out, err
	}
	here, err := r.unseen(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		if is(deref(a.Name)) {
			out = append(out, person{ref: a.SenderRef, letIn: true, here: here})
		}
	}
	return out, nil
}

// unseen is whether someone not known to be in the chat may be in it.
func (r *nameReader) unseen(ctx context.Context) (membership, error) {
	if r.chat == "" {
		return hereNo, nil
	}
	everyone, err := r.q.ChatReadAll(ctx, db.ChatReadAllParams{ChannelID: r.channel, Chat: r.chat})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return hereNo, err
	}
	if everyone {
		return hereNo, nil
	}
	return hereUnknown, nil
}

// agent is the team's agent called name: the one its team wrote so, in any
// case, whoever else reads alike; else the one that reads so to an agent
// shown it (names.ReadName), if only one does. A marked name is only the one its
// team wrote so, mark and all: one that merely reads so would pass for a person.
func (r *nameReader) agent(ctx context.Context, c called) (*named, error) {
	name := c.name + c.mark
	switch a, err := r.q.HandoverAgent(ctx, db.HandoverAgentParams{TeamID: r.c.TeamID, Name: name}); {
	case err == nil:
		return &named{kind: oneAgent, agent: &a}, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	case c.mark != "":
		return &named{}, nil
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
		if names.ReadName(a.Name) != names.ReadName(name) {
			continue
		}
		if n.agent != nil {
			return &named{kind: manyAgents}, nil
		}
		n.kind, n.agent = oneAgent, &db.HandoverAgentRow{ID: a.ID, Name: a.Name}
	}
	return n, nil
}

// writtenAs is how each @Name in the post is written on the channel, by the
// name in lower case: hand_to's names first, then the text's own, at most
// MaxMentionNames in all. A name hand_to gives marked is that person's in the
// text too, unless hand_to also gives it unmarked.
func (d *decider) writtenAs(ctx context.Context, hand []target) (map[string]string, error) {
	out := map[string]string{}
	if d.channel == uuid.Nil {
		return out, nil
	}
	for _, t := range hand {
		written := d.mention(t)
		if written == "" {
			continue
		}
		if k := strings.ToLower(t.name); out[k] == "" {
			out[k] = written
		}
		out[t.key()] = written // k itself for a name unmarked
	}
	left := MaxMentionNames - len(hand)
	for _, name := range AtNames(d.text) {
		k := strings.ToLower(name)
		if out[k] != "" {
			continue
		}
		if left--; left < 0 {
			break
		}
		t := target{called: called{name: name}}
		var err error
		if t.who, err = d.names.lookup(ctx, t.called); err != nil {
			return nil, err
		}
		if written := d.mention(t); written != "" {
			out[k] = written
		}
	}
	return out, nil
}
