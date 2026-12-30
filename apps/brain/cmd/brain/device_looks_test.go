package main

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/sdk/stream"
)

// asked is one thing an agent asks of a computer, as the app reads it on its
// stream: a step, or a look.
type asked struct {
	seq    int64
	run    uuid.UUID
	Device uuid.UUID `json:"device_id"`
	Do     string    `json:"do"`
	Look   string    `json:"look"`
	Call   string    `json:"call"`
}

// works says something at the computer that an agent may work it for, and gives
// each thing asked of it to do, until that is done or the answer is over.
func (m linkedMac) works(t *testing.T, key, text, screen string, do func(asked) (done bool)) (all []asked, words string) {
	t.Helper()
	resp := m.as(t, m.key, http.MethodPost, "/device/say", map[string]any{"key": key, "text": text, "computer": map[string]string{"screen": screen}})
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("%d %s, want a stream", resp.StatusCode, raw)
	}
	stop := time.AfterFunc(60*time.Second, func() { _ = resp.Body.Close() })
	defer stop.Stop()
	r := stream.NewReader(resp.Body)
	for {
		env, err := r.Next()
		if errors.Is(err, io.EOF) {
			return all, words
		}
		if err != nil {
			t.Fatalf("the answer broke off after %+v: %v", all, err)
		}
		switch e := env.Event.(type) {
		case stream.TextMessageChunk:
			words += e.Delta
		case stream.Custom:
			if e.Name != "device" {
				continue
			}
			a := asked{seq: env.Seq, run: uuid.MustParse(env.RunID)}
			if err := json.Unmarshal(e.Value, &a); err != nil {
				t.Fatalf("%s: %v", e.Value, err)
			}
			if all = append(all, a); do(a) {
				return all, words
			}
		}
	}
}

// answers is what the computer says to a look, and the status it gets.
func (m linkedMac) answers(t *testing.T, a asked, body map[string]any) int {
	t.Helper()
	body["run_id"] = a.run
	return m.ask(t, m.key, http.MethodPost, "/device/looks/"+a.Look, body, nil)
}

