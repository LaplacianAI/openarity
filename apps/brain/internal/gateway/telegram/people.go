package telegram

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// ChatOf is the group a forum topic is in.
func (provider) ChatOf(conversation string) string {
	chat, _, _ := strings.Cut(conversation, ":topic:")
	return chat
}

type chatAdministrators struct {
	ChatID     int64 `json:"chat_id"`
	ReturnBots bool  `json:"return_bots"`
}

// PeopleRequest asks for a group's administrators, bots included: Telegram
// lists nobody else.
func (provider) PeopleRequest(creds gateway.Credentials, chat string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("telegram: no bot token")
	}
	id, _, err := target(chat)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	return call(token, "getChatAdministrators", chatAdministrators{ChatID: id, ReturnBots: true})
}

// People reads getChatAdministrators: never everyone. One who hides behind
// the group's name is left out, as they chose to be.
func (provider) People(body []byte) ([]gateway.ChatPerson, bool, error) {
	var a struct {
		OK     bool `json:"ok"`
		Result []struct {
			User        *user  `json:"user"`
			CustomTitle string `json:"custom_title"`
			IsAnonymous bool   `json:"is_anonymous"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &a); err != nil || !a.OK {
		return nil, false, errors.New("telegram's answer could not be read")
	}
	out := make([]gateway.ChatPerson, 0, len(a.Result))
	for _, m := range a.Result {
		if m.User == nil || m.User.ID == 0 || m.IsAnonymous {
			continue
		}
		p := gateway.ChatPerson{
			Ref: strconv.FormatInt(m.User.ID, 10), Name: displayName(m.User), Title: m.CustomTitle, Bot: m.User.IsBot, Named: true,
		}
		if p.Bot {
			p.MentionRef = m.User.Username
		}
		out = append(out, p)
	}
	return out, false, nil
}

type oneChat struct {
	ChatID int64 `json:"chat_id"`
}

// ChatNameRequest asks about a group: getChat.
func (provider) ChatNameRequest(creds gateway.Credentials, chat string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("telegram: no bot token")
	}
	id, _, err := target(chat)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	return call(token, "getChat", oneChat{ChatID: id})
}

// ChatName reads getChat's answer: the group's title.
func (provider) ChatName(body []byte) (string, error) {
	var a struct {
		OK     bool `json:"ok"`
		Result struct {
			Title string `json:"title"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &a); err != nil || !a.OK || a.Result.Title == "" {
		return "", errors.New("telegram's answer could not be read")
	}
	return a.Result.Title, nil
}
