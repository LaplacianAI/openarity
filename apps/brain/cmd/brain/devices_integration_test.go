package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/testhttp"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// linkedMac is a computer linked to a brain that is running as it ships.
type linkedMac struct {
	*brain
	key     string
	id      uuid.UUID
	devices string // the channel's devices, as the dashboard and oa reach them
}

// as makes one request with this token and returns the answer, unread.
func (b *brain) as(t *testing.T, token, method, path string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, b.api+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := testhttp.IsolatedClient(t).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp
}

// ask makes one request with this token and reads the answer whole: its
// status, and its JSON into v.
func (b *brain) ask(t *testing.T, token, method, path string, body, v any) int {
	t.Helper()
	resp := b.as(t, token, method, path, body)
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading the answer: %v", err)
	}
	if v != nil {
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%d %s: %v", resp.StatusCode, raw, err)
		}
	}
	return resp.StatusCode
}

// linkMac is an admin turning the app on with two agents, and the same
// person linking the computer they are at: every step as the dashboard and
// the app make it.
func linkMac(t *testing.T, b *brain) linkedMac {
	t.Helper()
	if _, err := b.raw.Exec(t.Context(), `UPDATE team_members SET role = 'admin' WHERE team_id = $1`, b.team); err != nil {
		t.Fatal(err)
	}
	var triage, coder uuid.UUID
	if err := b.raw.QueryRow(t.Context(), `SELECT id FROM agents WHERE team_id = $1 AND name = 'triage'`, b.team).Scan(&triage); err != nil {
		t.Fatal(err)
	}
	if err := b.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'coder', 'test/model', 1024, 'react', 5) RETURNING id`, b.team).Scan(&coder); err != nil {
		t.Fatal(err)
	}
	channels := "/teams/" + b.team.String() + "/channels"
	status, raw := b.call(t, http.MethodPost, channels, map[string]any{"provider": "device", "name": "Openarity app", "agent_id": triage})
	var ch struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(raw, &ch); err != nil || status != http.StatusCreated {
		t.Fatalf("the channel: %d %s", status, raw)
	}
	if status, raw := b.call(t, http.MethodPost, channels+"/"+ch.ID.String()+"/bots",
		map[string]any{"agent_id": coder, "trigger_word": "Coder"}); status != http.StatusCreated {
		t.Fatalf("a second agent: %d %s", status, raw)
	}

	var mine struct {
		Items []struct {
			ID      uuid.UUID `json:"id"`
			MayLink bool      `json:"may_link"`
			Bots    []any     `json:"bots"`
		} `json:"items"`
	}
	if status, raw := b.call(t, http.MethodGet, "/me/device-channels", nil); status != 200 || json.Unmarshal(raw, &mine) != nil ||
		len(mine.Items) != 1 || mine.Items[0].ID != ch.ID || !mine.Items[0].MayLink || len(mine.Items[0].Bots) != 2 {
		t.Fatalf("the app's channels: %d %s, want this one, with two to call", status, raw)
	}

	return b.link(t, channels+"/"+ch.ID.String()+"/devices", "Ada's Mac")
}

// link is the admin linking the computer they are at.
func (b *brain) link(t *testing.T, devices, name string) linkedMac {
	t.Helper()
	m := linkedMac{brain: b, devices: devices}
	verifier := strings.Repeat("s", 43)
	behind := sha256.Sum256([]byte(verifier))
	status, raw := b.call(t, http.MethodPost, m.devices, map[string]any{
		"name": name, "platform": "macos", "challenge": base64.RawURLEncoding.EncodeToString(behind[:]),
	})
	var waiting struct {
		Pass string `json:"pass"`
	}
	if err := json.Unmarshal(raw, &waiting); err != nil || status != http.StatusCreated {
		t.Fatalf("link: %d %s", status, raw)
	}
	claim := map[string]any{"pass": waiting.Pass, "verifier": verifier, "app_version": "0.1.0"}
	var linked struct {
		ID  uuid.UUID `json:"id"`
		Key string    `json:"key"`
	}
	if status := b.ask(t, "", http.MethodPost, "/device/claim", claim, &linked); status != 200 {
		t.Fatalf("claim: %d", status)
	}
	if status := b.ask(t, "", http.MethodPost, "/device/claim", claim, nil); status != 401 {
		t.Errorf("the pass a second time: %d, want 401", status)
	}
	m.id, m.key = linked.ID, linked.Key
	return m
}

// answer is what a stream held, once it ended by itself.
type answer struct {
	kinds  []string
	events []stream.Envelope
}

func (a answer) last(kind stream.Kind) stream.Event {
	for _, e := range slices.Backward(a.events) {
		if e.Event.Kind() == kind {
			return e.Event
		}
	}
	return nil
}

// ends reads a stream to its end, failing one that has none.
func ends(t *testing.T, resp *http.Response, within time.Duration) answer {
	t.Helper()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("%d %s, want a stream", resp.StatusCode, raw)
	}
	stop := time.AfterFunc(within, func() { _ = resp.Body.Close() })
	defer stop.Stop()
	var a answer
	r := stream.NewReader(resp.Body)
	for {
		env, err := r.Next()
		if errors.Is(err, io.EOF) {
			return a
		}
		if err != nil {
			t.Fatalf("the stream did not end by itself within %s: %v (it held %v)", within, err, a.kinds)
		}
		a.events = append(a.events, env)
		a.kinds = append(a.kinds, string(env.Event.Kind()))
	}
}

// hear posts to a route that answers with a stream, and reads it to its end.
func (m linkedMac) hear(t *testing.T, path string, body any, within time.Duration) answer {
	t.Helper()
	resp := m.as(t, m.key, http.MethodPost, path, body)
	defer func() { _ = resp.Body.Close() }()
	return ends(t, resp, within)
}

// said is what a person says at the computer, as the app sends it.
func said(key, text string) map[string]string { return map[string]string{"key": key, "text": text} }

// The whole of it, through the binary as it ships: a computer is linked, its
// person talks to two agents of the team by name, a worker answers, and the
// answer is read as it is written, with nothing posted anywhere. Then the
// computer is signed out in the middle of an answer.
func TestALinkedComputerTalksToItsTeamsAgentsUntilItIsSignedOut(t *testing.T) {
	llm := newScriptedLLM(t)
	m := linkMac(t, newBrain(t, llm))
	startWorker(t)

	// Neither key opens the other's door.
	if status := m.ask(t, m.key, http.MethodGet, "/teams", nil, nil); status != 401 {
		t.Errorf("the API with a device's key: %d, want 401", status)
	}
	if status := m.ask(t, "integration-token", http.MethodGet, "/device", nil, nil); status != 401 {
		t.Errorf("a device's route with a person's token: %d, want 401", status)
	}

	got := m.hear(t, "/device/say", said("k-1", "What needs me?"), 60*time.Second)
	done, _ := got.last(stream.KindRunFinished).(stream.RunFinished)
	if done.Status != "succeeded" || done.Output != finalAnswer || got.kinds[0] != "custom" {
		t.Fatalf("the answer = %+v in %v, want %q", done, got.kinds, finalAnswer)
	}

	if n := m.count(t, `SELECT count(*) FROM dbos.workflow_status w JOIN runs r ON w.workflow_uuid = r.id::text WHERE w.queue_name = 'openarity-live-runs'`); n != 1 {
		t.Errorf("%d runs went through the queue that is read ten times a second, want this one", n)
	}

	// Said again, as after a lost connection: the same answer, and one run.
	again := m.hear(t, "/device/say", said("k-1", "What needs me?"), 30*time.Second)
	if !slices.Equal(again.kinds, got.kinds) {
		t.Errorf("the second time %v, want %v", again.kinds, got.kinds)
	}
	if n := m.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("%d runs for one thing said, want 1", n)
	}

	coder := m.hear(t, "/device/say", said("k-2", "Coder, why is the build red?"), 60*time.Second)
	started, _ := coder.last(stream.KindRunStarted).(stream.RunStarted)
	if started.Agent != "coder" {
		t.Errorf("Coder's name called %q", started.Agent)
	}
	if n := m.count(t, `SELECT count(*) FROM messages WHERE device_id = $1`, m.id); n != 2 {
		t.Errorf("%d messages say which computer they were said on, want both", n)
	}
	if n := m.count(t, `SELECT count(*) FROM replies`); n != 0 {
		t.Errorf("%d replies wait to be posted to a chat that is read live", n)
	}

	// The model holds its last answer, and the computer is signed out from
	// the dashboard meanwhile.
	llm.mu.Lock()
	llm.holdAnswer, llm.held = make(chan struct{}), make(chan struct{})
	llm.mu.Unlock()
	defer close(llm.holdAnswer)
	resp := m.as(t, m.key, http.MethodPost, "/device/say", said("k-3", "And now?"))
	defer func() { _ = resp.Body.Close() }()
	select {
	case <-llm.held:
	case <-time.After(60 * time.Second):
		t.Fatal("the run never asked for its last answer")
	}
	if status, raw := m.call(t, http.MethodDelete, m.devices+"/"+m.id.String(), nil); status != 204 {
		t.Fatalf("sign out: %d %s", status, raw)
	}
	cut := ends(t, resp, 5*time.Second)
	if cut.last(stream.KindRunFinished) != nil {
		t.Errorf("the stream went on to the end: %v", cut.kinds)
	}
	if n := m.count(t, `SELECT count(*) FROM runs WHERE cancel_requested_at IS NOT NULL OR status = 'cancelled'`); n != 1 {
		t.Errorf("%d runs asked to stop, want the one the lost computer began", n)
	}
	var out struct {
		At time.Time `json:"signed_out_at"`
		By string    `json:"signed_out_by"`
	}
	if status := m.ask(t, m.key, http.MethodGet, "/device", nil, &out); status != 401 || out.By == "" || out.At.IsZero() {
		t.Errorf("signed out: %d %+v, want 401, when and by whom", status, out)
	}
}

// An agent that must ask first asks the person at the computer: the stream
// ends there, their yes goes in its own call, and what follows is the rest of
// the same answer.
func TestAPersonApprovesFromTheirComputerAndTheRunGoesOn(t *testing.T) {
	m := linkMac(t, newBrain(t, newScriptedLLM(t)))
	if _, err := m.raw.Exec(t.Context(), `
		INSERT INTO team_settings (team_id, approval_mode, approval_ttl_minutes) VALUES ($1, 'all', 60)
		ON CONFLICT (team_id) DO UPDATE SET approval_mode = 'all'`, m.team); err != nil {
		t.Fatal(err)
	}
	startWorker(t)

	asked := m.hear(t, "/device/say", said("k-1", "What needs me?"), 60*time.Second)
	request, _ := asked.last(stream.KindApprovalRequest).(stream.ApprovalRequested)
	if asked.last(stream.KindRunWaiting) == nil || asked.last(stream.KindRunFinished) != nil || request.Tool == "" {
		t.Fatalf("the stream held %v, want it to end asking", asked.kinds)
	}
	path := "/device/approvals/" + request.ApprovalID
	rest := m.hear(t, path, map[string]bool{"approve": true}, 60*time.Second)
	done, _ := rest.last(stream.KindRunFinished).(stream.RunFinished)
	if done.Output != finalAnswer || rest.last(stream.KindApprovalDecided) == nil {
		t.Errorf("after a yes: %+v in %v, want the rest of the answer", done, rest.kinds)
	}
	if n := m.count(t, `SELECT count(*) FROM approvals WHERE status = 'approved' AND decided_via = 'channel' AND decided_by = requested_for`); n != 1 {
		t.Errorf("%d requests approved by their own person in the chat, want 1", n)
	}
	// Their connection went right after: the same yes, after what they had seen,
	// is heard again and decides nothing.
	again := m.hear(t, fmt.Sprintf("%s?after=%d", path, asked.events[len(asked.events)-1].Seq), map[string]bool{"approve": true}, 30*time.Second)
	if done, _ := again.last(stream.KindRunFinished).(stream.RunFinished); done.Output != finalAnswer || again.last(stream.KindApprovalDecided) == nil {
		t.Errorf("the same yes again: %+v in %v, want the rest of the answer", done, again.kinds)
	}
	if status := m.ask(t, m.key, http.MethodPost, path, map[string]bool{"approve": false}, nil); status != 409 {
		t.Errorf("a no after the yes: %d, want 409", status)
	}
}

// An agent asks the person at the computer something, and the stream ends
// there. What they say next is the answer, though it names nobody and another
// agent is the one that hears such words, and its stream is the rest of the
// work. Said again under its key, as after a lost connection, it is heard
// again and answers nothing twice.
func TestAPersonAnswersAnAgentFromTheirComputerAndHearsTheRest(t *testing.T) {
	llm := newScriptedLLM(t)
	llm.script = func(request string, results int) (content, tool, args string) {
		switch {
		case strings.Contains(request, "They answered: on Friday"):
			return finalAnswer, "", ""
		case results == 0:
			return "", "ask", `{"question":"When is it due?"}`
		}
		return "I need the day.", "", ""
	}
	m := linkMac(t, newBrain(t, llm))
	startWorker(t)

	asked := m.hear(t, "/device/say", said("k-1", "Coder, file the report."), 60*time.Second)
	if asked.last(stream.KindRunWaiting) == nil || asked.last(stream.KindRunFinished) != nil {
		t.Fatalf("the stream held %v, want it to end asking", asked.kinds)
	}
	rest := m.hear(t, "/device/say", said("k-2", "on Friday"), 60*time.Second)
	if done, _ := rest.last(stream.KindRunFinished).(stream.RunFinished); done.Output != finalAnswer {
		t.Fatalf("after the answer: %+v in %v, want %q", done, rest.kinds, finalAnswer)
	}
	if again := m.hear(t, "/device/say", said("k-2", "on Friday"), 30*time.Second); !slices.Equal(again.kinds, rest.kinds) {
		t.Errorf("the second time %v, want %v", again.kinds, rest.kinds)
	}
	if n := m.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("%d runs, want the one that asked", n)
	}
}

// The agent that was asked hands the work to another in the same chat. What
// the person hears is not over before that one has answered.
func TestAPersonHearsTheAgentTheirWordsWereHandedTo(t *testing.T) {
	llm := newScriptedLLM(t)
	llm.script = func(request string, results int) (content, tool, args string) {
		switch {
		case strings.Contains(request, "triage handed this to you:"):
			return finalAnswer, "", ""
		case results == 0:
			return "", "reply", `{"text":"@coder, why is it red?","hand_to":["coder"]}`
		}
		return "Coder has it.", "", ""
	}
	m := linkMac(t, newBrain(t, llm))
	startWorker(t)

	got := m.hear(t, "/device/say", said("k-1", "Why is the build red?"), 60*time.Second)
	started, _ := got.last(stream.KindRunStarted).(stream.RunStarted)
	done, _ := got.last(stream.KindRunFinished).(stream.RunFinished)
	if started.Agent != "coder" || done.Output != finalAnswer {
		t.Errorf("the last to answer was %q with %q in %v, want coder with %q", started.Agent, done.Output, got.kinds, finalAnswer)
	}
}
