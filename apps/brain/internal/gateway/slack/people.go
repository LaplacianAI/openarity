package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// membersAsked is the most of a channel's members read: who else is there is
// known once they write.
const membersAsked = "200"

// ChatOf is the channel or group message a thread is in.
func (provider) ChatOf(conversation string) string {
	channel, _, _ := strings.Cut(conversation, ":")
	return channel
}

// AnswersUnnamed: someone an agent asked in a thread answers it there without
// naming it. Slack sends the app every message of the thread.
func (provider) AnswersUnnamed() {}

// PeopleRequest asks who is in a channel: conversations.members, which needs
// the scope the app reads that kind of channel by.
func (provider) PeopleRequest(creds gateway.Credentials, chat string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if !channelPattern.MatchString(chat) {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: %q is not a channel", chat)
	}
	req := form(token, "conversations.members", url.Values{"channel": {chat}, "limit": {membersAsked}})
	req.Accepted = nil // People reads the answer, refusals included
	return req, nil
}

// People reads the first page of conversations.members: accounts alone, which
// Person names.
func (provider) People(body []byte) ([]gateway.ChatPerson, bool, error) {
	var a struct {
		OK      bool     `json:"ok"`
		Members []string `json:"members"`
		Meta    struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return nil, false, errors.New("the answer Slack gave could not be read")
	}
	if !a.OK {
		return nil, false, whoRefused(body)
	}
	out := make([]gateway.ChatPerson, 0, len(a.Members))
	for _, m := range a.Members {
		if userPattern.MatchString(m) {
			out = append(out, gateway.ChatPerson{Ref: m})
		}
	}
	return out, a.Meta.Next == "", nil
}

// PersonRequest asks who one account is: users.info, which needs users:read.
// Its answer is read by Person, refusals included.
func (provider) PersonRequest(creds gateway.Credentials, ref string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if !userPattern.MatchString(ref) {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: %q is not a Slack user", ref)
	}
	req := form(token, "users.info", url.Values{"user": {ref}})
	req.Accepted = nil
	req.Refused = func(status int, _ []byte) error {
		if status == http.StatusTooManyRequests {
			return fmt.Errorf("%w: Slack answered %d", gateway.ErrRateLimited, status)
		}
		return fmt.Errorf("slack answered %d", status)
	}
	return req, nil
}

// Person reads users.info: the name they go by, their job title and whether
// they are a bot. An account Slack does not show, or that is deactivated, is
// gone.
func (provider) Person(body []byte) (gateway.ChatPerson, error) {
	var a struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		User  struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			Deleted bool   `json:"deleted"`
			IsBot   bool   `json:"is_bot"`
			Profile struct {
				profile
				Title string `json:"title"`
			} `json:"profile"`
		} `json:"user"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return gateway.ChatPerson{}, errors.New("the answer Slack gave could not be read")
	}
	switch {
	case !a.OK && (a.Error == "user_not_found" || a.Error == "user_not_visible"):
		return gateway.ChatPerson{Named: true, Gone: true}, nil
	case !a.OK && a.Error == "ratelimited":
		return gateway.ChatPerson{}, fmt.Errorf("%w: slack said %s", gateway.ErrRateLimited, a.Error)
	case !a.OK:
		return gateway.ChatPerson{}, whoRefused(body)
	case a.User.ID == "":
		return gateway.ChatPerson{}, errors.New("slack named no user")
	}
	name := a.User.Profile.name()
	if name == "" {
		name = a.User.Name
	}
	return gateway.ChatPerson{
		Ref: a.User.ID, Name: name, Title: a.User.Profile.Title, Bot: a.User.IsBot, Named: true, Gone: a.User.Deleted,
	}, nil
}

// whoScopes is what the app needs to say who is in a channel: its members, in
// a public and a private one, and who each is. A new app asks for them
// (docs, the manifest); one made before may have none.
var whoScopes = []string{"channels:read", "groups:read", "users:read"}

// whoRefused is Slack's refusal to say who is in a channel. For want of a
// scope it says which the app has, so what is told is each it still lacks, not
// one more after every reinstall. One that lacks none asked of a group
// message, which takes mpim:read: left out of the app on purpose.
func whoRefused(body []byte) error {
	said := accepted(0, body)
	var a struct {
		Error    string `json:"error"`
		Needed   string `json:"needed"`
		Provided string `json:"provided"`
	}
	if json.Unmarshal(body, &a) != nil || a.Error != "missing_scope" {
		return said
	}
	has, needs := scopesOf(a.Provided), scopesOf(a.Needed)
	var missing []string
	for _, s := range whoScopes {
		if len(has) > 0 && !slices.Contains(has, s) || len(has) == 0 && slices.Contains(needs, s) {
			missing = append(missing, s)
		}
	}
	switch {
	case len(missing) > 0:
		return &gateway.MissingScopes{Scopes: missing, Said: said}
	case slices.Contains(needs, "mpim:read"):
		return fmt.Errorf("%w: %w", gateway.ErrGroupMessage, said)
	default:
		return said
	}
}

func scopesOf(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ' ' })
}

// ChatNameRequest asks what a channel is called: conversations.info, which
// needs what reading its members does.
func (p provider) ChatNameRequest(creds gateway.Credentials, chat string) (gateway.OutboundRequest, error) {
	return p.ChannelRequest(creds, chat)
}

// ChatName reads conversations.info's answer: "#finance", archived or not. A
// group message's own name is made of its members' handles, so it is not one.
func (provider) ChatName(body []byte) (string, error) {
	var a channelInfo
	if err := json.Unmarshal(body, &a); err != nil {
		return "", errors.New("the answer Slack gave could not be read")
	}
	switch {
	case !a.OK:
		return "", accepted(0, body)
	case a.Channel.IsMpIM:
		return gateway.GroupMessage, nil
	case a.Channel.Name == "":
		return "", errors.New("slack named no channel")
	}
	return "#" + a.Channel.Name, nil
}
