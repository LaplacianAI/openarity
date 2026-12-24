package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// events follows a session: its messages and the events of every run in it,
// after Last-Event-ID or ?after=, then as they happen. Visible to whoever may
// read the session.
func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	teamID, ok := api.RequireTeam(w, r, h.logger)
	if !ok {
		return
	}
	session, ok := h.visible(w, r, teamID)
	if !ok {
		return
	}
	after, err := stream.Resume(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	log := sessionLog{store: h.store, session: session.ID}
	// A client sees an event too long to send only as a gap, so it is logged
	// here, where its kind and size are known: once, though every client of
	// the conversation, and every reconnect from before it, passes it over
	// (again only after this process's record of them is cleared).
	skip := func(env stream.Envelope, err error) {
		if !h.skips.add(session.ID, env.Seq) {
			return
		}
		h.logger.WarnContext(r.Context(), "An event too long to send was passed over",
			"session_id", session.ID, "seq", env.Seq, "error", err)
	}
	ctx, end := api.UntilShutdown(r.Context())
	defer end()
	if err := (stream.Follower{Log: log, OnSkip: skip}).Follow(w, r.WithContext(ctx), after); err != nil {
		h.logger.ErrorContext(r.Context(), "Following a session", "session_id", session.ID, "error", err)
	}
}

type sessionLog struct {
	store   EventReader
	session uuid.UUID
}

