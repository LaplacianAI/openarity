package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// ErrCannot is a provider that has no way to do what was asked: it opens no
// direct conversation, or looks up no channel.
var ErrCannot = errors.New("the channel's provider cannot do that")

// ErrRateLimited is a platform asked too often: the same may be asked later.
var ErrRateLimited = errors.New("the platform was asked too often")

// A Refusal is the platform saying no, in words for the person who asked:
// the app lacks a scope, or the bot is not in the channel.
type Refusal struct{ Msg string }

func (r *Refusal) Error() string { return r.Msg }

// A ChannelBot is one of a channel's bots, which its platform is asked as. A
// channel's own bot has the channel's id.
type ChannelBot struct {
	Team, Channel, Bot uuid.UUID
	Provider           string
}

// Chats looks things up on a channel's platform, with the credentials of one
// of its bots, when a schedule is made: the maker's direct conversation with
// the bot, or a channel the schedule will post in.
type Chats struct {
	secrets Secrets
	reg     Registry
	poster  Poster
	now     func() time.Time

	mu      sync.Mutex
	listed  map[uuid.UUID]listing
	flights singleflight.Group
}

// A ChannelList is a workspace's channels. Complete is false when it has more
// than one listing reads (maxListPages), and only those were read.
type ChannelList struct {
	Channels []PlatformChannel
	Complete bool
}

// A listing is a workspace's channels, or the platform's no, as they were
// when last asked, kept until its time is up.
type listing struct {
	until time.Time
	list  ChannelList
	err   error
}

const (
	// listFor is how long a workspace's channels are kept: Slack has no
	// search by name and lets a list be asked for only so often, so a person
	// typing a search reads the kept list, not Slack.
	listFor = 5 * time.Minute
	// listTimeout bounds one listing, every page of it, apart from the
	// request that started it.
	listTimeout = time.Minute
	// refusedFor is how long the platform's no is kept: long enough that a
	// person typing a search does not ask on every keystroke, short enough
	// that a scope just added, or a rate limit, clears soon.
	refusedFor = 30 * time.Second
	// maxListPages bounds one listing at a few thousand channels.
	maxListPages = 15
)

// NewChats asks the platforms through poster, which must refuse what a team
// may not reach, with credentials read from secrets.
func NewChats(sec Secrets, reg Registry, poster Poster) *Chats {
	return &Chats{secrets: sec, reg: reg, poster: poster, now: time.Now, listed: map[uuid.UUID]listing{}}
}

// Listers is every provider that lists its workspace's channels, sorted.
func (c *Chats) Listers() []string {
	return slices.Sorted(maps.Keys(c.reg.listers))
}

// ListsChannels is whether a provider lists its workspace's channels.
func (c *Chats) ListsChannels(provider string) bool {
	_, ok := c.reg.ChannelLister(provider)
	return ok
}

// ListChannels is the channel's workspace's channels as the bot sees them, which
// says whether it is in each, kept for listFor. A
// *Refusal is the platform's no, kept for refusedFor. A failure to ask is not
// kept. Callers asking at once for one bot share one listing, which
// runs apart from any one of them: one who goes away leaves it to the rest.
func (c *Chats) ListChannels(ctx context.Context, as ChannelBot) (ChannelList, error) {
	l, ok := c.reg.ChannelLister(as.Provider)
	if !ok {
		return ChannelList{}, ErrCannot
	}
	if kept, ok := c.fresh(as.Bot); ok {
		return kept.list, kept.err
	}
	flight := c.flights.DoChan(as.Bot.String(), func() (v any, err error) {
		defer func() {
			// DoChan panics on a goroutine of its own, which nothing recovers.
			if r := recover(); r != nil {
				err = fmt.Errorf("listing the channels: %v", r)
			}
		}()
		if kept, ok := c.fresh(as.Bot); ok { // a listing just ended kept it
			return kept.list, kept.err
		}
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listTimeout)
		defer cancel()
		return c.list(lctx, as, l)
	})
	select {
	case <-ctx.Done():
		return ChannelList{}, ctx.Err()
	case r := <-flight:
		if r.Err != nil {
			return ChannelList{}, r.Err
		}
		list, ok := r.Val.(ChannelList)
		if !ok {
			return ChannelList{}, fmt.Errorf("listing the channels gave %T", r.Val)
		}
		return list, nil
	}
}

