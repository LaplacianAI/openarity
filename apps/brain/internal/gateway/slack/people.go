package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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
	return form(token, "conversations.members", url.Values{"channel": {chat}, "limit": {membersAsked}}), nil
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
	if err := json.Unmarshal(body, &a); err != nil || !a.OK {
		return nil, false, errors.New("the answer Slack gave could not be read")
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
		return gateway.ChatPerson{}, accepted(0, body)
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