func (l sessionLog) Since(ctx context.Context, after int64, limit int) ([]stream.Envelope, error) {
	rows, err := l.store.ListSessionEvents(ctx, db.ListSessionEventsParams{
		SessionID: l.session, After: after, PageSize: int32(limit), //nolint:gosec // the follower's page, 100
	})
	if err != nil {
		return nil, err
	}
	out := make([]stream.Envelope, 0, len(rows))
	for _, row := range rows {
		env, err := envelopeOf(row)
		if err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, nil
}

// errNoSeq is a row the query returned unnumbered, which its filter excludes.
var errNoSeq = errors.New("a session event with no sequence number")

// envelopeOf is one stored row as the stream's event. A run event of a kind
// the catalog has no event for is a custom one, named by its kind, carrying
// what was recorded.
func envelopeOf(row db.ListSessionEventsRow) (stream.Envelope, error) {
	if row.Seq == nil {
		return stream.Envelope{}, errNoSeq
	}
	env := stream.Envelope{Seq: *row.Seq, At: row.At}
	if row.RunID != nil {
		env.RunID = row.RunID.String()
	}
	e, err := eventOf(row)
	if err != nil {
		return stream.Envelope{}, fmt.Errorf("session event %d, a %s: %w", *row.Seq, row.Kind, err)
	}
	env.Event = e
	return env, nil
}

func eventOf(row db.ListSessionEventsRow) (stream.Event, error) {
	switch row.Kind {
	case "message":
		var p struct {
			ID     string        `json:"id"`
			UserID string        `json:"user_id"`
			Text   string        `json:"text"`
			Asks   bool          `json:"asks"`
			Files  []stream.File `json:"files"`
			// A tap on a surface, as the gateway stored it.
			Choice *stream.Choice `json:"choice"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		m := stream.Message{ID: p.ID, UserID: p.UserID, Choice: p.Choice}
		// A message of files alone says nothing in text.
		if p.Text != "" || len(p.Files) == 0 {
			m.Parts = append(m.Parts, stream.Part{Type: stream.PartText, Text: p.Text})
		}
		for _, f := range p.Files {
			m.Parts = append(m.Parts, stream.Part{Type: stream.PartFile, File: &f})
		}
		if p.Asks {
			m.State = stream.StatePending
		}
		return m, nil
	case "started":
		e := stream.RunStarted{}
		if row.Agent != nil {
			e.Agent = *row.Agent
		}
		if row.ParentRunID != nil {
			e.ParentRunID = row.ParentRunID.String()
		}
		return e, nil
	case "step":
		return decode[stream.StepStarted](row.Payload)
	case "text", "reasoning":
		var p struct {
			Text      string `json:"text"`
			Truncated bool   `json:"truncated"`
			Step      int    `json:"step"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		if row.Kind == "reasoning" {
			return stream.ReasoningChunk{MessageID: messageID(row, p.Step, stream.PartOfReasoning), Delta: p.Text, Truncated: p.Truncated}, nil
		}
		return stream.TextMessageChunk{MessageID: messageID(row, p.Step, stream.PartOfText), Delta: p.Text, Truncated: p.Truncated}, nil
	case "tool_call":
		var p struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
			Truncated bool   `json:"truncated"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		return stream.ToolCallChunk{ToolCallID: p.ID, Name: p.Name, Arguments: p.Arguments, Truncated: p.Truncated}, nil
	case "tool_result":
		var p struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			Output     string `json:"output"`
			Error      string `json:"error"`
			Truncated  bool   `json:"truncated"`
			DurationMS int64  `json:"duration_ms"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		return stream.ToolCallResult{
			ToolCallID: p.ID, Name: p.Name, Content: p.Output, Error: p.Error,
			Truncated: p.Truncated, DurationMS: p.DurationMS,
		}, nil
	case "usage":
		return decode[stream.Usage](row.Payload)
	case "compacted":
		return decode[stream.Compacted](row.Payload)
	case "finished":
		e, err := decode[stream.RunFinished](row.Payload)
		if err != nil {
			return nil, err
		}
		if row.Output != nil {
			e.Output = *row.Output
		}
		return e, nil
	case "consumed":
		return decode[stream.MessageConsumed](row.Payload)
	case "approval_requested":
		var p struct {
			stream.ApprovalRequested
			CallID string `json:"call_id"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		p.ToolCallID = p.CallID
		return p.ApprovalRequested, nil
	case "approval_decided":
		var p struct {
			stream.ApprovalDecided
			By    *string `json:"by"`
			Via   *string `json:"via"`
			Scope *string `json:"scope"`
		}
		if err := json.Unmarshal(row.Payload, &p); err != nil {
			return nil, err
		}
		p.ApprovalDecided.By, p.ApprovalDecided.Via, p.ApprovalDecided.Scope = orEmpty(p.By), orEmpty(p.Via), orEmpty(p.Scope)
		return p.ApprovalDecided, nil
	case "waiting":
		return decode[stream.RunWaiting](row.Payload)
	case "file_sent":
		return decode[stream.FileSent](row.Payload)
	case "said":
		return decode[stream.Said](row.Payload)
	case "asked":
		return decode[stream.Asked](row.Payload)
	case "answered":
		return decode[stream.Answered](row.Payload)
	case "app":
		e, err := decode[stream.App](row.Payload)
		if err != nil {
			return nil, err
		}
		// Named as a surface is, <run id>:<seq>: the ref an app's page and
		// calls are asked for by. A run's event always has one; one without
		// could be neither framed nor called, so it is told as a kind the
		// client does not draw, and nothing it carried is sent.
		if row.RunID == nil || row.RunSeq == nil {
			return stream.Custom{Name: row.Kind}, nil
		}
		e.App = AppRef(*row.RunID, *row.RunSeq)
		return e, nil
	case "app_called":
		return decode[stream.AppCalled](row.Payload)
	case "ui":
		e, err := decode[stream.UI](row.Payload)
		if err != nil {
			return nil, err
		}
		// Named as a channel's reply to it is, <run id>:<seq>, which is how
		// a tap on it names it back.
		if row.RunID != nil && row.RunSeq != nil {
			e.Surface = fmt.Sprintf("%s:%d", row.RunID, *row.RunSeq)
		}
		return e, nil
	}
	return stream.Custom{Name: row.Kind, Value: row.Payload}, nil
}

func orEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// messageID names the model call a piece of writing came from. A row recorded
// before writing kept its step has none, and a reader groups it by the
// step_started before it instead.
func messageID(row db.ListSessionEventsRow, step int, part string) string {
	if step == 0 || row.RunID == nil {
		return ""
	}
	return stream.MessageID(row.RunID.String(), step, part)
}

// decode reads a payload the runtime wrote with the same field names as the
// event it becomes.
func decode[T stream.Event](payload []byte) (T, error) {
	var e T
	err := json.Unmarshal(payload, &e)
	return e, err
}

// loggedSkips is the events this process has logged as too long to send, so
// each is logged once, whichever client passes it over. It forgets them all
// at maxLoggedSkips, so an event logged before then may be logged again. The
// zero value is ready to use.
type loggedSkips struct {
	mu   sync.Mutex
	seen map[skippedEvent]struct{}
}

type skippedEvent struct {
	session uuid.UUID
	seq     int64
}

const maxLoggedSkips = 1024

// add records the event and reports whether it was not recorded already.
func (l *loggedSkips) add(session uuid.UUID, seq int64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := skippedEvent{session, seq}
	if _, ok := l.seen[key]; ok {
		return false
	}
	if l.seen == nil || len(l.seen) >= maxLoggedSkips {
		l.seen = make(map[skippedEvent]struct{})
	}
	l.seen[key] = struct{}{}
	return true
}

// EventReader is what reading a conversation's stream needs of the store.
type EventReader interface {
	ListSessionEvents(ctx context.Context, arg db.ListSessionEventsParams) ([]db.ListSessionEventsRow, error)
}

// LogOf is a conversation as the stream of it is read, for a caller that has
// checked who may read it: the team's app, whose devices follow their
// person's own chat outside the guarded API (internal/api/device).
func LogOf(s EventReader, session uuid.UUID) stream.Log {
	return sessionLog{store: s, session: session}
}
