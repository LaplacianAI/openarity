package memories

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// view is one memory as the API shows it. A person's own memory carries no
// owner: only they ever read it.
type view struct {
	ID        uuid.UUID  `json:"id"`
	Scope     string     `json:"scope"`
	AgentID   *uuid.UUID `json:"agent_id"`
	SessionID *uuid.UUID `json:"session_id"`
	// PersonID is who in a chat it is about, for scope about alone.
	PersonID *uuid.UUID `json:"person_id"`
	// About is that person, and where it was learned, only in the list of
	// what is known of people.
	About  *about `json:"about,omitempty"`
	Text   string `json:"text"`
	Always bool   `json:"always"`
	// ValidUntil is the last day it holds, as YYYY-MM-DD; null for none.
	ValidUntil *string `json:"valid_until"`
	// Ended is a memory past its valid-until: kept, but in no prompt.
	Ended     bool       `json:"ended"`
	Status    string     `json:"status"`
	Replaces  *uuid.UUID `json:"replaces"`
	Source    string     `json:"source"`
	CreatedBy *uuid.UUID `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	ChangedBy *uuid.UUID `json:"changed_by"`
	ChangedAt time.Time  `json:"changed_at"`
	UsedAt    *time.Time `json:"used_at"`
}

// about is who a memory is about and in which chat, and who said it: LearnedBy
// is the agent that asked for it and LearnedIn its conversation, null for one
// written by hand.
type about struct {
	Person string    `json:"person"`
	Bot    bool      `json:"bot"`
	ChatID uuid.UUID `json:"chat_id"`
	// Chat is what the platform calls the chat; null until it is read.
	Chat      *string    `json:"chat"`
	ChannelID uuid.UUID  `json:"channel_id"`
	Channel   string     `json:"channel"`
	Provider  string     `json:"provider"`
	SaidBy    string     `json:"said_by"`
	LearnedBy *string    `json:"learned_by"`
	LearnedIn *uuid.UUID `json:"learned_in"`
}

// addRequest is a memory to keep. The owner is named by its scope: an agent's
// by agent_id, a conversation's by session_id, what is known of someone in a
// chat by person_id; the team's by none.
type addRequest struct {
	Scope      string     `json:"scope"`
	AgentID    *uuid.UUID `json:"agent_id"`
	SessionID  *uuid.UUID `json:"session_id"`
	PersonID   *uuid.UUID `json:"person_id"`
	Text       string     `json:"text"`
	Always     bool       `json:"always"`
	ValidUntil *string    `json:"valid_until"`
}

// mineRequest is a memory a person keeps about themselves.
type mineRequest struct {
	Text       string  `json:"text"`
	Always     bool    `json:"always"`
	ValidUntil *string `json:"valid_until"`
}

// editRequest changes a memory; each field left out keeps what it holds, and
// valid_until sent as null clears it.
type editRequest struct {
	Text       *string       `json:"text"`
	Always     *bool         `json:"always"`
	ValidUntil maybe[string] `json:"valid_until"`
}

// maybe tells a value left out of a request from one sent as null: its
// UnmarshalJSON runs only for a key that is present.
type maybe[T any] struct {
	Set   bool
	Value *T
}

func (m *maybe[T]) UnmarshalJSON(b []byte) error {
	m.Set = true
	return json.Unmarshal(b, &m.Value)
}

// waitingView is a fact found in one of the caller's private chats, which
// waits for their yes.
type waitingView struct {
	ID uuid.UUID `json:"id"`
	// Scope is whose memory it would be: user, team or agent.
	Scope   string     `json:"scope"`
	AgentID *uuid.UUID `json:"agent_id"`
	// Agent is that agent's name, for scope agent alone.
	Agent      *string `json:"agent"`
	Text       string  `json:"text"`
	ValidUntil *string `json:"valid_until"`
	// Replaces is the memory it would take the place of; left out for none.
	Replaces  *replacing `json:"replaces,omitempty"`
	SessionID *uuid.UUID `json:"session_id"`
	// Seen is how often it came up, and LastSaidAt when last.
	Seen       int32     `json:"seen"`
	LastSaidAt time.Time `json:"last_said_at"`
}

type replacing struct {
	ID   uuid.UUID `json:"id"`
	Text string    `json:"text"`
}

// keepRequest is a yes, in the caller's own words when text is sent.
type keepRequest struct {
	Text *string `json:"text"`
}

// The ways a yes ends.
const (
	keptNow    = "remembered"
	keptShared = "shared"
	keptKnown  = "known"
)

// keptView is what became of a fact the caller kept: a memory, a proposal
// waiting for an approver, or one that was there already.
type keptView struct {
	Status     string     `json:"status"`
	MemoryID   *uuid.UUID `json:"memory_id"`
	ProposalID *uuid.UUID `json:"proposal_id"`
}

// learning is whether the caller's private chats can be read for what agents
// should remember, as the team is set and their role is, and whether they let
// them be.
type learning struct {
	Team bool `json:"team"`
	Mine bool `json:"mine"`
}

type learningRequest struct {
	Mine *bool `json:"mine"`
}

// forgotten is how many of a person's memories were deleted.
type forgotten struct {
	Deleted int64 `json:"deleted"`
}
