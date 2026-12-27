package gateway

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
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
)

type Session struct {
	Ref  string
	Kind SessionKind
	// Builder starts the conversation as the builder's, which answers it in
	// place of any agent. Only the dashboard starts one, and only when it
	// begins: a session never changes who answers it.
	Builder bool
	// Agent starts the conversation as this agent's, which answers it in
	// place of the channel's. Only the dashboard names one, when it begins,
	// and only one of the channel's team; nil is the channel's agent.
	Agent *uuid.UUID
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
	// Agent is the agent whose bot it is, one of this channel's: every agent
	// there reads its name, and not "you", which is only one of them. Bot is
	// which bot, so that one is told the name is its own (mention.Called).
	Agent string
	Bot   uuid.UUID
	// Person marks one who has an agent's name, so it is not read as the
	// agent.
	Person bool
	// Token is the text the message names them by, exactly as it appears in
	// Text; empty when the platform keeps no such text. Only a mention with
	// one is shown to a model by name. One that is not in the text, or is too
	// long, is dropped as the message is kept (mention.Keep), never the
	// message.
	Token string
	// Handle is what a model is shown to name them back by: @ and letters or
	// digits. It must never be a phone number: a provider that knows only
	// the number leaves it empty, and the person is shown by name. Only the
	// provider can tell a number from an id, so the gateway trusts it here.
	Handle string
	// At is a platform that hides its mark for them (Slack's <@U123>): a model
	// reads @ before the name, so it still knows they were called on.
	At bool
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

	// Asked is the gateway's, never an adapter's: an agent asked this person
	// in this thread, and this is their answer, so it asks that agent's bot
	// though it names nobody (Receiver.wasAsked).
	Asked bool

	// Answer is a person answering a request with the platform's own control
	// (a button, a keyboard, a poll) rather than typing. Text is then what
	// they pressed, as the conversation should read it. It is only an
	// input: the gateway decides whether it may answer anything.
	Answer *Answer

	// Choice is a person choosing on a surface a run showed, with the
	// platform's own control. The gateway turns it into the words of what
	// was chosen and stores it as their message; Text is ignored.
	Choice *Choice
}

// Choice names a surface by its reply's id, as Outbound.ID gave it, and the
// options chosen by position, counted from 0: every platform's control can
// carry a number, where an option's value may be too long for one. A poll's
// vote carries no position, only the SHA-256 of each option chosen, which
// the gateway matches against the options ChoicePollOptions draws: Hashes
// in place of Options.
type Choice struct {
	Surface string
	Options []int
	Hashes  [][]byte
	// Handle is what the platform needs to answer the tap where it was made,
	// as for an Answer.
	Handle json.RawMessage
}

// maxSurfaceRef bounds a Choice's surface: a reply id is a run's id and a
// sequence.
const maxSurfaceRef = 64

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
	// Message is the tapped message as the platform posted it, in the form
	// OutboundRequest.Posted reads (Slack's "<channel>:<ts>"), so the prompt
	// it showed is found exactly; empty where the platform says nothing of
	// it, and the answer is then redrawn from nothing stored.
	Message string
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

	if c := in.Choice; c != nil {
		switch {
		case in.Answer != nil:
			return errors.New("both an Answer and a Choice; a tap is one or the other")
		case c.Surface == "" || len(c.Surface) > maxSurfaceRef:
			return fmt.Errorf("a Choice names its surface in 1 to %d bytes", maxSurfaceRef)
		case len(c.Options) > 0 && len(c.Hashes) > 0:
			return errors.New("a Choice names its options by position or by hash, not both")
		case len(c.Options) == 0 && len(c.Hashes) == 0:
			return errors.New("a Choice names no option")
		case len(c.Options) > surface.MaxOptions || len(c.Hashes) > surface.MaxOptions:
			return fmt.Errorf("a Choice names %d options at most", surface.MaxOptions)
		}
		for _, h := range c.Hashes {
			if len(h) != sha256.Size {
				return fmt.Errorf("a Choice's hash is %d bytes, not a SHA-256's %d", len(h), sha256.Size)
			}
		}
	}

	for i, m := range in.Mentions {
		switch {
		case m.SenderRef == "":
			return fmt.Errorf("mention %d has no SenderRef", i)
		case utf8.RuneCountInString(m.SenderRef) > SenderRefMax:
			return fmt.Errorf("mention %d has a SenderRef of %d characters, over the %d allowed",
				i, utf8.RuneCountInString(m.SenderRef), SenderRefMax)
		}
	}
	return nil
}
