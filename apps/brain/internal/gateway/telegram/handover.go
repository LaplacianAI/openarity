package telegram

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// CanHandTo is a Telegram channel's rule: an agent can be handed to in a
// group, or a forum topic, where its bot is.
func (provider) CanHandTo(kind gateway.SessionKind, bot *gateway.HandoverBot) (bool, string) {
	return gateway.HandsOverInChats(kind, bot)
}

// username is a Telegram username as @username names it: 5 to 32 letters,
// digits and _, starting with a letter.
var username = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{4,31}$`)

// Mention is a bot by its @username, which Telegram links and the bot is
// sent, and a person by a link to their account, which notifies them whether
// or not they have a username. A ref that is neither is the plain name.
func (provider) Mention(m gateway.OutMention) string {
	switch {
	case m.Kind == gateway.MentionBot && username.MatchString(m.Ref):
		return "@" + m.Ref
	case m.Kind == gateway.MentionPerson && account.MatchString(m.Ref):
		return "[" + linkText.Replace(m.Name) + "](tg://user?id=" + m.Ref + ")"
	}
	return m.Plain()
}

// account is a person's numeric id, and linkText a name kept from ending the
// link's text or being drawn as anything but itself.
var (
	account  = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
	linkText = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`, "`", "\\`", "~", `\~`, "|", `\|`, "<", "")
)

type chatMember struct {
	ChatID int64 `json:"chat_id"`
	UserID int64 `json:"user_id"`
}

// InChatRequest asks whether the bot is in a conversation's group with
// getChatMember about itself: a topic has the bots of its group.
func (provider) InChatRequest(creds gateway.Credentials, conversation string) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("telegram: no bot token")
	}
	chat, _, err := target(conversation)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	self, err := strconv.ParseInt(creds.Get(KeyBotID), 10, 64)
	if err != nil {
		return gateway.OutboundRequest{}, errors.New("telegram: the bot's own id is not known")
	}
	req, err := call(token, "getChatMember", chatMember{ChatID: chat, UserID: self})
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	// InChat reads the answer, a refusal included.
	req.Accepted = nil
	req.Refused = func(int, []byte) error { return nil }
	return req, nil
}

// InChat reads getChatMember's answer. Telegram refuses a bot that asks of a
// group it is not in: it was removed (403), or never was in it ("chat not
// found"). A token it no longer takes is a Refusal: it would say no again.
func (provider) InChat(body []byte) (bool, error) {
	var a struct {
		OK          bool   `json:"ok"`
		Code        int    `json:"error_code"`
		Description string `json:"description"`
		Result      struct {
			Status   string `json:"status"`
			IsMember bool   `json:"is_member"`
			MaySend  bool   `json:"can_send_messages"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return false, errors.New("telegram's answer could not be read")
	}
	switch {
	case !a.OK && (a.Code == http.StatusForbidden || strings.Contains(a.Description, "chat not found")):
		return false, nil
	case !a.OK && (a.Code == http.StatusUnauthorized || a.Code == http.StatusNotFound):
		return false, &gateway.Refusal{Msg: "telegram no longer takes the bot's token; give the bot its new one"}
	case !a.OK:
		return false, fmt.Errorf("telegram would not say whether the bot is in the chat (%d)", a.Code)
	}
	switch a.Result.Status {
	case "creator", "administrator", "member":
		return true, nil
	case "restricted":
		// In it and muted, it could not answer: no better than not there.
		return a.Result.IsMember && a.Result.MaySend, nil
	case "left", "kicked":
		return false, nil
	}
	return false, errors.New("telegram gave the bot's place in the chat as something unknown")
}
