package custom

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/approval"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

const (
	HeaderTimestamp = "X-Openarity-Timestamp"
	HeaderSignature = "X-Openarity-Signature"
)

const freshness = 5 * time.Minute

func Sign(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "v1:%s:", timestamp)
	mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

type body struct {
	ID      string `json:"id"`
	Text    string `json:"text"`
	SentAt  string `json:"sent_at"`
	ReplyTo string `json:"reply_to"`

	Author struct {
		Ref         string `json:"ref"`
		DisplayName string `json:"display_name"`
		IsBot       bool   `json:"is_bot"`
	} `json:"author"`

	Mentions []struct {
		SenderRef   string `json:"sender_ref"`
		DisplayName string `json:"display_name"`
		IsUs        bool   `json:"is_us"`
	} `json:"mentions"`

	Session struct {
		Ref  string `json:"ref"`
		Kind string `json:"kind"`
	} `json:"session"`

	Attachments []attachment `json:"attachments"`

	// Choice answers a surface a reply showed: the reply's id, and the
	// options chosen by position, counted from 0. The message is then
	// what was chosen, and text is ignored.
	Choice *struct {
		Surface string `json:"surface"`
		Options []int  `json:"options"`
	} `json:"choice"`
}

type attachment struct {
	ID            string `json:"id"`
	Filename      string `json:"filename"`
	MediaType     string `json:"media_type"`
	ContentBase64 string `json:"content_base64"`
}

type provider struct{}

func New() gateway.Provider { return provider{} }

func (provider) Name() string { return "custom" }

func (provider) Routes() []gateway.Route {
	return []gateway.Route{{Method: http.MethodPost}}
}

func (provider) Keys() []string { return []string{gateway.KeySigning} }

func (provider) Verify(req gateway.WebhookRequest, creds gateway.Credentials) error {
	secret := creds.Get(gateway.KeySigning)
	if secret == "" {
		return errors.New("custom: no signing secret")
	}
	return Check(secret, req.Header.Get(HeaderTimestamp), req.Header.Get(HeaderSignature), req.Body, req.ReceivedAt)
}

// Check is what a delivery signed by us must pass: a timestamp within five
// minutes of now, and the signature Sign gives for it and the body. A custom
// channel's webhook and a webhook watcher are both held to it.
func Check(secret, timestamp, signature string, body []byte, now time.Time) error {
	if timestamp == "" {
		return errors.New("custom: no " + HeaderTimestamp)
	}
	at, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("custom: unreadable %s", HeaderTimestamp)
	}
	if drift := now.Sub(time.Unix(at, 0)); drift > freshness || drift < -freshness {
		return errors.New("custom: stale delivery")
	}
	if !hmac.Equal([]byte(signature), []byte(Sign(secret, timestamp, body))) {
		return errors.New("custom: bad signature")
	}
	return nil
}

func (provider) Parse(req gateway.WebhookRequest, _ gateway.Credentials) (gateway.Result, error) {
	var b body
	if err := json.Unmarshal(req.Body, &b); err != nil {
		return gateway.Result{}, fmt.Errorf("custom: %w", err)
	}

	sentAt := req.ReceivedAt
	if b.SentAt != "" {
		parsed, err := time.Parse(time.RFC3339, b.SentAt)
		if err != nil {
			return gateway.Result{}, fmt.Errorf("custom: sent_at: %w", err)
		}
		sentAt = parsed
	}

	if err := b.refConflict(); err != nil {
		return gateway.Result{}, err
	}

	return gateway.Result{Messages: []gateway.Inbound{b.inbound(sentAt)}}, nil
}

