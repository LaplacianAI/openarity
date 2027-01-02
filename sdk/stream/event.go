// Package stream is one conversation as a stream of events: what people said,
// and what each run did in answer, in the order it happened. Every event has a
// sequence number, so a client that loses its connection asks for what came
// after the last one it saw and misses nothing.
//
// The event names follow AG-UI's (https://docs.ag-ui.com/concepts/events), so
// a client that speaks AG-UI needs a rename rather than a rewrite. Text and
// tool calls arrive as chunks, AG-UI's stateless form: a client that joins
// mid-answer needs no start event it never saw, and a run's finished event
// carries its whole answer.
//
// The package knows nothing about where events are kept. A Log is anything
// that can say what came after a sequence number; Memory is one, and a server
// with a database writes its own.
package stream

import (
	"encoding/json"
	"strconv"
	"time"
)

// Kind names an event on the wire: an SSE frame's event field.
type Kind string

const (
	KindMessage          Kind = "message"
	KindMessageConsumed  Kind = "message_consumed"
	KindRunStarted       Kind = "run_started"
	KindStepStarted      Kind = "step_started"
	KindTextMessageChunk Kind = "text_message_chunk"
	KindReasoningChunk   Kind = "reasoning_message_chunk"
	KindToolCallChunk    Kind = "tool_call_chunk"
	KindToolCallResult   Kind = "tool_call_result"
	KindUsage            Kind = "usage"
	KindCompacted        Kind = "compacted"
	KindRunFinished      Kind = "run_finished"
	KindApprovalRequest  Kind = "approval_requested"
	KindApprovalDecided  Kind = "approval_decided"
	KindRunWaiting       Kind = "run_waiting"
	KindFileSent         Kind = "file_sent"
	KindSaid             Kind = "said"
	KindAsked            Kind = "asked"
	KindAnswered         Kind = "answered"
	KindUI               Kind = "ui"
	KindApp              Kind = "app"
	KindAppCalled        Kind = "app_called"
	KindCustom           Kind = "custom"
)

// Kinds is every kind this version knows, in the order they are documented.
func Kinds() []Kind {
	return []Kind{
		KindMessage, KindMessageConsumed, KindRunStarted, KindStepStarted,
		KindTextMessageChunk, KindReasoningChunk, KindToolCallChunk, KindToolCallResult,
		KindUsage, KindCompacted, KindRunFinished,
		KindApprovalRequest, KindApprovalDecided, KindRunWaiting, KindFileSent, KindSaid, KindAsked, KindAnswered, KindUI,
		KindApp, KindAppCalled, KindCustom,
	}
}

// Event is one thing that happened in a conversation.
type Event interface{ Kind() Kind }

// Message is something a person said. A message that asks for an answer is
// pending until a run takes it, which a MessageConsumed says.
type Message struct {
	ID     string `json:"id"`
	UserID string `json:"user_id,omitempty"`
	Parts  []Part `json:"parts"`
	State  State  `json:"state,omitempty"`
	// Choice, on a message that answered a surface by choosing in it, is
	// which surface and what was chosen; its text says the same in words.
	Choice *Choice `json:"choice,omitempty"`
}

// Choice is a surface answered by choosing: the surface by the ref its UI
// event carries, and the values of the options chosen, in their order.
type Choice struct {
	Surface string   `json:"surface"`
	Values  []string `json:"values"`
}

// State is where a message that asked for an answer stands.
type State string

// StatePending is a message no run has taken yet. A message that asks
// nothing, one said in a group without addressing the agent, has no state.
const StatePending State = "pending"

// Part is one piece of what a message carries: some text, or a file sent
// with it.
type Part struct {
	Type PartType `json:"type"`
	Text string   `json:"text,omitempty"`
	File *File    `json:"file,omitempty"`
}

// PartType says what a Part holds. A part of a type this version does not
// know is kept, with its type and nothing else.
type PartType string

const (
	PartText PartType = "text"
	PartFile PartType = "file"
)

