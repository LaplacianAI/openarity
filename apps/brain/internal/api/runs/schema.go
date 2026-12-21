package runs

import (
	"time"

	"github.com/google/uuid"
)

type startRequest struct {
	Agent     string     `json:"agent"`
	Input     string     `json:"input"`
	SessionID *uuid.UUID `json:"session_id"`
	// Builder starts the team's builder, which reads the team and proposes
	// blueprints rather than answering for it.
	Builder bool `json:"builder"`
}

type run struct {
	ID        uuid.UUID `json:"id"`
	SessionID uuid.UUID `json:"session_id"`
	Agent     string    `json:"agent"`
	Status    string    `json:"status"`
	Input     string    `json:"input"`
	Output    *string   `json:"output"`
	Error     *string   `json:"error"`

	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	// Spent is what the tokens count against TokenBudget: a cached input
	// token as a tenth of one, as providers bill it.
	Spent       int64 `json:"spent"`
	TokenBudget int64 `json:"token_budget"`

	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`

	ParentRunID *uuid.UUID `json:"parent_run_id"`
	Depth       int32      `json:"depth"`
	// Background is a delegate its parent did not wait for: it answered the
	// call at once and reads the report as a message later.
	Background bool `json:"background"`
	// WaitingFor is what a waiting run waits for: approval, question,
	// sandbox or delegates; null for a run not waiting.
	WaitingFor *string `json:"waiting_for"`
	Hub        bool    `json:"hub"`
	Builder    bool    `json:"builder"`
	// MessageID is the message the run was started to answer, whose files a
	// client lists beside it; null for a run started any other way.
	MessageID *uuid.UUID `json:"message_id"`
	Delegates []string   `json:"delegates"`
	// Reply is what became of the run's answer to its channel; null for a run
	// that answers none.
	Reply *reply `json:"reply"`
	// Outcome is how the run was judged, and MyFeedback the caller's word on
	// it; given on a single run's read only, and absent until there is one.
	Outcome    *outcomeView  `json:"outcome,omitempty"`
	MyFeedback *feedbackView `json:"my_feedback,omitempty"`
	// Chain is the chain of hand-overs the run is in, and HandedOverBy the
	// run that handed it over; given on a single run's read, null when it
	// is in none.
	Chain        *chainView    `json:"chain,omitempty"`
	HandedOverBy *handedOverBy `json:"handed_over_by,omitempty"`
	// Trigger is the schedule or watcher that started the run; absent for
	// one a person or an agent started.
	Trigger *runTrigger `json:"trigger,omitempty"`
}

// runTrigger is what started a run: a schedule or a watcher, by name.
type runTrigger struct {
	Kind string    `json:"kind"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// chainView is a chain as a run in it reads it: its id, the run's place in
// it (0 the run it began with), its limit, the agents it went through in
// order, what it has spent of its budget, and when it was stopped.
type chainView struct {
	ID           uuid.UUID  `json:"id"`
	Hop          int32      `json:"hop"`
	MaxHandovers int32      `json:"max_handovers"`
	Path         []string   `json:"path"`
	Spent        int64      `json:"spent"`
	Budget       int64      `json:"budget"`
	StoppedAt    *time.Time `json:"stopped_at"`
}

// handedOverBy is the run whose reply handed this one over, and its agent.
type handedOverBy struct {
	RunID *uuid.UUID `json:"run_id"`
	Agent string     `json:"agent"`
}

// chainStopped is a stop's answer: the chain, the runs it asked to stop
// and the hand-overs it called off.
type chainStopped struct {
	Chain uuid.UUID `json:"chain"`
	// Ended is the runs asked to stop: one at work stops at its next
	// heartbeat. CalledOff is the hand-overs on their way it refused.
	Ended     []uuid.UUID `json:"ended"`
	CalledOff int64       `json:"called_off"`
	// PartWay is a stop that could not ask one of its runs: sent again, it
	// asks the rest.
	PartWay bool `json:"part_way"`
	// Untold is a stop whose chat line could not be written: the chain is
	// stopped, and the chat was not told.
	Untold bool `json:"untold"`
}

type reply struct {
	Kind      string     `json:"kind"`
	Status    string     `json:"status"`
	Attempts  int32      `json:"attempts"`
	LastError *string    `json:"last_error"`
	SentAt    *time.Time `json:"sent_at"`
	// NextAttemptAt is when a pending reply is tried next; null once it is
	// sent or given up.
	NextAttemptAt *time.Time `json:"next_attempt_at"`
}

type runCursor struct {
	CreatedAt time.Time `json:"c"`
	ID        uuid.UUID `json:"i"`
}