func (provider) FetchAttachment(
	_ context.Context, req gateway.WebhookRequest, ref string, _ gateway.Credentials,
) ([]byte, error) {
	var b body
	if err := json.Unmarshal(req.Body, &b); err != nil {
		return nil, fmt.Errorf("custom: %w", err)
	}
	if err := b.refConflict(); err != nil {
		return nil, err
	}

	for i, a := range b.Attachments {
		if a.ref(i) != ref {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(a.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("custom: attachment %s is not base64: %w", ref, err)
		}
		return raw, nil
	}
	return nil, fmt.Errorf("custom: no attachment %s in this delivery", ref)
}

func (b body) inbound(sentAt time.Time) gateway.Inbound {
	var mentions []gateway.Mention
	for _, m := range b.Mentions {
		mentions = append(mentions, gateway.Mention{
			SenderRef:   m.SenderRef,
			DisplayName: m.DisplayName,
			IsUs:        m.IsUs,
		})
	}

	var attachments []gateway.Attachment
	for i, a := range b.Attachments {
		attachments = append(attachments, gateway.Attachment{
			Ref:              a.ref(i),
			ClaimedFilename:  a.Filename,
			ClaimedMediaType: a.MediaType,
			ClaimedSize:      int64(base64.StdEncoding.DecodedLen(len(a.ContentBase64))),
		})
	}

	var choice *gateway.Choice
	if b.Choice != nil {
		choice = &gateway.Choice{Surface: b.Choice.Surface, Options: b.Choice.Options}
	}

	return gateway.Inbound{
		Choice:     choice,
		ExternalID: b.ID,
		Text:       b.Text,
		ReplyTo:    b.ReplyTo,
		Author: gateway.Author{
			Ref:         b.Author.Ref,
			DisplayName: b.Author.DisplayName,
			IsBot:       b.Author.IsBot,
		},
		Session: gateway.Session{
			Ref:  b.Session.Ref,
			Kind: gateway.SessionKind(b.Session.Kind),
		},
		Mentions:    mentions,
		Attachments: attachments,
		SentAt:      sentAt,
	}
}

func (b body) refConflict() error {
	seen := make(map[string]int, len(b.Attachments))
	for i, a := range b.Attachments {
		ref := a.ref(i)
		if first, dup := seen[ref]; dup {
			return fmt.Errorf("custom: attachments %d and %d share the ref %q", first, i, ref)
		}
		seen[ref] = i
	}
	return nil
}

func (a attachment) ref(i int) string {
	if a.ID != "" {
		return a.ID
	}
	return "#" + strconv.Itoa(i)
}

// RepliesToURL marks custom as posting replies to the channel's reply URL.
func (provider) RepliesToURL() {}

// RepliesWithEvents: an event is a reply like the answer, of kind "event",
// with an id of its own.
func (provider) RepliesWithEvents() {}

// SignReply signs a reply the way Sign signs a message, under its own prefix:
// a reply someone captured cannot be posted back to the webhook as a message
// and pass Verify.
func SignReply(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "reply:v1:%s:", timestamp)
	mac.Write(body)
	return "v1=" + hex.EncodeToString(mac.Sum(nil))
}

type replyBody struct {
	ID      string `json:"id"`
	Session struct {
		Ref  string `json:"ref"`
		Kind string `json:"kind"`
	} `json:"session"`
	InReplyTo string `json:"in_reply_to,omitempty"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	// Agent is the agent that wrote it; HandedOverBy, the agent whose post
	// handed it the work, when one did.
	Agent        string `json:"agent,omitempty"`
	HandedOverBy string `json:"handed_over_by,omitempty"`
	// Approval is a prompt's requests (kind "approval"), for a receiver that
	// draws its own controls: one with ask set is its person's to answer, by
	// posting "yes <code>" or "no <code>" back as a message. Text already says
	// so, for a receiver that shows text alone.
	Approval *approval.Prompt `json:"approval,omitempty"`
	// File is a file a run sent (kind "file"), inline; Text is its name.
	File *replyFile `json:"file,omitempty"`
	// Surface is what a run showed (kind "event"), as an A2UI 1.0
	// createSurface message, for a receiver that draws it; Text says it in
	// words. A choice on it is answered by posting a message with choice
	// {surface: this reply's id, options: [positions]}.
	Surface json.RawMessage `json:"surface,omitempty"`
}

// Reply is the signed POST of out to the channel's reply URL. The id lets the
// receiver drop a repeat: the same reply is sent again when an attempt's
// answer was lost.
func (provider) Reply(
	ch gateway.Channel, out gateway.Outbound, creds gateway.Credentials, at time.Time,
) ([]gateway.OutboundRequest, error) {
	secret := creds.Get(gateway.KeySigning)
	switch {
	case ch.ReplyURL == "":
		return nil, errors.New("custom: the channel has no reply URL")
	case secret == "":
		return nil, errors.New("custom: no signing secret")
	}

	b := replyBody{
		ID: out.ID, InReplyTo: out.InReplyTo, Kind: out.Kind, Text: out.Text, Approval: out.Prompt,
		Agent: out.Agent, HandedOverBy: out.HandedOverBy,
	}
	if out.Surface != nil {
		b.Surface = out.Surface.Message
	}
	if out.Kind == "file" {
		file, err := fileOf(out)
		if err != nil {
			return nil, err
		}
		b.File = file
	}
	b.Session.Ref, b.Session.Kind = out.Session.Ref, string(out.Session.Kind)
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, fmt.Errorf("custom: encoding the reply: %w", err)
	}

	ts := strconv.FormatInt(at.Unix(), 10)
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	h.Set(HeaderTimestamp, ts)
	h.Set(HeaderSignature, SignReply(secret, ts, raw))
	return []gateway.OutboundRequest{{URL: ch.ReplyURL, Header: h, Body: raw}}, nil
}
