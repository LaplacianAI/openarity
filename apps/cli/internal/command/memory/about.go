package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

// peoplePageSize and maxPeoplePages bound looking someone up.
const (
	peoplePageSize = 100
	maxPeoplePages = 20
)

var errNoOne = errors.New("--about names someone in one of the team's chats, by name or id")

// someone is one person in the team's chats, by one entry for each chat.
type someone []client.ChatPerson

// key is the same for every entry of one person: who they were let in as, or
// the one account of someone nobody let in.
func key(p client.ChatPerson) uuid.UUID {
	if p.UserID != nil {
		return *p.UserID
	}
	return p.AccountID
}

// whoIs is the one person --about names, by name or by an id this command or
// a list of people gave. A name is the whole of it, in any case, with or
// without an "@" before it. Two people of one name are told apart by id, never
// by their account, which on WhatsApp can be a phone number.
func whoIs(ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ref string) (someone, error) {
	ref = strings.TrimSpace(ref)
	bare := strings.TrimSpace(strings.TrimPrefix(ref, "@"))
	if bare == "" {
		return nil, errNoOne
	}
	if id, err := uuid.Parse(bare); err == nil {
		return everywhere(ctx, api, team, id)
	}

	// A name may itself begin with an "@".
	for _, name := range slices.Compact([]string{ref, bare}) {
		named, err := peopleInChats(ctx, api, team, client.ListChatPeopleParams{Name: &name})
		if err != nil {
			return nil, err
		}
		switch people := apart(named); len(people) {
		case 0:
		case 1:
			return everywhere(ctx, api, team, people[0][0].PersonID)
		default:
			return nil, fmt.Errorf("%d people are called %s; say which by id:\n%s", len(people), cli.Line(named[0].Name), choices(people))
		}
	}
	limit := int32(peoplePageSize)
	like, err := chatPeoplePage(ctx, api, team, client.ListChatPeopleParams{Q: &bare, Limit: &limit})
	if err != nil {
		return nil, err
	}
	near := apart(like.Items)
	if len(near) == 0 {
		return nil, fmt.Errorf("no one in the team's chats is called %q: someone is known once they write in a chat an agent works in", bare)
	}
	more := ""
	if like.NextCursor != nil {
		more = "\n  and more: give more of the name"
	}
	return nil, fmt.Errorf("no one in the team's chats is called %q; say which by id:\n%s%s", bare, choices(near), more)
}

// everywhere is one person by all of their entries, the one id is of first: in
// another chat they may go by another name.
func everywhere(ctx context.Context, api *client.ClientWithResponses, team, id uuid.UUID) (someone, error) {
	all, err := peopleInChats(ctx, api, team, client.ListChatPeopleParams{Person: &id})
	if err != nil {
		return nil, err
	}
	at := slices.IndexFunc(all, func(p client.ChatPerson) bool { return p.PersonID == id })
	if at < 0 {
		return nil, errors.New("no one in the team's chats has that id")
	}
	first := all[at]
	return append(someone{first}, slices.Delete(all, at, at+1)...), nil
}

func chatPeoplePage(ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ask client.ListChatPeopleParams) (*client.ChatPersonPage, error) {
	page, err := cli.Result(api.ListChatPeopleWithResponse(ctx, team, &ask))
	if err != nil {
		return nil, cli.Needs(fmt.Errorf("look up who is in the team's chats: %w", err), "session:read_all")
	}
	return page, nil
}

// peopleInChats reads every page of a list of who is in the team's chats.
func peopleInChats(ctx context.Context, api *client.ClientWithResponses, team uuid.UUID, ask client.ListChatPeopleParams) ([]client.ChatPerson, error) {
	limit := int32(peoplePageSize)
	ask.Limit = &limit
	var all []client.ChatPerson
	for range maxPeoplePages {
		page, err := chatPeoplePage(ctx, api, team, ask)
		if err != nil {
			return nil, err
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			return all, nil
		}
		ask.Cursor = page.NextCursor
	}
	return nil, errors.New("too many people have that name: say which by id")
}

// apart is entries as the people they are, in the order they came.
func apart(entries []client.ChatPerson) []someone {
	var out []someone
	at := map[uuid.UUID]int{}
	for _, p := range entries {
		i, seen := at[key(p)]
		if !seen {
			i = len(out)
			at[key(p)], out = i, append(out, nil)
		}
		out[i] = append(out[i], p)
	}
	return out
}

