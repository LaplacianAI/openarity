package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/surface"
)

// pickOne is a surface with a choice of one, as a run's show draws it.
const pickOne = `{"components":[{"id":"root","component":"Column","children":["pick"]},
  {"id":"pick","component":"ChoicePicker","label":"Pause Digest?","variant":"mutuallyExclusive",
   "options":[{"label":"Yes","value":"y"},{"label":"No","value":"n"}]}]}`

type sayReply struct {
	SessionID  uuid.UUID `json:"session_id"`
	MessageID  uuid.UUID `json:"message_id"`
	Unanswered string    `json:"unanswered"`
}

// A tap through the API and the real inbox, against Postgres: one the gateway
// refuses is answered 202 with why and stores nothing, so the same key sent
// again once it can be answered is stored, and its retry is that message.
func TestATapTheGatewayRefusesSaysWhyAndStoresNothing(t *testing.T) {
	b := newBrain(t, newScriptedLLM(t))

	status, raw := b.call(t, http.MethodPost, "/teams/"+b.team.String()+"/sessions",
		map[string]any{"text": "what needs me?", "key": "start"})
	if status != http.StatusCreated {
		t.Fatalf("start: %d %s", status, raw)
	}
	var started sayReply
	if err := json.Unmarshal(raw, &started); err != nil {
		t.Fatal(err)
	}

	// The conversation's agent answers it, and its run working there shows a
	// choice, as its ui event.
	var agent uuid.UUID
	if err := b.raw.QueryRow(t.Context(), `
		INSERT INTO agents (team_id, name, model_name, max_tokens, pattern, max_steps)
		VALUES ($1, 'helper', 'test/model', 1024, 'react', 5) RETURNING id`, b.team).Scan(&agent); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if _, err := b.raw.Exec(t.Context(), `UPDATE sessions SET agent_id = $2 WHERE id = $1`,
		started.SessionID, agent); err != nil {
		t.Fatalf("naming the conversation's agent: %v", err)
	}
	runID := uuid.New()
	if _, err := b.raw.Exec(t.Context(), `
		INSERT INTO runs (id, team_id, session_id, root_run_id, agent_id, agent_name, input, hub, status)
		VALUES ($1, $2, $3, $1, $4, 'helper', 'what needs me?', false, 'queued')`,
		runID, b.team, started.SessionID, agent); err != nil {
		t.Fatalf("insert run: %v", err)
	}
	s, err := surface.Parse([]byte(pickOne), nil)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := s.Message("call-1")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"tool_call_id": "call-1", "agent": "helper", "spec": msg})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.raw.Exec(t.Context(),
		`INSERT INTO run_events (run_id, seq, kind, payload) VALUES ($1, 7, 'ui', $2)`, runID, payload); err != nil {
		t.Fatalf("insert ui event: %v", err)
	}
	shown := runID.String() + ":7"

	path := "/teams/" + b.team.String() + "/sessions/" + started.SessionID.String() + "/messages"
	tap := func(ref string, options ...int) (int, sayReply) {
		t.Helper()
		status, raw := b.call(t, http.MethodPost, path,
			map[string]any{"key": "choice-1", "choice": map[string]any{"surface": ref, "options": options}})
		var out sayReply
		if status == http.StatusOK || status == http.StatusAccepted {
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatalf("decode %s: %v", raw, err)
			}
		} else {
			t.Fatalf("tap: %d %s", status, raw)
		}
		return status, out
	}
	stored := func() int {
		return b.count(t, `SELECT count(*) FROM messages WHERE session_id = $1 AND choice IS NOT NULL`, started.SessionID)
	}

	for _, refused := range []struct {
		name    string
		ref     string
		options []int
		why     string
	}{
		{"a surface not shown here", runID.String() + ":99", []int{0}, "a choice on nothing shown in this conversation"},
		{"two on a choice of one", shown, []int{0, 1}, "a choice of options the surface does not offer"},
	} {
		status, got := tap(refused.ref, refused.options...)
		if status != http.StatusAccepted || got.MessageID != uuid.Nil || got.Unanswered != refused.why {
			t.Errorf("%s: %d %+v; want 202, no message, %q", refused.name, status, got, refused.why)
		}
		if n := stored(); n != 0 {
			t.Errorf("%s: %d taps stored, want none", refused.name, n)
		}
	}

	// The same key, now naming what was shown, is a new send: nothing was
	// kept under it.
	status, first := tap(shown, 1)
	if status != http.StatusAccepted || first.MessageID == uuid.Nil || first.Unanswered != "" {
		t.Fatalf("the valid tap: %d %+v; want it stored and answered", status, first)
	}
	status, again := tap(shown, 1)
	if status != http.StatusOK || again.MessageID != first.MessageID {
		t.Errorf("its retry: %d %+v; want 200 with message %s", status, again, first.MessageID)
	}
	if n := stored(); n != 1 {
		t.Errorf("%d taps stored, want one", n)
	}
}