// File is a file sent with a message, named rather than carried: a reader
// fetches its bytes from the server by its id.
type File struct {
	ID        string `json:"id"`
	Filename  string `json:"filename"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
}

// MessageConsumed is a run taking messages: the one it started from, or ones
// sent to it while it worked.
type MessageConsumed struct {
	MessageIDs []string `json:"message_ids"`
}

// RunStarted is a run beginning. A run another run handed work to names it as
// its parent.
type RunStarted struct {
	ParentRunID string `json:"parent_run_id,omitempty"`
	Agent       string `json:"agent"`
}

// StepStarted is a run making its next model call.
type StepStarted struct {
	Step int `json:"step"`
}

// TextMessageChunk is a piece of what a run is saying, in order. Pieces with
// the same MessageID are one message, a model call's text; the last of a run's
// is its answer, which RunFinished also carries whole.
type TextMessageChunk struct {
	MessageID string `json:"message_id,omitempty"`
	Delta     string `json:"delta"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ReasoningChunk is a piece of what a run is thinking rather than saying: the
// model's own reasoning, or a pattern's working such as a plan or a critique.
// Pieces with the same MessageID are one reasoning message.
type ReasoningChunk struct {
	MessageID string `json:"message_id,omitempty"`
	Delta     string `json:"delta"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Which part of a model call a message holds, in a MessageID.
const (
	PartOfText      = "text"
	PartOfReasoning = "reasoning"
)

// MessageID names the message one model call of a run says or thinks:
// unique across a session, and the same whoever writes it.
func MessageID(runID string, step int, part string) string {
	return runID + ":" + strconv.Itoa(step) + ":" + part
}

// ToolCallChunk is a run calling a tool, with all of its arguments.
type ToolCallChunk struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Truncated  bool   `json:"truncated,omitempty"`
}

// ToolCallResult is what a tool call returned, or why it failed.
type ToolCallResult struct {
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Content    string `json:"content"`
	Error      string `json:"error,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	DurationMS int64  `json:"duration_ms"`
}

// Usage is what one model call spent.
type Usage struct {
	Model             string `json:"model"`
	InputTokens       int    `json:"input_tokens"`
	OutputTokens      int    `json:"output_tokens"`
	CachedInputTokens int    `json:"cached_input_tokens"`
}

// Compacted is a run shrinking its context to carry on.
type Compacted struct {
	Reason  string `json:"reason"`
	Cleared int    `json:"cleared"`
	Folded  int    `json:"folded"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Summary string `json:"summary,omitempty"`
	Error   string `json:"error,omitempty"`
}

// RunFinished is a run ending, with its whole answer when it has one.
type RunFinished struct {
	Status Status `json:"status"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Status is how a run ended.
type Status string

const (
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusCancelled Status = "cancelled"
)

// ApprovalRequested is a run asking a person before it makes a call. The
// call is not made; the run says why in its own words and waits. Code is
// what a person can type back into a chat to name this request, and the
// request expires, unanswered, at ExpiresAt.
type ApprovalRequested struct {
	ApprovalID string    `json:"approval_id"`
	ToolCallID string    `json:"tool_call_id"`
	Tool       string    `json:"tool"`
	Class      string    `json:"class"`
	Summary    string    `json:"summary"`
	Code       string    `json:"code"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// ApprovalDecided is a request answered: approved or denied by a person,
// expired with nobody answering, or cancelled, with the run that asked or
// because the person wrote again instead (Superseded).
type ApprovalDecided struct {
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
	By         string `json:"by,omitempty"`
	Via        string `json:"via,omitempty"`
	Scope      string `json:"scope,omitempty"`
	Superseded bool   `json:"superseded,omitempty"`
}

// RunWaiting is a run that stopped rather than finishing, for what Reason
// names: approval, a person's answer to a request; question, a person's
// answer to what it asked; sandbox, room in the team's sandbox; or delegates,
// its delegates in the background, which report back. It holds nothing, and
// carries on when that comes. Said is what it said about it, in its own words.
type RunWaiting struct {
	Reason string `json:"reason"`
	Said   string `json:"said,omitempty"`
}

// FileSent is a run handing a person a file of the conversation, by the call
// that sent it. Like a message's file, it is named rather than carried.
type FileSent struct {
	ToolCallID string `json:"tool_call_id"`
	File       File   `json:"file"`
	Caption    string `json:"caption,omitempty"`
}

// Said is a run telling its person something while it works, by the call
// that said it: progress, or an answer to what they wrote meanwhile. Agent is
// the run's agent, which for a delegate is not the one answering. A run busy
// in a long call that answers beside it has no call to name: its
// ToolCallID is "aside:" and the number of the last message it answers.
type Said struct {
	ToolCallID string `json:"tool_call_id"`
	Agent      string `json:"agent"`
	Text       string `json:"text"`
}

// Asked is a run asking its person something it cannot go on without, by
// the call that asked (ask): the run waits for their answer, which their
// next message in the conversation is. Agent is the run's agent, which for a
// delegate is not the one answering.
type Asked struct {
	ToolCallID string `json:"tool_call_id"`
	QuestionID string `json:"question_id"`
	Agent      string `json:"agent"`
	Question   string `json:"question"`
}

// Answered is how a question ended: answered, by the person's message the
// conversation already holds; expired, nobody answering in time; or
// cancelled, by a "stop" or the run ending first.
type Answered struct {
	QuestionID string `json:"question_id"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	Status     string `json:"status"`
}

// UI is a run showing its person something to read or answer beyond words,
// by the call that showed it (show): Spec is one A2UI message, a
// createSurface with its components and data model, for a client to draw as
// it can. A channel's person is sent it as text as well; a client that draws
// none may show nothing.
// Agent is the run's agent, which for a delegate is not the one answering.
// Spec is kept as it came, so a client reads what a newer brain wrote.
type UI struct {
	ToolCallID string          `json:"tool_call_id"`
	Agent      string          `json:"agent"`
	Spec       json.RawMessage `json:"spec"`
	// Surface is the ref a client names this surface by to answer it, and a
	// Message's Choice names it by; absent where the server takes no answer.
	Surface string `json:"surface,omitempty"`
}

// App is a run's call to a tool with a screen of its own (an MCP App): the
// page its server names, read after the call and kept by its SHA-256 (Page,
// hex), with the content security policy it declared, for a client to frame;
// and the call's input and the server's answer as it sent it, which the page
// is handed. App is the ref a client names it by, to fetch the page and to
// call the server's tools from it. Server and Tool are the server's names.
// CSP is what the server's page asks to reach, as it asked: a request, not a
// grant, which a client allows only as far as its own rules do. It is an
// object or absent: a writer must leave out one the server sent as anything
// else, and must leave out whichever of Input, CSP and Result would take the
// frame to MaxFrame, measured encoded, where Frame refuses it
// (ErrFrameTooLong).
type App struct {
	ToolCallID string          `json:"tool_call_id"`
	Agent      string          `json:"agent"`
	App        string          `json:"app"`
	Server     string          `json:"server"`
	Tool       string          `json:"tool"`
	Page       string          `json:"page"`
	CSP        json.RawMessage `json:"csp,omitempty"`
	Input      json.RawMessage `json:"input,omitempty"`
	Result     json.RawMessage `json:"result,omitempty"`
}

// AppCalled is a tool an app called on its server, for the conversation's
// person (By, a user id), and how it went. The call is the person's, not a
// run's, so it may come after the run has ended, and its envelope may name
// no run.
type AppCalled struct {
	App    string    `json:"app"`
	Tool   string    `json:"tool"`
	By     string    `json:"by"`
	Status AppStatus `json:"status"`
}

// AppStatus is how an app's call went.
type AppStatus string

const (
	// AppDone is a call the server answered, its tool's own error included.
	AppDone AppStatus = "done"
	// AppFailed is a call the server did not answer.
	AppFailed AppStatus = "failed"
)

// Custom is an event the catalog has no kind for: a server's own, named.
type Custom struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value,omitempty"`
}

// Unknown is an event of a kind this version does not know, kept as it came
// so a client built against an older catalog reads a newer stream. Data is
// the frame's whole data object, and is written back unchanged.
type Unknown struct {
	Of   Kind
	Data json.RawMessage
}

func (Message) Kind() Kind           { return KindMessage }
func (MessageConsumed) Kind() Kind   { return KindMessageConsumed }
func (RunStarted) Kind() Kind        { return KindRunStarted }
func (StepStarted) Kind() Kind       { return KindStepStarted }
func (TextMessageChunk) Kind() Kind  { return KindTextMessageChunk }
func (ReasoningChunk) Kind() Kind    { return KindReasoningChunk }
func (ToolCallChunk) Kind() Kind     { return KindToolCallChunk }
func (ToolCallResult) Kind() Kind    { return KindToolCallResult }
func (Usage) Kind() Kind             { return KindUsage }
func (Compacted) Kind() Kind         { return KindCompacted }
func (RunFinished) Kind() Kind       { return KindRunFinished }
func (ApprovalRequested) Kind() Kind { return KindApprovalRequest }
func (ApprovalDecided) Kind() Kind   { return KindApprovalDecided }
func (RunWaiting) Kind() Kind        { return KindRunWaiting }
func (FileSent) Kind() Kind          { return KindFileSent }
func (Said) Kind() Kind              { return KindSaid }
func (Asked) Kind() Kind             { return KindAsked }
func (Answered) Kind() Kind          { return KindAnswered }
func (UI) Kind() Kind                { return KindUI }
func (App) Kind() Kind               { return KindApp }
func (AppCalled) Kind() Kind         { return KindAppCalled }
func (Custom) Kind() Kind            { return KindCustom }
func (u Unknown) Kind() Kind         { return u.Of }
