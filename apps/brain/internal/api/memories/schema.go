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
	Text      string     `json:"text"`
	Always    bool       `json:"always"`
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

// addRequest is a memory to keep. The owner is named by its scope: an agent's
// by agent_id, a conversation's by session_id; the team's by neither.
type addRequest struct {
	Scope      string     `json:"scope"`
	AgentID    *uuid.UUID `json:"agent_id"`
	SessionID  *uuid.UUID `json:"session_id"`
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

// forgotten is how many of a person's memories were deleted.
type forgotten struct {
	Deleted int64 `json:"deleted"`
}
