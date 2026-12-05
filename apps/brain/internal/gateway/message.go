package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type SessionKind string

const (
	SessionDirect SessionKind = "direct"
	SessionGroup  SessionKind = "group"
	SessionThread SessionKind = "thread"
)

const (
	SenderRefMax  = 256
	SessionRefMax = 256
	// MentionTokenMax bounds a mention's Token and Handle, which name one
	// person: an address, never a sentence.
	MentionTokenMax = 64
)

type Session struct {
	Ref  string
	Kind SessionKind
	// Builder starts the conversation as the builder's, which answers it in
	// place of the hub. Only the dashboard starts one, and only when it
	// begins: a session never changes who answers it.
	Builder bool
}

type Author struct {
	Ref         string
	DisplayName string
	IsBot       bool
}

type Mention struct {
	SenderRef   string
	DisplayName string
	IsUs        bool
	// Token is the text the message names them by, exactly as it appears in
	// Text; empty when the platform keeps no such text. Only a mention with
	// one is shown to a model by name.
	Token string
	// Handle is what a model is shown to name them back by: empty when it
	// may be shown none, as a phone number never is.
	Handle string
}

type Attachment struct {
	Ref              string
	ClaimedFilename  string
	ClaimedMediaType string
	ClaimedSize      int64
}

type Enrichment struct {
	Replace map[string]string
}

type Inbound struct {
	ExternalID string

	Author  Author
	Session Session

	Text string

	Mentions []Mention

	Attachments []Attachment

	Enrichment Enrichment

	ReplyTo string

	SentAt time.Time

	// Historical is a message from before the bot was there, which the
	// platform sent when it was linked: stored, never answered.
	Historical bool

	// ToSelf is the account's owner writing to the account itself, as in
	// WhatsApp's "Message yourself": it asks the bot whatever the channel's
	// answers_in, since nobody else is in that conversation, and needs the
	// channel's trigger word when it has one.
	ToSelf bool

	// Answer is a person answering a request with the platform's own control
	// (a button, a keyboard, a poll) rather than typing. Text is then what
	// they pressed, as the conversation should read it. It is only an
	// input: the gateway decides whether it may answer anything.
	Answer *Answer
}

// Decision is what a person chose on a request.
type Decision string

const (
	Approve    Decision = "approve"
	ApproveRun Decision = "approve_run"
	Decline    Decision = "decline"
	// DeclineAsk is Decline with a form for the reason, which the platform
	// opens before anything is decided: Slack's modal.
	DeclineAsk Decision = "decline_ask"
)

// Answer names a request one of three ways, whichever the platform carries:
// its id, from a button the brain drew; its code; or, for a poll, the
// SHA-256 of each option chosen, which the gateway matches against the
// options PollOptions draws for the requests waiting in the conversation.
type Answer struct {
	ApprovalID string
	Code       string
	Hashes     [][]byte
	Decision   Decision
	Reason     string
	// Handle is what the platform needs to answer the tap where it was made:
	// Slack's response_url and trigger_id, Telegram's callback query id and
	// message. The gateway keeps it for the notice and never reads it.
	Handle json.RawMessage
}

type Result struct {
	Messages []Inbound
	Ack      []byte
}

func (in Inbound) Validate() error {
	switch {
	case in.ExternalID == "":
		return errors.New("no ExternalID, which is the idempotency key")
	case in.Author.Ref == "":
		return errors.New("no Author.Ref, so the sender cannot be resolved")
	case in.Session.Ref == "":
		return errors.New("no Session.Ref, so it belongs to no conversation")
	case utf8.RuneCountInString(in.Author.Ref) > SenderRefMax:
		return fmt.Errorf("Author.Ref is %d characters, over the %d a sender ref may be",
			utf8.RuneCountInString(in.Author.Ref), SenderRefMax)
	case utf8.RuneCountInString(in.Session.Ref) > SessionRefMax:
		return fmt.Errorf("Session.Ref is %d characters, over the %d a session ref may be",
			utf8.RuneCountInString(in.Session.Ref), SessionRefMax)
	}

	switch in.Session.Kind {
	case SessionDirect, SessionGroup, SessionThread:
	default:
		return fmt.Errorf("session kind %q is not direct, group or thread", in.Session.Kind)
	}

	for i, m := range in.Mentions {
		switch {
		case m.SenderRef == "":
			return fmt.Errorf("mention %d has no SenderRef", i)
		case utf8.RuneCountInString(m.SenderRef) > SenderRefMax:
			return fmt.Errorf("mention %d has a SenderRef of %d characters, over the %d allowed",
				i, utf8.RuneCountInString(m.SenderRef), SenderRefMax)
		case utf8.RuneCountInString(m.Token) > MentionTokenMax || utf8.RuneCountInString(m.Handle) > MentionTokenMax:
			return fmt.Errorf("mention %d has a Token or Handle over the %d characters allowed", i, MentionTokenMax)
		case m.Token != "" && !strings.Contains(in.Text, m.Token):
			return fmt.Errorf("mention %d's Token %q is not in the text", i, m.Token)
		}
	}
	return nil
}
