package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"unicode/utf8"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/markdown"
	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// maxAsks is how many requests of one prompt draw buttons: a message holds
// 50 blocks, and each request takes two. A request past it is still answered
// by typing, as the text says.
const maxAsks = 20

// maxLabel bounds the line naming a request above its buttons.
const maxLabel = 200

// block is one Block Kit block, of the few kinds a reply draws.
type block struct {
	Type    string `json:"type"`
	BlockID string `json:"block_id,omitempty"`
	// Text is a markdown block's words, a string, or a header's, a plain
	// text object.
	Text     any       `json:"text,omitempty"`
	Elements []element `json:"elements,omitempty"`
	// Fields is a section's label and value pairs, two to a row.
	Fields []plain `json:"fields,omitempty"`
}

// element is a button, a menu, checkboxes, or the line of a context block.
type element struct {
	Type        string         `json:"type"`
	Text        any            `json:"text,omitempty"`
	ActionID    string         `json:"action_id,omitempty"`
	Value       string         `json:"value,omitempty"`
	Style       string         `json:"style,omitempty"`
	Placeholder *plain         `json:"placeholder,omitempty"`
	Options     []choiceOption `json:"options,omitempty"`
}

type plain struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func plainText(s string) plain { return plain{Type: "plain_text", Text: s} }

// postBlocks is chat.postMessage with blocks, which markdown_text cannot be
// sent with: the answer goes in a markdown block, and Text is only the
// notification's.
type postBlocks struct {
	Channel     string  `json:"channel"`
	ThreadTS    string  `json:"thread_ts,omitempty"`
	Text        string  `json:"text"`
	Blocks      []block `json:"blocks"`
	UnfurlLinks bool    `json:"unfurl_links"`
	UnfurlMedia bool    `json:"unfurl_media"`
}

// postJSON posts a message of blocks, and reads where it landed, as post
// does: a tap on its buttons names that message, and the prompt it showed is
// found by it.
func postJSON(token string, body postBlocks) (gateway.OutboundRequest, error) {
	req, err := postAs(token, "chat.postMessage", body)
	req.Posted = postedRef
	return req, err
}

func postAs(token, method string, body any) (gateway.OutboundRequest, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: encoding the message: %w", err)
	}
	h := http.Header{}
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Authorization", "Bearer "+token)
	return gateway.OutboundRequest{URL: apiBase + method, Header: h, Body: raw, Accepted: accepted}, nil
}

// approvalBlocks is the buttons under an approval, for each request the chat
// asks its person to answer. A request it does not has none: it went to an
// approver, and a button a person here pressed would only be refused.
func approvalBlocks(p *approval.Prompt) []block {
	if p == nil {
		return nil
	}
	var asks []approval.PromptRequest
	for _, r := range p.Requests {
		if r.Ask && r.ID != "" && len(r.ID) <= maxApprovalID && len(asks) < maxAsks {
			asks = append(asks, r)
		}
	}
	var out []block
	for _, r := range asks {
		if len(p.Requests) > 1 {
			// More than one request in the prompt, even with one left to
			// ask: say which a row of buttons is for.
			label := approval.ToolName(r.Tool)
			if r.Summary != "" {
				label += ": " + r.Summary
			}
			out = append(out, block{Type: "context", Elements: []element{{Type: "plain_text", Text: clipRunes(label, maxLabel)}}})
		}
		out = append(out, block{Type: "actions", BlockID: "approval:" + r.ID, Elements: []element{
			{Type: "button", Text: plainText("Approve"), ActionID: actionApprove, Value: r.ID, Style: "primary"},
			{Type: "button", Text: plainText("Approve for this run"), ActionID: actionApproveRun, Value: r.ID},
			{Type: "button", Text: plainText("Decline…"), ActionID: actionDecline, Value: r.ID, Style: "danger"},
		}})
	}
	return out
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// tapNotice answers a tap where it was made, through the response_url or
// trigger_id Slack gave with it. What is meant for the tapper alone is never
// sent where anyone could read it.
func tapNotice(token string, out gateway.Outbound) (gateway.OutboundRequest, error) {
	n := out.Notice
	var h handle
	if err := json.Unmarshal(n.Handle, &h); err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: the tap's handle could not be read", gateway.ErrUnsendable)
	}
	if !validSession(h.Ref, h.Kind) {
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: the tap's handle names no conversation", gateway.ErrUnsendable)
	}
	if n.Form != nil {
		return declineForm(token, h, n.Form.ID)
	}
	if !slackURL(h.ResponseURL) {
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: the tap's response_url is not Slack's", gateway.ErrUnsendable)
	}
	if n.Settled && !n.Private && n.Drawn != nil {
		if blocks, ok := settledBlocks(n.Drawn, n.Standing != nil, out.Text); ok {
			return hookPost(h.ResponseURL, hookBody{
				ReplaceOriginal: true, Text: clipRunes(Sanitize(out.Text), maxNotification), Blocks: blocks,
			})
		}
	}
	words := out.Text
	if n.Settled && !n.Private && h.Original != "" {
		// A notice written before the original was kept: the outcome goes
		// under the words Slack handed back, not in their place.
		words = h.Original + "\n\n" + out.Text
	}
	parts := markdown.Split(Sanitize(words), messageLimits)
	if len(parts) == 0 {
		return gateway.OutboundRequest{}, errors.New("slack: nothing to send")
	}
	text := parts[0]
	body := hookBody{Text: text, Blocks: []block{{Type: "markdown", Text: text}}}
	switch {
	case n.Private:
		// Private wins over Settled: a word for the tapper alone is never
		// written into the message everybody reads.
		body.ResponseType = "ephemeral"
		_, body.ThreadTS, _ = target(h.Ref)
	case n.Settled:
		body.ReplaceOriginal = true
	default:
		body.ResponseType = "in_channel"
		_, body.ThreadTS, _ = target(h.Ref)
	}
	return hookPost(h.ResponseURL, body)
}

