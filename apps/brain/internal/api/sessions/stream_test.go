package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/api"
	"github.com/LaplacianAI/openarity/apps/brain/internal/auth"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

func seq(n int64) *int64 { return &n }

func eventRow(n int64, kind string, run *uuid.UUID, payload string) db.ListSessionEventsRow {
	return db.ListSessionEventsRow{Seq: seq(n), At: time.Unix(1763000000+n, 0).UTC(), Kind: kind, RunID: run, Payload: []byte(payload)}
}

// Each kind the runtime records becomes the stream's event of that meaning,
// with the field names the runtime writes.
func TestEveryRecordedKindBecomesItsEvent(t *testing.T) {
	run, parent, msg, user := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	agent, output := "billing", "The migration timed out."
	cases := []struct {
		row  db.ListSessionEventsRow
		want stream.Event
	}{
		{
			eventRow(1, "message", nil, `{"id":"`+msg.String()+`","user_id":"`+user.String()+`","text":"why?","asks":true}`),
			stream.Message{ID: msg.String(), UserID: user.String(), Parts: []stream.Part{{Type: stream.PartText, Text: "why?"}}, State: stream.StatePending},
		},
		{
			eventRow(2, "message", nil, `{"id":"`+msg.String()+`","user_id":"`+user.String()+`","text":"aside","asks":false}`),
			stream.Message{ID: msg.String(), UserID: user.String(), Parts: []stream.Part{{Type: stream.PartText, Text: "aside"}}},
		},
		// Its files follow its text, in the order they were sent.
		{
			eventRow(6, "message", nil, `{"id":"`+msg.String()+`","text":"look","asks":true,"files":[`+
				`{"id":"a1","filename":"screen.png","media_type":"image/png","size":307200},`+
				`{"id":"a2","filename":"crash.log","media_type":"text/plain","size":40}]}`),
			stream.Message{ID: msg.String(), State: stream.StatePending, Parts: []stream.Part{
				{Type: stream.PartText, Text: "look"},
				{Type: stream.PartFile, File: &stream.File{ID: "a1", Filename: "screen.png", MediaType: "image/png", Size: 307200}},
				{Type: stream.PartFile, File: &stream.File{ID: "a2", Filename: "crash.log", MediaType: "text/plain", Size: 40}},
			}},
		},
		// A message of files alone has no empty text part.
		{
			eventRow(7, "message", nil, `{"id":"`+msg.String()+`","text":"","asks":true,"files":[`+
				`{"id":"a1","filename":"screen.png","media_type":"image/png","size":10}]}`),
			stream.Message{ID: msg.String(), State: stream.StatePending, Parts: []stream.Part{
				{Type: stream.PartFile, File: &stream.File{ID: "a1", Filename: "screen.png", MediaType: "image/png", Size: 10}},
			}},
		},
		{func() db.ListSessionEventsRow {
			r := eventRow(3, "started", &run, `{"agent":"x"}`)
			r.Agent, r.ParentRunID = &agent, &parent
			return r
		}(), stream.RunStarted{Agent: agent, ParentRunID: parent.String()}},
		{eventRow(4, "step", &run, `{"step":2}`), stream.StepStarted{Step: 2}},
		// A row recorded before writing kept its step names no message.
		{eventRow(5, "text", &run, `{"text":"The ","truncated":true}`), stream.TextMessageChunk{Delta: "The ", Truncated: true}},
		{
			eventRow(15, "text", &run, `{"text":"It timed out.","step":2}`),
			stream.TextMessageChunk{MessageID: run.String() + ":2:text", Delta: "It timed out."},
		},
		{
			eventRow(16, "reasoning", &run, `{"text":"Logs first.","truncated":true,"step":1}`),
			stream.ReasoningChunk{MessageID: run.String() + ":1:reasoning", Delta: "Logs first.", Truncated: true},
		},
		{
			eventRow(6, "tool_call", &run, `{"id":"c1","name":"search","arguments":"{\"q\":1}","truncated":false}`),
			stream.ToolCallChunk{ToolCallID: "c1", Name: "search", Arguments: `{"q":1}`},
		},
		{
			eventRow(7, "tool_result", &run, `{"id":"c1","name":"search","output":"3 hits","error":"slow","truncated":true,"duration_ms":40}`),
			stream.ToolCallResult{ToolCallID: "c1", Name: "search", Content: "3 hits", Error: "slow", Truncated: true, DurationMS: 40},
		},
		{
			eventRow(8, "usage", &run, `{"model":"m","input_tokens":1,"output_tokens":2,"cached_input_tokens":3,"spent":9}`),
			stream.Usage{Model: "m", InputTokens: 1, OutputTokens: 2, CachedInputTokens: 3},
		},
		{
			eventRow(9, "compacted", &run, `{"reason":"tokens","cleared":1,"folded":2,"before":3,"after":4,"summary":"s"}`),
			stream.Compacted{Reason: "tokens", Cleared: 1, Folded: 2, Before: 3, After: 4, Summary: "s"},
		},
		{func() db.ListSessionEventsRow {
			r := eventRow(10, "finished", &run, `{"status":"succeeded"}`)
			r.Output = &output
			return r
		}(), stream.RunFinished{Status: stream.StatusSucceeded, Output: output}},
		{eventRow(11, "finished", &run, `{"status":"failed","error":"budget"}`), stream.RunFinished{Status: stream.StatusFailed, Error: "budget"}},
		{eventRow(12, "consumed", &run, `{"message_ids":["`+msg.String()+`"]}`), stream.MessageConsumed{MessageIDs: []string{msg.String()}}},
		{eventRow(13, "delegated", &run, `{"agent":"billing"}`), stream.Custom{Name: "delegated", Value: json.RawMessage(`{"agent":"billing"}`)}},
		{eventRow(14, "wrap_up", &run, `{"reason":"budget","left":40}`), stream.Custom{Name: "wrap_up", Value: json.RawMessage(`{"reason":"budget","left":40}`)}},
		// The runtime names the call call_id; the catalog, tool_call_id.
		{
			eventRow(17, "approval_requested", &run, `{"approval_id":"a1","call_id":"c1","tool":"mail__send","class":"write",`+
				`"summary":"to: a","code":"ABCD","expires_at":"2026-11-13T11:00:00Z","run":"`+run.String()+`"}`),
			stream.ApprovalRequested{
				ApprovalID: "a1", ToolCallID: "c1", Tool: "mail__send", Class: "write", Summary: "to: a",
				Code: "ABCD", ExpiresAt: time.Date(2026, 11, 13, 11, 0, 0, 0, time.UTC),
			},
		},
		// A person's answer, and the brain's: by and via are null when nobody answered.
		{
			eventRow(18, "approval_decided", &run, `{"approval_id":"a1","decision":"approved","by":"u1","via":"dashboard","scope":"run"}`),
			stream.ApprovalDecided{ApprovalID: "a1", Decision: "approved", By: "u1", Via: "dashboard", Scope: "run"},
		},
		{
			eventRow(19, "approval_decided", &run, `{"approval_id":"a2","decision":"expired","by":null,"via":"sweep","scope":null}`),
			stream.ApprovalDecided{ApprovalID: "a2", Decision: "expired", Via: "sweep"},
		},
		{
			eventRow(20, "approval_decided", &run, `{"approval_id":"a3","decision":"cancelled","by":"u1","via":"channel","superseded":true}`),
			stream.ApprovalDecided{ApprovalID: "a3", Decision: "cancelled", By: "u1", Via: "channel", Superseded: true},
		},
		{eventRow(21, "waiting", &run, `{"reason":"approval","said":"May I send it?"}`), stream.RunWaiting{Reason: "approval", Said: "May I send it?"}},
		// As the runtime writes it (sendfile.go): the file by the names a
		// message's file has, beside the call that sent it.
		{
			eventRow(22, "file_sent", &run, `{"tool_call_id":"c9","file":{"id":"f1","filename":"report.pdf",`+
				`"media_type":"application/pdf","size":9},"caption":"Q3"}`),
			stream.FileSent{
				ToolCallID: "c9", Caption: "Q3",
				File: stream.File{ID: "f1", Filename: "report.pdf", MediaType: "application/pdf", Size: 9},
			},
		},
		// As the runtime writes it (reply.go).
		{
			eventRow(23, "said", &run, `{"tool_call_id":"c10","agent":"release","text":"v0.4.0 is tagged"}`),
			stream.Said{ToolCallID: "c10", Agent: "release", Text: "v0.4.0 is tagged"},
		},
		// As the runtime writes them: ask.go, and AppendAnsweredEvent.
		{
			eventRow(24, "asked", &run, `{"tool_call_id":"c11","question_id":"q1","agent":"release","question":"Which tag?"}`),
			stream.Asked{ToolCallID: "c11", QuestionID: "q1", Agent: "release", Question: "Which tag?"},
		},
		{
			eventRow(25, "answered", &run, `{"question_id":"q1","tool_call_id":"c11","status":"cancelled"}`),
			stream.Answered{QuestionID: "q1", ToolCallID: "c11", Status: "cancelled"},
		},
		// As the runtime writes it (show.go): the A2UI message kept as it is.
		{
			eventRow(26, "ui", &run, `{"tool_call_id":"c12","agent":"release","spec":{"version":"1.0"}}`),
			stream.UI{ToolCallID: "c12", Agent: "release", Spec: json.RawMessage(`{"version":"1.0"}`)},
		},
		{
			// Named by its run and its own number there, as a tap names it.
			func() db.ListSessionEventsRow {
				r := eventRow(27, "ui", &run, `{"tool_call_id":"c13","agent":"release","spec":{"version":"1.0"}}`)
				r.RunSeq = new(int32(9))
				return r
			}(),
			stream.UI{ToolCallID: "c13", Agent: "release", Spec: json.RawMessage(`{"version":"1.0"}`), Surface: run.String() + ":9"},
		},
		{
			// As the runtime writes it (apps.go): the server's id is the
			// brain's, never sent; the ref is where it was written.
			func() db.ListSessionEventsRow {
				r := eventRow(29, "app", &run, `{"tool_call_id":"c14","agent":"charts","server":"charts","tool":"chart",`+
					`"page":"`+strings.Repeat("a", 64)+`","csp":{"connectDomains":["https://api.example"]},`+
					`"input":{"q":"spend"},"result":{"isError":false},"server_id":"`+uuid.NewString()+`"}`)
				r.RunSeq = new(int32(11))
				return r
			}(),
			stream.App{
				ToolCallID: "c14", Agent: "charts", App: run.String() + ":11", Server: "charts", Tool: "chart",
				Page: strings.Repeat("a", 64), CSP: json.RawMessage(`{"connectDomains":["https://api.example"]}`),
				Input: json.RawMessage(`{"q":"spend"}`), Result: json.RawMessage(`{"isError":false}`),
			},
		},
		{
			// An app event with no seq names no app: told as a kind the
			// client does not draw, carrying nothing.
			eventRow(31, "app", &run, `{"tool_call_id":"c15","agent":"charts","server":"charts","tool":"chart","page":"`+
				strings.Repeat("a", 64)+`","server_id":"`+uuid.NewString()+`"}`),
			stream.Custom{Name: "app"},
		},
		{
			// As the app caller writes it (appcall.go), on the run that
			// showed the app.
			eventRow(30, "app_called", &run, `{"app":"`+run.String()+`:11","tool":"chart","by":"`+user.String()+`","status":"done"}`),
			stream.AppCalled{App: run.String() + ":11", Tool: "chart", By: user.String(), Status: stream.AppDone},
		},
		{
			// A tap on a surface carries which surface and what was chosen.
			eventRow(28, "message", nil, `{"id":"`+msg.String()+`","text":"Which? → B","choice":{"surface":"`+run.String()+`:9","values":["b"]}}`),
			stream.Message{
				ID: msg.String(), Parts: []stream.Part{{Type: stream.PartText, Text: "Which? → B"}},
				Choice: &stream.Choice{Surface: run.String() + ":9", Values: []string{"b"}},
			},
		},
	}
	for _, c := range cases {
		t.Run(c.row.Kind, func(t *testing.T) {
			env, err := envelopeOf(c.row)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(env.Event, c.want) {
				t.Fatalf("got %#v\nwant %#v", env.Event, c.want)
			}
			if env.Seq != *c.row.Seq || !env.At.Equal(c.row.At) {
				t.Fatalf("envelope %+v", env)
			}
			if (c.row.RunID == nil) != (env.RunID == "") {
				t.Fatalf("run %q for a row whose run is %v", env.RunID, c.row.RunID)
			}
			// Everything translated is something the stream can write.
			if _, err := stream.Frame(env); err != nil {
				t.Fatalf("not framed: %v", err)
			}
		})
	}
}

