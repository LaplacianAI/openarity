package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

var _ gateway.StatusEditor = provider{}

// notEditable are chat.update's refusals for a message it will never edit:
// gone, not the app's, or past the workspace's edit window. A new status
// message is posted instead.
var notEditable = []string{"message_not_found", "cant_update_message", "edit_window_closed"}

// statusBlocks draws a run's status: each thing it said, a delegate's under
// its name, then its steps on one small line. ok is false past what a
// message holds.
func statusBlocks(st *gateway.Status, ref string) ([]block, bool) {
	var bs []surface.Block
	for _, l := range st.Said() {
		if l.By != "" {
			bs = append(bs, surface.Block{Kind: surface.BlockContext, Text: l.By})
		}
		bs = append(bs, surface.Block{Kind: surface.BlockText, Text: l.Text})
	}
	if steps := st.Steps(); steps != "" {
		// A context line is plain text, where a tool's code marks would show.
		bs = append(bs, surface.Block{Kind: surface.BlockContext, Text: strings.ReplaceAll(steps, "`", "")})
	}
	if len(bs) == 0 {
		return nil, false
	}
	return drawBlocks(bs, ref, false)
}

// statusText is a status's notification: its newest words, or its steps.
func statusText(st *gateway.Status) string {
	if said := st.Said(); len(said) > 0 {
		return said[len(said)-1].Text
	}
	return st.Steps()
}

// chatUpdate is chat.update: the message at channel and ts, drawn again.
type chatUpdate struct {
	Channel string  `json:"channel"`
	TS      string  `json:"ts"`
	Text    string  `json:"text"`
	Blocks  []block `json:"blocks"`
}

// EditStatus draws the run's status into the message posted as ref, with
// chat.update, which notifies nobody.
func (provider) EditStatus(
	_ gateway.Channel, open gateway.OpenMessage, out gateway.Outbound, creds gateway.Credentials, _ time.Time,
) (gateway.OutboundRequest, error) {
	ref := open.Ref
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if out.Status == nil {
		return gateway.OutboundRequest{}, errors.New("slack: a status edit with no status")
	}
	channel, ts, _ := strings.Cut(checkedRef(ref), ":")
	if channel == "" {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: %q names no message to edit", ref)
	}
	blocks, ok := statusBlocks(out.Status, out.ID)
	if !ok {
		return gateway.OutboundRequest{}, gateway.ErrStatusFull
	}
	req, err := postAs(token, "chat.update", chatUpdate{
		Channel: channel, TS: ts, Text: clipRunes(Sanitize(statusText(out.Status)), maxNotification), Blocks: blocks,
	})
	req.Accepted = updated
	return req, err
}

// updated reads chat.update's answer: a refusal to edit the message at all
// is ErrNotEditable, and anything else is read as a post's answer is.
func updated(status int, body []byte) error {
	var a struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &a) == nil && !a.OK && slices.Contains(notEditable, a.Error) {
		return fmt.Errorf("%w: slack said %s", gateway.ErrNotEditable, a.Error)
	}
	return accepted(status, body)
}
