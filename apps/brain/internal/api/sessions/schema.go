package sessions

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

type session struct {
	ID          uuid.UUID  `json:"id"`
	ChannelID   *uuid.UUID `json:"channel_id"`
	ProviderRef string     `json:"provider_ref"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	// UserID is who a direct session is with; absent for anything else.
	UserID *uuid.UUID `json:"user_id,omitempty"`
	// Builder is a conversation the team's builder answers, not its hub.
	Builder bool `json:"builder"`
	// ScheduleID and WatcherID name the schedule or watcher whose own
	// conversation this is; absent on any other.
	ScheduleID *uuid.UUID `json:"schedule_id,omitempty"`
	WatcherID  *uuid.UUID `json:"watcher_id,omitempty"`

	StartedAt     time.Time `json:"started_at"`
	LastMessageAt time.Time `json:"last_message_at"`

	// FirstAsked is the input of the session's oldest root run, cut as a
	// preview is: what names a direct session, which has no reference.
	FirstAsked *string `json:"first_asked"`
}

type listedSession struct {
	session

	ChannelName     *string `json:"channel_name"`
	Participant     *string `json:"participant"`
	LastMessage     *string `json:"last_message"`
	LatestRunStatus *string `json:"latest_run_status"`
}

type message struct {
	ID         uuid.UUID `json:"id"`
	ExternalID string    `json:"external_id"`
	UserID     uuid.UUID `json:"user_id"`
	Text       string    `json:"text"`

	SentAt     *time.Time `json:"sent_at"`
	ReceivedAt time.Time  `json:"received_at"`
}

type attachment struct {
	ID        uuid.UUID `json:"id"`
	MessageID uuid.UUID `json:"message_id"`
	Filename  string    `json:"filename"`
	MediaType string    `json:"media_type"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type sessionCursor struct {
	LastMessageAt time.Time `json:"l"`
	ID            uuid.UUID `json:"i"`
}

type messageCursor struct {
	ReceivedAt time.Time `json:"r"`
	ID         uuid.UUID `json:"i"`
}

type attachmentCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}

// sayRequest is what a person types on the dashboard, with the key a retry of
// the same send carries.
type sayRequest struct {
	Text string `json:"text"`
	Key  string `json:"key"`
	// Builder starts the conversation as the builder's. Only a start may say
	// it: who answers a conversation is decided when it begins.
	Builder bool `json:"builder"`
	// AgentID starts the conversation as this agent's, an agent of the team.
	// A start names one or Builder, never both; a message in a conversation
	// already begun names neither.
	AgentID *uuid.UUID `json:"agent_id"`
	// Choice answers a surface a run showed in this conversation by choosing
	// in it, as a tap on a channel does; the brain words it, so Text is empty.
	Choice *sayChoice `json:"choice"`
	// files arrive in a multipart body only, stored as they are read.
	files []gateway.Stored
}

// sayChoice is a surface by the ref its ui event carries, and the options
// chosen by position, counted from 0.
type sayChoice struct {
	Surface string `json:"surface"`
	Options []int  `json:"options"`
}

// said is what became of it: the conversation, the message, and the run that
// answers it, which is the one already working when Steered.
type said struct {
	SessionID  uuid.UUID  `json:"session_id"`
	MessageID  uuid.UUID  `json:"message_id"`
	RunID      *uuid.UUID `json:"run_id,omitempty"`
	Steered    bool       `json:"steered,omitempty"`
	Unanswered string     `json:"unanswered,omitempty"`
}

// appPageBody is an app's page and what it asked to reach.
type appPageBody struct {
	// Page is the page's SHA-256, as the app event names it.
	Page string `json:"page"`
	HTML string `json:"html"`
	// CSP is the page's _meta.ui.csp as it asked when its event was
	// written, a request: absent when it asked for nothing.
	CSP json.RawMessage `json:"csp,omitempty"`
}

// appCallRequest is a call an app's page asks for. The dashboard builds it,
// never the page: a page's message names the tool and its arguments, and
// Consent is the answer to the dashboard's own question, which a page's
// message never carries.
type appCallRequest struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	// Consent is the person's yes: once, or for the rest of the
	// conversation. Absent until they have said it.
	Consent string `json:"consent,omitempty"`
}

const maxAppToolName = 128

// invalid is what is wrong with the request, or "".
func (r appCallRequest) invalid() string {
	switch {
	case r.Name == "":
		return "name is required: the tool, as its server names it"
	case len(r.Name) > maxAppToolName:
		return "name is a tool's name, at most 128 bytes"
	case r.Consent != "" && r.Consent != ConsentOnce && r.Consent != ConsentConversation:
		return "consent is once or conversation"
	}
	if len(r.Arguments) > 0 && string(r.Arguments) != "null" {
		var v map[string]json.RawMessage
		if json.Unmarshal(r.Arguments, &v) != nil {
			return "arguments is a JSON object"
		}
	}
	return ""
}