func TestARowThatCannotBeReadIsAnError(t *testing.T) {
	run := uuid.New()
	for name, row := range map[string]db.ListSessionEventsRow{
		"no number":          {Kind: "step", Payload: []byte(`{}`)},
		"a broken message":   eventRow(1, "message", nil, `{`),
		"a step that is not": eventRow(2, "step", &run, `{"step":"two"}`),
		"a broken tool call": eventRow(3, "tool_call", &run, `[`),
		"a broken result":    eventRow(4, "tool_result", &run, `[`),
		"a broken text":      eventRow(5, "text", &run, `[`),
		"a broken reasoning": eventRow(7, "reasoning", &run, `[`),
		"a broken finish":    eventRow(6, "finished", &run, `[`),
		"a broken request":   eventRow(8, "approval_requested", &run, `[`),
		"a broken decision":  eventRow(9, "approval_decided", &run, `[`),
		"a broken file sent": eventRow(10, "file_sent", &run, `[`),
		"a broken said":      eventRow(11, "said", &run, `[`),
		"a broken ui":        eventRow(12, "ui", &run, `[`),
		"a broken app":       eventRow(13, "app", &run, `[`),
		"a broken app call":  eventRow(14, "app_called", &run, `[`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := envelopeOf(row); err == nil {
				t.Fatal("translated")
			}
		})
	}
}