// hookBody is a message sent to a tap's response_url.
type hookBody struct {
	ResponseType    string  `json:"response_type,omitempty"`
	ReplaceOriginal bool    `json:"replace_original"`
	ThreadTS        string  `json:"thread_ts,omitempty"`
	Text            string  `json:"text"`
	Blocks          []block `json:"blocks"`
}

// hookPost is body posted to a response_url, which hookPost's caller has
// checked is Slack's.
func hookPost(url string, body hookBody) (gateway.OutboundRequest, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: encoding the message: %w", err)
	}
	hdr := http.Header{}
	hdr.Set("Content-Type", "application/json; charset=utf-8")
	// No Authorization: a response_url is its own credential, and the bot's
	// token goes only to Slack's API.
	return gateway.OutboundRequest{URL: url, Header: hdr, Body: raw, Accepted: acceptedURL}, nil
}

// settledBlocks is a tapped message redrawn from what was stored, its
// controls gone and the outcome under it: an approval's blocks, or what a
// run showed, or, for a prompt stored before its blocks, its words. A
// prompt whose requests each say where they stand (standing) has the
// outcome on its request's line already, and keeps the buttons of those
// still waiting. ok is false past what a message holds.
func settledBlocks(drawn *gateway.Outbound, standing bool, outcome string) ([]block, bool) {
	bs := drawn.Blocks
	switch {
	case bs != nil && drawn.Prompt != nil && standing:
		blocks, ok := drawBlocks(bs, "", true)
		blocks = append(blocks, approvalBlocks(drawn.Prompt)...)
		return blocks, ok && len(blocks) <= maxBlocks
	case bs != nil:
	case drawn.Surface != nil:
		if drawn.Surface.By != "" {
			bs = []surface.Block{{Kind: surface.BlockContext, Text: drawn.Surface.By}}
		}
		bs = append(bs, drawn.Surface.Blocks...)
	default:
		bs = []surface.Block{{Kind: surface.BlockText, Text: drawn.Text}}
	}
	blocks, ok := drawBlocks(append(bs, surface.Block{Kind: surface.BlockText, Text: outcome}), "", true)
	return blocks, ok
}

// acceptedURL reads a response_url's answer: plain "ok" on success. One that
// is JSON and says "ok": false is a refusal.
func acceptedURL(status int, body []byte) error {
	var a struct {
		OK *bool `json:"ok"`
	}
	if json.Unmarshal(body, &a) == nil && a.OK != nil {
		return accepted(status, body)
	}
	return nil
}

// declineForm opens the modal that asks for a reason, with views.open and
// the tap's trigger_id. The modal carries the conversation and the request it
// is for, because its submission says neither.
func declineForm(token string, h handle, approvalID string) (gateway.OutboundRequest, error) {
	switch {
	case h.TriggerID == "" || len(h.TriggerID) > maxID:
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: no trigger id to open a form with", gateway.ErrUnsendable)
	case approvalID == "" || len(approvalID) > maxApprovalID:
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: a form for no approval", gateway.ErrUnsendable)
	case !slackURL(h.ResponseURL):
		return gateway.OutboundRequest{}, fmt.Errorf("%w: slack: the tap's response_url is not Slack's", gateway.ErrUnsendable)
	}
	meta, err := json.Marshal(modalState{Ref: h.Ref, Kind: h.Kind, Approval: approvalID, URL: h.ResponseURL, Message: h.Message})
	if err != nil {
		return gateway.OutboundRequest{}, fmt.Errorf("slack: %w", err)
	}
	type input struct {
		Type     string `json:"type"`
		BlockID  string `json:"block_id"`
		Optional bool   `json:"optional"`
		Label    plain  `json:"label"`
		Element  struct {
			Type      string `json:"type"`
			ActionID  string `json:"action_id"`
			Multiline bool   `json:"multiline"`
			MaxLength int    `json:"max_length"`
		} `json:"element"`
	}
	in := input{Type: "input", BlockID: reasonBlock, Optional: true, Label: plainText("Reason")}
	in.Element.Type, in.Element.ActionID, in.Element.Multiline, in.Element.MaxLength = "plain_text_input", reasonAction, true, maxReason
	body := map[string]any{
		"trigger_id": h.TriggerID,
		"view": map[string]any{
			"type":             "modal",
			"callback_id":      declineCallback,
			"private_metadata": string(meta),
			"title":            plainText("Decline"),
			"submit":           plainText("Decline"),
			"close":            plainText("Cancel"),
			"blocks":           []input{in},
		},
	}
	return postAs(token, "views.open", body)
}
