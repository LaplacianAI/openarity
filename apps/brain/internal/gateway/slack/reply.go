package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/markdown"
)

// messageLimits is what one message's markdown_text holds: 12,000
// characters. Slack counts no blocks in it.
var messageLimits = markdown.Limits{Runes: 12000, Blocks: 1 << 30}

// maxNotification bounds the text a message with blocks carries for its
// notification, which Slack shows in place of the blocks.
const maxNotification = 3000

// postMessage is chat.postMessage with markdown_text, which takes standard
// Markdown as written. Unfurling is off: Slack's servers would fetch a link
// in the answer to preview it, which sends whatever is in the URL somewhere
// without a click.
type postMessage struct {
	Channel     string `json:"channel"`
	ThreadTS    string `json:"thread_ts,omitempty"`
	Markdown    string `json:"markdown_text"`
	UnfurlLinks bool   `json:"unfurl_links"`
	UnfurlMedia bool   `json:"unfurl_media"`
}

// Reply sends the answer in the conversation it came from: a channel's in
// its thread. One too long for a message is several, in order. An approval
// that asks its person here ends in the buttons to answer it; a notice about
// a tap is answered where the tap was made.
func (provider) Reply(
	_ gateway.Channel, out gateway.Outbound, creds gateway.Credentials, _ time.Time,
) ([]gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return nil, errors.New("slack: no bot token")
	}
	if out.Kind == "notice" && out.Notice != nil && len(out.Notice.Handle) > 0 {
		req, err := tapNotice(token, out)
		if err != nil {
			return nil, err
		}
		return []gateway.OutboundRequest{req}, nil
	}
	if out.Kind == "file" {
		// A file goes in FileRequest's steps, each built from the answer
		// before it, which a list built up front cannot be.
		return nil, errors.New("slack: a file is sent by FileRequest, in steps")
	}
	channel, thread, err := target(out.Session.Ref)
	if err != nil {
		return nil, err
	}
	if out.Status != nil {
		// A run's status message, its first post: one past what a message
		// holds is sent as this row's own line below.
		if blocks, ok := statusBlocks(out.Status, out.ID); ok {
			req, err := postJSON(token, postBlocks{
				Channel: channel, ThreadTS: thread, Text: clipRunes(Sanitize(statusText(out.Status)), maxNotification), Blocks: blocks,
			})
			if err != nil {
				return nil, err
			}
			req.StatusDrawn = true
			return []gateway.OutboundRequest{req}, nil
		}
	}
	if out.Blocks != nil {
		// The brain's own message laid out: an approval ends in its buttons.
		// One past what a message holds, buttons and all, is sent as Text
		// below, which Slack would otherwise refuse for good.
		blocks, ok := drawBlocks(out.Blocks, out.ID, false)
		if out.Kind == "approval" {
			blocks = append(blocks, approvalBlocks(out.Prompt)...)
		}
		if ok && len(blocks) <= maxBlocks {
			req, err := postJSON(token, postBlocks{
				Channel: channel, ThreadTS: thread, Text: clipRunes(Sanitize(out.Text), maxNotification), Blocks: blocks,
			})
			if err != nil {
				return nil, err
			}
			return []gateway.OutboundRequest{req}, nil
		}
	}
	if out.Surface != nil {
		// What a run showed is drawn, with Text the notification's; one
		// past what a message holds is sent as Text below.
		if blocks, ok := surfaceBlocks(out.Surface, out.ID); ok {
			req, err := postJSON(token, postBlocks{
				Channel: channel, ThreadTS: thread, Text: clipRunes(Sanitize(out.Text), maxNotification), Blocks: blocks,
			})
			if err != nil {
				return nil, err
			}
			return []gateway.OutboundRequest{req}, nil
		}
	}
	parts := markdown.Split(Sanitize(out.Text), messageLimits)
	if len(parts) == 0 {
		return nil, errors.New("slack: nothing to send")
	}
	var buttons []block
	if out.Kind == "approval" {
		// The buttons go under the last part, but the sender keeps where the
		// first landed, so a tap on them names a message no prompt was
		// posted as, and its answer is redrawn from the words Slack hands
		// back. Only an approval past what one message holds is sent so.
		buttons = approvalBlocks(out.Prompt)
	}
	reqs := make([]gateway.OutboundRequest, 0, len(parts))
	for i, part := range parts {
		var req gateway.OutboundRequest
		var err error
		if i == len(parts)-1 && len(buttons) > 0 {
			req, err = postJSON(token, postBlocks{
				Channel: channel, ThreadTS: thread, Text: part,
				Blocks: append([]block{{Type: "markdown", Text: part}}, buttons...),
			})
		} else {
			req, err = post(token, postMessage{Channel: channel, ThreadTS: thread, Markdown: part})
		}
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
	}
	return reqs, nil
}

// Notice tells a sender nobody has let in where they stand, in the thread or
// direct message they wrote in, naming them by a mention so nobody else takes
// it as theirs.
func (provider) Notice(_ gateway.Channel, n gateway.Notice, creds gateway.Credentials) (gateway.OutboundRequest, error) {
	token := creds.Get(KeyBotToken)
	if token == "" {
		return gateway.OutboundRequest{}, errors.New("slack: no bot token")
	}
	if n.Text == "" {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: no words for a %q notice", n.Kind)
	}
	channel, thread, err := target(n.Session.Ref)
	if err != nil {
		return gateway.OutboundRequest{}, err
	}
	name := "Hello"
	if userPattern.MatchString(n.Sender.Ref) {
		name = "<@" + n.Sender.Ref + ">"
	}
	return post(token, postMessage{Channel: channel, ThreadTS: thread, Markdown: name + ", " + n.Text})
}