// follow serves the session's events and reads them back, after a cursor
// when one is given, until want have arrived.
func (f *fixture) follow(t *testing.T, after string, want int) []stream.Envelope {
	t.Helper()
	if f.srv == nil {
		logger := f.logger
		if logger == nil {
			logger = discardLogger()
		}
		mux := http.NewServeMux()
		New(logger, f.store, f.authz, f.objects, f.inbox, gateway.NewIngest(f.uploads, f.uploads, nil, discardLogger()), nil).
			Register(mux, api.NewGuard(routes(t), f.authz, liveTeams{}, discardLogger()))
		f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mux.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), f.caller)))
		}))
		t.Cleanup(f.srv.Close)
	}
	srv := f.srv

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+f.session()+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	if after != "" {
		req.Header.Set("Last-Event-ID", after)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	r := stream.NewReader(res.Body)
	var got []stream.Envelope
	for len(got) < want {
		env, err := r.Next()
		if err != nil {
			t.Fatalf("after %d events: %v", len(got), err)
		}
		got = append(got, env)
	}
	return got
}

func TestFollowingASessionReplaysItAndResumes(t *testing.T) {
	f := newFixture(t)
	run := uuid.New()
	f.store.events = []db.ListSessionEventsRow{
		eventRow(-1, "message", nil, `{"id":"m0","user_id":"u","text":"from before","asks":true}`),
		eventRow(0, "finished", &run, `{"status":"succeeded"}`),
		eventRow(1, "message", nil, `{"id":"m1","user_id":"u","text":"why?","asks":true}`),
		eventRow(2, "started", &run, `{}`),
	}

	all := f.follow(t, "", 4)
	if all[0].Seq != -1 || all[3].Seq != 2 || all[3].RunID != run.String() {
		t.Fatalf("replayed %+v", all)
	}
	if reads := f.store.reads(); len(reads) == 0 || reads[0].After != stream.Start || reads[0].SessionID != f.sessionID {
		t.Fatalf("read the log as %+v", reads)
	}

	later := f.follow(t, "0", 2)
	if later[0].Seq != 1 || later[1].Seq != 2 {
		t.Fatalf("resumed at %+v", later)
	}
}

