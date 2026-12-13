package telegram

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

var _ gateway.StatusEditor = provider{}

// statusText is a run's status as rich Markdown: each thing it said, a
// delegate's under its name in italics, then its steps on one italic line.
func statusText(st *gateway.Status) string {
	var parts []string
	for _, l := range st.Said() {
		if l.By != "" {
			parts = append(parts, contextLine(l.By))
		}
		parts = append(parts, l.Text)
	}
	if steps := st.Steps(); steps != "" {
		// A step names its tool as code, which stays code in the italics.
		parts = append(parts, "_"+steps+"_")
	}
	return strings.Join(parts, "\n\n")
}

// fitsOne is whether a status's words are one rich message.
func fitsOne(text string) bool { return len(Split(Sanitize(text))) == 1 }

type editRichMessage struct {
	ChatID      int64       `json:"chat_id"`
	MessageID   int64       `json:"message_id"`
	RichMessage richMessage `json:"rich_message"`
}

// EditStatus draws the run's status into the message posted as ref, with
// editMessageText, which notifies nobody.
func (provider) EditStatus(
	_ gateway.Channel, open gateway.OpenMessage, out gateway.Outbound, creds gateway.Credentials, _ time.Time,
) (gateway.OutboundRequest, error) {
	ref := open.Ref
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("telegram: no bot token")
	}
	if out.Status == nil {
		return gateway.OutboundRequest{}, errors.New("telegram: a status edit with no status")
	}
	chat, _, _ := strings.Cut(ref, ":")
	chatID, err := strconv.ParseInt(chat, 10, 64)
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("telegram: %q names no chat", ref)
	}
	messageID, ok := messageIn(ref, chatID)
	if !ok {
		return gateway.OutboundRequest{}, fmt.Errorf("telegram: %q names no message", ref)
	}
	text := statusText(out.Status)
	if !fitsOne(text) {
		return gateway.OutboundRequest{}, gateway.ErrStatusFull
	}
	req, err := call(token, "editMessageText", editRichMessage{
		ChatID: chatID, MessageID: messageID, RichMessage: richMessage{Markdown: Sanitize(text)},
	})
	req.Refused = refusedEdit
	return req, err
}

// refusedEdit reads editMessageText's refusal: a message gone or past
// editing is ErrNotEditable, and one already showing these words was edited
// all the same.
func refusedEdit(status int, body []byte) error {
	var a struct {
		Description string `json:"description"`
	}
	_ = json.Unmarshal(body, &a)
	d := strings.ToLower(a.Description)
	switch {
	case strings.Contains(d, "message is not modified"):
		return nil
	case strings.Contains(d, "message to edit not found"), strings.Contains(d, "message can't be edited"):
		return fmt.Errorf("%w: telegram said %d", gateway.ErrNotEditable, status)
	}
	return fmt.Errorf("the reply URL answered %d", status)
}

// postedRef reads where a sent message landed, "<chat>:<message id>", as an
// incoming message's ExternalID is written; empty when the answer says no.
func postedRef(body []byte) string {
	var a struct {
		OK     bool `json:"ok"`
		Result struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID int64 `json:"id"`
			} `json:"chat"`
		} `json:"result"`
	}
	if json.Unmarshal(body, &a) != nil || !a.OK || a.Result.MessageID == 0 || a.Result.Chat.ID == 0 {
		return ""
	}
	return strconv.FormatInt(a.Result.Chat.ID, 10) + ":" + strconv.FormatInt(a.Result.MessageID, 10)
}