// holding is every table that holds a text, in any form the brain or its queue
// may write it: as it is, as bytes, or in base64 at each of its offsets.
func (b *brain) holding(t *testing.T, text string) []string {
	t.Helper()
	forms := []string{text, hex.EncodeToString([]byte(text))}
	for pad := range 3 {
		whole := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", pad) + text))
		forms = append(forms, whole[4*((pad+2)/3):len(whole)-4])
	}
	rows, err := b.raw.Query(t.Context(), `SELECT format('%I.%I', schemaname, tablename) FROM pg_tables
		WHERE schemaname NOT IN ('pg_catalog', 'information_schema') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var tables, found []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if rows.Err() != nil || len(tables) < 50 {
		t.Fatalf("%d tables to look in: %v", len(tables), rows.Err())
	}
	for _, table := range tables {
		var n int
		if err := b.raw.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` t WHERE EXISTS (
			SELECT 1 FROM unnest($1::text[]) form WHERE strpos(t::text, form) > 0)`, forms).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if n > 0 {
			found = append(found, table)
		}
	}
	return found
}

var markIs = regexp.MustCompile(`starts with ([a-z][0-9][a-z][0-9])(?:>|\\u003e) and a space`)

// The whole of it, through the binary as it ships. An agent is shown the window
// with the words, works it, waits for the computer, and answers from the window
// that follows. The connection goes in the middle, and no step is lost or
// numbered anew, so none is done twice. Only the computer the words were said
// on is asked, and only it can answer. At the end the last look at the window is
// there for what they say next, in its own table alone, and nothing of the one before.
func TestAnAgentWorksTheComputerItsPersonSpeaksFrom(t *testing.T) {
	const before, after = "the gate code is 5521", "sent to Dana at 9:41"
	var last atomic.Value // the last request the model got
	llm := newScriptedLLM(t)
	llm.script = func(request string, results int) (content, tool, args string) {
		last.Store(request)
		g := markIs.FindStringSubmatch(request)
		switch {
		case g == nil:
			return "I cannot see your screen.", "", ""
		case results == 0 && strings.Contains(request, before):
			return "On it.\n" + g[1] + "> press 1\n" + g[1] + "> press \"Send\"", "look", `{}`
		case strings.Contains(request, after) && !strings.Contains(request, before):
			return "Dana has your reply.", "", ""
		}
		return "I was shown the wrong window.", "", ""
	}
	m := linkMac(t, newBrain(t, llm))
	other := m.link(t, m.devices, "Ada's MacBook")
	startWorker(t)

	atLook := func(a asked) bool { return a.Look != "" }
	first, words := m.works(t, "k-1", "Answer Dana.", "App: Mail.\n"+before, atLook)
	if words != "On it.\n" || len(first) != 3 || first[0].Do != "press 1" || first[1].Do != `press "Send"` || first[2].Look == "" {
		t.Fatalf("it said %q and asked for %+v; want two steps and a look", words, first)
	}
	look := first[2]
	if other.answers(t, look, map[string]any{"done": []string{"Pressed “Send”"}, "screen": "another window"}) != 404 {
		t.Error("their other computer answered for this one")
	}
	if got := m.holding(t, before); !slices.Equal(got, []string{"public.looks"}) {
		t.Errorf("while the agent is at work the window is in %v, want its own table alone", got)
	}

	// The connection went. The app says the same again and goes on after what
	// it did already.
	all, words := m.works(t, "k-1", "Answer Dana.", "App: Mail.\n"+before, func(a asked) bool {
		if a.Look != "" {
			for _, body := range []map[string]any{{"still": "asking"}, {"done": []string{"They said yes. Pressed “Send”"}, "screen": "App: Mail.\n" + after}} {
				if status := m.answers(t, a, body); status != 204 {
					t.Errorf("%v: %d, want 204", body, status)
				}
			}
		}
		return false
	})
	if words != "On it.\nDana has your reply." || !slices.Equal(all, first) {
		t.Errorf("said again: %q, asked for %+v; want the rest of the answer, and what was asked numbered as before: %+v", words, all, first)
	}
	for _, a := range all {
		if a.Device != m.id {
			t.Errorf("%+v names another computer than %s", a, m.id)
		}
	}
	if status := m.answers(t, look, map[string]any{"screen": "App: Mail.\n" + after}); status != 204 {
		t.Errorf("the same answer after the end: %d, want 204, as it was taken", status)
	}
	for window, want := range map[string][]string{before: nil, after: {"public.looks"}} {
		if got := m.holding(t, window); !slices.Equal(got, want) {
			t.Errorf("%q is in %v, want %v", window, got, want)
		}
	}
	if n := m.count(t, `SELECT count(*) FROM runs WHERE status = 'succeeded' AND output = 'Dana has your reply.'`); n != 1 {
		t.Errorf("%d runs answered, want one, with its words alone", n)
	}

	// The next thing they say does not let agents work the computer.
	if done, _ := m.hear(t, "/device/say", said("k-2", "And Lee?"), 60*time.Second).last(stream.KindRunFinished).(stream.RunFinished); done.Output != "I cannot see your screen." {
		t.Errorf("without leave it answered %+v", done)
	}
	var sent struct {
		Tools []struct {
			Function struct{ Name string } `json:"function"`
		} `json:"tools"`
	}
	request, _ := last.Load().(string)
	if strings.Contains(request, after) {
		t.Error("without leave it is still shown what was on their screen before")
	}
	if err := json.Unmarshal([]byte(request), &sent); err != nil || len(sent.Tools) == 0 {
		t.Fatalf("the tools of its request: %v in %.200s", err, request)
	}
	for _, tool := range sent.Tools {
		if tool.Function.Name == "look" {
			t.Error("it has a look at a computer it may not work")
		}
	}
}

// The computer is lost while an agent waits for it. The work there ends, and
// what the agent saw goes with it.
func TestSigningAComputerOutEndsTheWorkOnIt(t *testing.T) {
	llm := newScriptedLLM(t)
	llm.script = func(string, int) (content, tool, args string) { return "Let me see.", "look", `{}` }
	m := linkMac(t, newBrain(t, llm))
	startWorker(t)

	got, _ := m.works(t, "k-1", "Answer Dana.", "the gate code is 5521", func(a asked) bool { return a.Look != "" })
	if status, raw := m.call(t, http.MethodDelete, m.devices+"/"+m.id.String(), nil); status != 204 {
		t.Fatalf("sign out: %d %s", status, raw)
	}
	out := time.Now()
	for m.count(t, `SELECT count(*) FROM runs WHERE status = 'cancelled'`) != 1 {
		if time.Since(out) > 5*time.Second {
			t.Fatal("the run still waits for a computer that was signed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := m.count(t, `SELECT count(*) FROM looks`); n != 0 {
		t.Errorf("%d looks are left", n)
	}
	if status := m.answers(t, got[len(got)-1], map[string]any{}); status != 401 {
		t.Errorf("a computer signed out answered: %d, want 401", status)
	}
}