// fresh is a bot's listing of its workspace while it is kept.
func (c *Chats) fresh(bot uuid.UUID) (listing, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	kept, ok := c.listed[bot]
	return kept, ok && c.now().Before(kept.until)
}

func (c *Chats) list(ctx context.Context, as ChannelBot, l ChannelLister) (ChannelList, error) {
	creds, err := c.credentials(ctx, as.Team, as.Bot, as.Provider)
	if err != nil {
		return ChannelList{}, err
	}
	var all ChannelList
	cursor := ""
	for range maxListPages {
		req, err := l.ListRequest(creds, cursor)
		if err != nil {
			return ChannelList{}, &Refusal{Msg: err.Error()}
		}
		body, err := c.ask(ctx, as.Channel, req)
		if err != nil {
			return ChannelList{}, err
		}
		page, next, err := l.ListPage(body)
		if err != nil {
			refused := &Refusal{Msg: err.Error()}
			c.keep(as.Bot, listing{until: c.now().Add(refusedFor), err: refused})
			return ChannelList{}, refused
		}
		all.Channels = append(all.Channels, page...)
		if next == "" {
			all.Complete = true
			break
		}
		cursor = next
	}
	c.keep(as.Bot, listing{until: c.now().Add(listFor), list: all})
	return all, nil
}

// keep keeps a listing, and lets go of those past their time, so a bot
// deleted is not kept for ever.
func (c *Chats) keep(bot uuid.UUID, l listing) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	maps.DeleteFunc(c.listed, func(_ uuid.UUID, k listing) bool { return !now.Before(k.until) })
	c.listed[bot] = l
}

// OpensDirect is whether a provider opens a direct conversation by itself.
func (c *Chats) OpensDirect(provider string) bool {
	_, ok := c.reg.DirectOpener(provider)
	return ok
}

// OpenDirect is the session ref of the bot's direct conversation with user. A *Refusal is the platform's no, said for a person.
func (c *Chats) OpenDirect(ctx context.Context, as ChannelBot, user string) (string, error) {
	d, ok := c.reg.DirectOpener(as.Provider)
	if !ok {
		return "", ErrCannot
	}
	creds, err := c.credentials(ctx, as.Team, as.Bot, as.Provider)
	if err != nil {
		return "", err
	}
	req, err := d.DirectRequest(creds, user)
	if err != nil {
		return "", &Refusal{Msg: err.Error()}
	}
	body, err := c.ask(ctx, as.Channel, req)
	if err != nil {
		return "", err
	}
	ref, err := d.DirectRef(body)
	if err != nil {
		return "", &Refusal{Msg: err.Error()}
	}
	return ref, nil
}

// ChannelName is the name of a channel the bot can post in, by its id. A
// *Refusal is the platform's no, said for a person.
func (c *Chats) ChannelName(ctx context.Context, as ChannelBot, ref string) (string, error) {
	f, ok := c.reg.ChannelFinder(as.Provider)
	if !ok {
		return "", ErrCannot
	}
	creds, err := c.credentials(ctx, as.Team, as.Bot, as.Provider)
	if err != nil {
		return "", err
	}
	req, err := f.ChannelRequest(creds, ref)
	if err != nil {
		return "", &Refusal{Msg: err.Error()}
	}
	body, err := c.ask(ctx, as.Channel, req)
	if err != nil {
		return "", err
	}
	name, err := f.ChannelName(body)
	if err != nil {
		return "", &Refusal{Msg: err.Error()}
	}
	return name, nil
}

// InChat is whether the bot is in a conversation of the channel, as the platform
// tells that bot. An error is not knowing: a *Refusal when asking again would
// get the same no, as for a scope the app lacks.
func (c *Chats) InChat(ctx context.Context, as ChannelBot, conversation string) (bool, error) {
	a, ok := c.reg.PresenceAsker(as.Provider)
	if !ok {
		return false, ErrCannot
	}
	creds, err := c.credentials(ctx, as.Team, as.Bot, as.Provider)
	if err != nil {
		return false, err
	}
	req, err := a.InChatRequest(creds, conversation)
	if err != nil {
		return false, err
	}
	body, err := c.ask(ctx, as.Channel, req)
	if err != nil {
		return false, err
	}
	in, err := a.InChat(body)
	if errors.Is(err, ErrUnsendable) {
		return false, &Refusal{Msg: strings.TrimPrefix(err.Error(), ErrUnsendable.Error()+": ")}
	}
	return in, err
}