// choices is a line for each person, with what --about takes for them.
func choices(people []someone) string {
	lines := make([]string, len(people))
	for i, p := range people {
		name := cli.Line(p[0].Name)
		if p[0].Title != "" {
			name += " (" + cut(cli.Line(p[0].Title)) + ")"
		}
		where := make([]string, len(p))
		for j, in := range p {
			where[j] = chatName(in)
		}
		slices.Sort(where)
		lines[i] = fmt.Sprintf("  --about %s   %s   %s", p[0].PersonID, name, strings.Join(slices.Compact(where), ", "))
	}
	return strings.Join(lines, "\n")
}

// chatName is a chat in words: its own name, or which channel it is on while
// that is not read. Never its id on the platform, which can hold a phone
// number.
func chatName(p client.ChatPerson) string {
	if p.Chat != nil {
		return cli.Line(*p.Chat)
	}
	return "a chat in " + cli.Line(p.Channel)
}

// in is who they are in the one chat a line is written for: the one chat names,
// by name or id, or the only one they are in. With more, it is asked for and
// never picked: a line for the wrong chat is told to people it is not meant
// for, and nothing would look wrong.
func (s someone) in(chat string) (client.ChatPerson, error) {
	here := slices.DeleteFunc(slices.Clone(s), func(p client.ChatPerson) bool { return p.Left })
	name := cli.Line(s[0].Name)
	if len(here) == 0 {
		return client.ChatPerson{}, fmt.Errorf("%s has left every chat they were in, so nothing more is written of them", name)
	}
	if chat = strings.TrimSpace(chat); chat == "" {
		if len(here) == 1 {
			return here[0], nil
		}
		return client.ChatPerson{}, fmt.Errorf("%s is in %d chats, and what is written is used in one alone:\n%s", name, len(here), chats(here))
	}
	id, _ := uuid.Parse(chat)
	is := func(p client.ChatPerson) bool {
		return p.ChatID == id || p.Chat != nil && chatKey(*p.Chat) == chatKey(chat)
	}
	found := slices.DeleteFunc(slices.Clone(here), func(p client.ChatPerson) bool { return !is(p) })
	switch len(found) {
	case 0:
		return client.ChatPerson{}, fmt.Errorf("%s is in no chat called %q; they are in:\n%s", name, chat, chats(here))
	case 1:
		return found[0], nil
	default:
		return client.ChatPerson{}, fmt.Errorf("%s is in %d chats called %q, and what is written is used in one alone:\n%s", name, len(found), chat, chats(found))
	}
}

// chatKey is what --chat finds a chat's name by: in any case, with or without
// its "#".
func chatKey(name string) string { return strings.ToLower(strings.TrimPrefix(name, "#")) }

// chats is a line for each chat, with what --chat takes for it: its name, or
// its id where it has none or shares it.
func chats(in []client.ChatPerson) string {
	named := map[string]int{}
	for _, p := range in {
		if p.Chat != nil {
			named[chatKey(*p.Chat)]++
		}
	}
	lines := make([]string, len(in))
	for i, p := range in {
		line := "  --chat " + p.ChatID.String() + "   " + chatName(p)
		if p.Chat != nil && named[chatKey(*p.Chat)] == 1 {
			line = "  --chat " + cli.ShellWord(*p.Chat)
		} else if p.Chat != nil {
			line += " in " + cli.Line(p.Channel)
		}
		if p.LastWroteAt != nil {
			line += "   last wrote " + p.LastWroteAt.UTC().Format(time.DateOnly)
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n")
}

// aboutRow is one line about someone in a list: also where it is used, and
// whose word it is.
func aboutRow(table *printer.Table, opts *cli.Options, m client.Memory) {
	where, whose := "", ""
	if a := m.About; a != nil {
		where = chatName(client.ChatPerson{Chat: a.Chat, Channel: a.Channel})
		switch {
		case a.LearnedBy != nil && a.SaidBy != "":
			whose = "learned by " + cli.Line(*a.LearnedBy) + " from " + cli.Line(a.SaidBy)
		case a.LearnedBy != nil:
			whose = "learned by " + cli.Line(*a.LearnedBy)
		case a.SaidBy != "":
			whose = "written by " + cli.Line(a.SaidBy)
		}
	}
	table.Row(opts.Styles.Muted.Render(m.ID.String()), cut(cli.Line(m.Text)), state(opts, m), where, whose,
		opts.Styles.Muted.Render(m.ChangedAt.UTC().Format(time.DateOnly)))
}