func TestFollowingIsRefused(t *testing.T) {
	cases := map[string]struct {
		setup  func(f *fixture, req *http.Request)
		status int
	}{
		"a cursor that is not a number": {func(_ *fixture, req *http.Request) { req.Header.Set("Last-Event-ID", "x") }, http.StatusBadRequest},
		"someone else's conversation": {func(f *fixture, _ *http.Request) {
			other := uuid.New()
			f.store.sessions[0].UserID = &other
		}, http.StatusNotFound},
		"another team's": {func(f *fixture, _ *http.Request) { f.store.sessions[0].TeamID = uuid.New() }, http.StatusNotFound},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			mux := http.NewServeMux()
			New(discardLogger(), f.store, f.authz, f.objects, f.inbox, gateway.NewIngest(f.uploads, f.uploads, nil, discardLogger()), nil).
				Register(mux, api.NewGuard(routes(t), f.authz, liveTeams{}, discardLogger()))
			// Bounded: a refusal that let the stream through would follow it
			// for good, and should fail by name rather than by timeout.
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, f.session()+"/events", nil)
			req = req.WithContext(auth.WithUser(req.Context(), f.caller))
			c.setup(f, req)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Fatalf("status %d, want %d", rec.Code, c.status)
			}
			if len(f.store.reads()) != 0 {
				t.Fatal("read the log on a refusal")
			}
		})
	}
}