func post(token string, body postMessage) (gateway.OutboundRequest, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: encoding the message: %w", err)
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Authorization", "Bearer "+token)
	return gateway.OutboundRequest{URL: apiBase + "chat.postMessage", Header: h, Body: raw, Accepted: accepted, Posted: postedRef}, nil
}

// postedRef reads where chat.postMessage put the message, "<channel>:<ts>":
// the ref of a session whose thread hangs from it. Anything else in the
// answer is not kept.
func postedRef(body []byte) string {
	var a struct {
		OK      bool   `json:"ok"`
		Channel string `json:"channel"`
		TS      string `json:"ts"`
	}
	if json.Unmarshal(body, &a) != nil || !a.OK {
		return ""
	}
	return messageRef(a.Channel, a.TS)
}

// target reads back the channel and thread sessionOf named.
func target(ref string) (channel, thread string, err error) {
	channel, thread, _ = strings.Cut(ref, ":")
	if channel == "" || strings.ContainsAny(channel, "/?#") {
		return "", "", fmt.Errorf("slack: session %q names no channel", ref)
	}
	return channel, thread, nil
}

// final is the refusals no retry fixes: the message or where it goes is
// wrong, or the app may not post there, and asking an hour later asks the
// same.
var final = []string{
	"channel_not_found", "not_in_channel", "is_archived", "msg_too_long", "no_text",
	"invalid_arguments", "markdown_text_conflict", "invalid_blocks", "restricted_action",
	"cannot_reply_to_message", "invalid_auth", "not_authed", "account_inactive",
	"token_revoked", "missing_scope", "file_uploads_disabled", "expired_trigger_id", "invalid_trigger_id", "trigger_exchanged",
}

// accepted reads chat.postMessage's answer: Slack says no with a 200 and
// "ok": false. Its error is a code, never the token, so it is passed on. A
// missing scope also names the scope the call needed, so whoever reads the
// error knows what to grant the app.
func accepted(_ int, body []byte) error {
	code, said, err := refused(body)
	switch {
	case err != nil:
		return err
	case said == "":
		return nil
	case slices.Contains(final, code):
		return fmt.Errorf("%w: %s", gateway.ErrUnsendable, said)
	}
	return errors.New(said)
}

// refused is what Slack said when it said no: its code as it came, to compare
// and never to show, and that in words, "" when it did not say no.
func refused(body []byte) (code, said string, err error) {
	var a struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Needed string `json:"needed"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return "", "", errors.New("slack's answer could not be read")
	}
	if a.OK {
		return "", "", nil
	}
	said = "slack said " + clip(a.Error)
	if a.Error == "missing_scope" && a.Needed != "" {
		said += " (the app needs " + clipScopes(a.Needed) + ")"
	}
	return a.Error, said, nil
}

// clip keeps an error code to what a code is made of, so an answer cannot
// write anything else into the reply's last error.
func clip(code string) string { return clipTo(code, maxCode, "_", "no reason") }

// clipScopes keeps Slack's needed scopes to what scopes are made of, as clip
// does a code: "files:write" or "chat:write,files:write".
func clipScopes(scopes string) string {
	return clipTo(scopes, maxScopes, "_:,.", "a scope Slack did not name")
}

const (
	// maxCode is past Slack's longest error code.
	maxCode = 64
	// maxScopes is room for a few scopes, as a call needing more than one
	// names them all.
	maxScopes = 128
)

// clipTo keeps the lowercase letters, digits and extra characters of s, up
// to most bytes, or empty when none are left.
func clipTo(s string, most int, extra, empty string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= most {
			break
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune(extra, r) {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return empty
	}
	return b.String()
}

// wordJoiner is invisible and breaks the token Slack would read.
const wordJoiner = "\u2060"

// broadcasts are the words that notify a whole channel or workspace.
var broadcasts = []string{"here", "channel", "everyone"}

// Sanitize makes an answer safe to post. An agent's answer can carry text a
// prompt injection chose, so:
//
//   - an image becomes a link, which waits for the reader.
//   - a broadcast is broken: <!here>, <!channel>, <!everyone> and a user
//     group's <!subteam^…> become text, and so do @here, @channel and
//     @everyone, so an answer can never notify everyone in a channel.
//
// Code is left exactly as written, where both are only text.
func Sanitize(text string) string { return markdown.Rewrite(text, markdown.Images, noBroadcast) }

func noBroadcast(s string) (string, int, bool) {
	if strings.HasPrefix(s, "<!") {
		return "<" + wordJoiner + "!", 2, true
	}
	if s[0] != '@' {
		return "", 0, false
	}
	for _, w := range broadcasts {
		if len(s) >= 1+len(w) && strings.EqualFold(s[1:1+len(w)], w) {
			return "@" + wordJoiner + s[1:1+len(w)], 1 + len(w), true
		}
	}
	return "", 0, false
}