// People is who is in a chat, as the platform tells the bot that last worked
// there.
func (c *Chats) People(ctx context.Context, chat db.ClaimChatReadRow) (ChatListing, error) {
	l, ok := c.reg.people[chat.Provider]
	if !ok {
		return ChatListing{}, ErrCannot
	}
	creds, err := c.chatCredentials(ctx, chat)
	if err != nil {
		return ChatListing{}, err
	}
	req, err := l.PeopleRequest(creds, chat.ProviderRef)
	if err != nil {
		return ChatListing{}, err
	}
	body, err := c.ask(ctx, chat.ChannelID, req)
	if err != nil {
		return ChatListing{}, err
	}
	people, everyone, err := l.People(body)
	return ChatListing{People: people, Everyone: everyone}, err
}

// Person is who one account in a chat is, as the platform says.
func (c *Chats) Person(ctx context.Context, chat db.ClaimChatReadRow, ref string) (ChatPerson, error) {
	a, ok := c.reg.persons[chat.Provider]
	if !ok {
		return ChatPerson{}, ErrCannot
	}
	creds, err := c.chatCredentials(ctx, chat)
	if err != nil {
		return ChatPerson{}, err
	}
	req, err := a.PersonRequest(creds, ref)
	if err != nil {
		return ChatPerson{}, err
	}
	body, err := c.ask(ctx, chat.ChannelID, req)
	if err != nil {
		return ChatPerson{}, err
	}
	return a.Person(body)
}

// A reader asks for names only of a source that has this, so a changed
// signature must fail the build.
var _ ChatNameSource = (*Chats)(nil)

// ChatName is what the platform calls a chat, as a bot in it is told.
func (c *Chats) ChatName(ctx context.Context, chat db.ClaimChatReadRow) (string, error) {
	a, ok := c.reg.chatNames[chat.Provider]
	if !ok {
		return "", ErrCannot
	}
	creds, err := c.chatCredentials(ctx, chat)
	if err != nil {
		return "", err
	}
	req, err := a.ChatNameRequest(creds, chat.ProviderRef)
	if err != nil {
		return "", err
	}
	body, err := c.ask(ctx, chat.ChannelID, req)
	if err != nil {
		return "", err
	}
	return a.ChatName(body)
}

func (c *Chats) chatCredentials(ctx context.Context, chat db.ClaimChatReadRow) (Credentials, error) {
	if chat.BotID == nil {
		return nil, errors.New("the bot that worked in the chat is gone")
	}
	return c.credentials(ctx, chat.TeamID, *chat.BotID, chat.Provider)
}

// ask posts req and keeps its answer for the provider to read: a refusal too,
// where the provider takes one for an answer.
func (c *Chats) ask(ctx context.Context, channel uuid.UUID, req OutboundRequest) ([]byte, error) {
	var answer []byte
	keep := func(then func(int, []byte) error) func(int, []byte) error {
		return func(status int, body []byte) error {
			answer = bytes.Clone(body)
			if then != nil {
				return then(status, body)
			}
			return nil
		}
	}
	req.Accepted = keep(req.Accepted)
	if req.Refused != nil {
		req.Refused = keep(req.Refused)
	}
	if err := c.poster.Post(ctx, channel, req); err != nil {
		return nil, fmt.Errorf("asking the platform: %w", err)
	}
	return answer, nil
}

// credentials are bot's. A channel's own bot has the channel's id.
func (c *Chats) credentials(ctx context.Context, team, bot uuid.UUID, provider string) (Credentials, error) {
	p, ok := c.reg.Get(provider)
	if !ok {
		return nil, fmt.Errorf("no %s provider is registered", provider)
	}
	path := BotSecretPath(team, bot)
	creds := make(Credentials, len(p.Keys()))
	for _, key := range p.Keys() {
		v, err := c.secrets.Get(ctx, path, key)
		if err != nil {
			return nil, fmt.Errorf("reading the bot's %s: %w", key, err)
		}
		creds[key] = v
	}
	return creds, nil
}