// A log that fails ends the stream; the handler logs it rather than writing
// a second status over the first.
func TestALogThatFailsEndsTheStream(t *testing.T) {
	f := newFixture(t)
	f.store.eventsErr = errors.New("connection reset")
	mux := http.NewServeMux()
	New(discardLogger(), f.store, f.authz, f.objects, f.inbox, gateway.NewIngest(f.uploads, f.uploads, nil, discardLogger()), nil).
		Register(mux, api.NewGuard(routes(t), f.authz, liveTeams{}, discardLogger()))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, f.session()+"/events", nil)
	req = req.WithContext(auth.WithUser(req.Context(), f.caller))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(f.store.reads()) != 1 {
		t.Fatalf("status %d after %d reads", rec.Code, len(f.store.reads()))
	}
}

// An event too long to send is passed over, the stream going on to the
// next, and logged as a warning naming the session and the event, since a
// client sees only a gap.
func TestAnEventTooLongToSendIsPassedOverAndLogged(t *testing.T) {
	f := newFixture(t)
	f.store.events = []db.ListSessionEventsRow{
		// JSON writes each < as \u003c, six bytes, so a sixth of MaxFrame
		// of them is a line too long to send at a sixth of the cost.
		eventRow(1, "message", nil, `{"id":"m1","user_id":"u","text":"`+strings.Repeat("<", stream.MaxFrame/6+1)+`","asks":true}`),
		eventRow(2, "message", nil, `{"id":"m2","user_id":"u","text":"next","asks":true}`),
	}
	logs := &lockedBuffer{}
	f.logger = slog.New(slog.NewTextHandler(logs, nil))
	got := f.follow(t, "", 1)
	if got[0].Seq != 2 {
		t.Fatalf("read event %d, want 2 after the one passed over", got[0].Seq)
	}
	line := logs.String()
	for _, want := range []string{"level=WARN", "too long to send", "session_id=" + f.sessionID.String(), "seq=1"} {
		if !strings.Contains(line, want) {
			t.Errorf("logged %q, want %q in it", line, want)
		}
	}

	// A second client, or the first one reconnecting, passes it over too,
	// and it is not logged again.
	if again := f.follow(t, "", 1); again[0].Seq != 2 {
		t.Fatalf("the second client read event %d, want 2", again[0].Seq)
	}
	if n := strings.Count(logs.String(), "too long to send"); n != 1 {
		t.Errorf("logged the skip %d times, want once:\n%s", n, logs.String())
	}
}

// An event is logged once; the record of them is bounded, and an event is
// logged again once the record has been cleared.
func TestASkippedEventIsLoggedOnce(t *testing.T) {
	var l loggedSkips
	a, b := uuid.New(), uuid.New()
	if !l.add(a, 1) || l.add(a, 1) {
		t.Fatal("event 1 was not new the first time, or was new again the second")
	}
	if !l.add(a, 2) || !l.add(b, 1) {
		t.Fatal("another event, or the same seq in another session, was taken as logged")
	}
	for seq := range int64(maxLoggedSkips) {
		l.add(b, 100+seq)
	}
	if len(l.seen) > maxLoggedSkips {
		t.Errorf("kept %d events, want at most %d", len(l.seen), maxLoggedSkips)
	}
	if !l.add(a, 1) {
		t.Error("event 1 was still taken as logged after the record was cleared")
	}
}

// Clients of one conversation add the same event at once; one of them logs it.
func TestASkippedEventIsLoggedOnceByConcurrentClients(t *testing.T) {
	var l loggedSkips
	session := uuid.New()
	var wg sync.WaitGroup
	var logged atomic.Int32
	for range 16 {
		wg.Go(func() {
			if l.add(session, 1) {
				logged.Add(1)
			}
		})
	}
	wg.Wait()
	if n := logged.Load(); n != 1 {
		t.Errorf("logged %d times, want once", n)
	}
}

// lockedBuffer is a log written by the server's goroutine and read by the
// test's.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
