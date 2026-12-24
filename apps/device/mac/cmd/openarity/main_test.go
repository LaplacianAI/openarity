package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// team is a server with a team's agents: it links whoever comes, and answers
// what is said with these events.
type team struct {
	*httptest.Server
	bots   string
	events map[string][]stream.Envelope // by the call: "say", "approvals", "events"
	key    string                       // the one key that opens anything
	out    string                       // what a key that opens nothing is told
	yes    []any                        // each answer to a request, and what was heard by the last
	after  string
	open   bool // whether a stream stays open, as the real "events" does
}

func newTeam(t *testing.T) *team {
	t.Helper()
	keyring.MockInit()
	s := &team{key: "oad_key", bots: `{"agent":"Helper","word":null},{"agent":"coder","word":"Coder"},{"agent":"research","word":"Research"}`, events: map[string][]stream.Envelope{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /device/claim", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(agents.Linked{ID: "d1", Name: "Dana’s MacBook Air", Team: "Acme", Key: s.key})
	})
	chat := func(call string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if call == "approvals" {
				var a struct{ Approve bool }
				_ = json.NewDecoder(r.Body).Decode(&a)
				s.yes, s.after = append(s.yes, a.Approve), r.Header.Get("Last-Event-ID")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, env := range s.events[call] {
				kind, data, err := stream.Encode(env)
				if err != nil {
					t.Error(err)
				}
				_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.Seq, kind, data)
			}
			if s.open {
				_ = http.NewResponseController(w).Flush()
				<-r.Context().Done()
			}
		}
	}
	mux.HandleFunc("GET /device", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name":"Dana’s MacBook Air","person":"dana@acme.dev","team":{"name":"Acme"},"bots":[`+s.bots+`]}`)
	})
	mux.HandleFunc("DELETE /device", func(w http.ResponseWriter, _ *http.Request) { s.key = ""; w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /device/say", chat("say"))
	mux.HandleFunc("POST /device/approvals/{id}", chat("approvals"))
	mux.HandleFunc("GET /device/events", chat("events"))
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/device/claim" && r.Header.Get("Authorization") != "Bearer "+s.key {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, s.out)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// dana is a person whose browser is signed in: they press Link at once.
type dana struct{ t *testing.T }

func (dana) Name(context.Context) string { return "Dana’s MacBook Air" }

func (d dana) Browse(ctx context.Context, address string) error {
	u, err := url.Parse(address)
	if err != nil {
		return err
	}
	q := u.Query()
	go func() {
		req, _ := http.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, "http://127.0.0.1:"+q.Get("port")+"/linked?pass=oap_x&state="+q.Get("state"), nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	return nil
}

// types runs a command, and gives what it wrote. They type answers when they
// are asked.
func types(t *testing.T, answers string, args ...string) (string, error) {
	t.Helper()
	var out strings.Builder
	err := terminal{out: &out, in: bufio.NewReader(strings.NewReader(answers)), asks: answers != "", system: dana{t}}.run(t.Context(), args)
	return out.String(), err
}

func (s *team) link(t *testing.T) string {
	t.Helper()
	out, err := types(t, "", "link", s.URL)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wrote(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("it wrote:\n%s\nwant:\n%s", got, want)
	}
}

//nolint:paralleltest // the key store is the process's
func TestThisMacIsLinkedAndSignedOut(t *testing.T) {
	s := newTeam(t)
	wrote(t, s.link(t), `Your browser is open. Press “Link this Mac” there.
linked  Dana’s MacBook Air to Acme
Just talk, and Helper answers. Say “Coder” or “Research” first to turn to them, and “Helper” to come back.
`)
	if l, err := keys.Load(); err != nil || l != (keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}) {
		t.Errorf("kept %+v (%v)", l, err)
	}
	if out, err := types(t, "", "link", s.URL); err == nil || err.Error() != "this Mac is linked to Acme already. To link it to another team, sign it out first: openarity unlink" || out != "" {
		t.Errorf("a second time: %q %v", out, err)
	}
	out, err := types(t, "", "unlink")
	if err != nil {
		t.Fatal(err)
	}
	wrote(t, out, "signed out  this Mac of Acme\n")
	for _, args := range [][]string{{"say", "hello"}, {"listen"}, {"unlink"}} {
		if _, err := types(t, "", args...); err == nil || err.Error() != "this Mac is not linked yet: openarity link <your server>" {
			t.Errorf("%s once signed out: %v", args[0], err)
		}
	}
}

// A Mac that cannot keep its key is not linked, and nobody else gets to have it.
//
//nolint:paralleltest // the key store is the process's
func TestAMacThatCannotKeepItsKeyIsNotLinked(t *testing.T) {
	s := newTeam(t)
	keyring.MockInitWithError(errors.New("the keychain is locked"))
	if out, err := types(t, "", "link", s.URL); err == nil || !strings.Contains(err.Error(), "the keychain is locked") || strings.Contains(out, "linked  ") {
		t.Errorf("%q %v", out, err)
	}
	if s.key != "" {
		t.Error("the key it could not keep opens the chat still")
	}
}

// The key opens the chat until the server knows better, so it is not forgotten
// here before that.
//
//nolint:paralleltest // the key store is the process's
func TestAMacThatCouldNotSignOutIsStillLinked(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.Close()
	if _, err := types(t, "", "unlink"); err == nil || !strings.HasPrefix(err.Error(), "Acme was not told, so this Mac is still linked: ") {
		t.Errorf("unlink: %v", err)
	}
	if _, err := keys.Load(); err != nil {
		t.Errorf("the key is gone: %v", err)
	}
}

func at(seq int64, run string, e stream.Event) stream.Envelope {
	return stream.Envelope{Seq: seq, RunID: run, Event: e}
}

func to(taken string) stream.Envelope {
	return at(4, "", stream.Custom{Name: agents.Delivered, Value: []byte(`{"to":[` + taken + `]}`)})
}

//nolint:paralleltest // the key store is the process's
func TestWhatIsHeardIsWrittenUnderWhoSaysIt(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	const coder = `{"agent":"coder","run_id":"r1"}`
	chunk := func(seq int64, m, s string) stream.Envelope {
		return at(seq, "r1", stream.TextMessageChunk{MessageID: m, Delta: s})
	}
	done := func(out string) stream.Envelope {
		return at(99, "r1", stream.RunFinished{Status: stream.StatusSucceeded, Output: out})
	}
	for name, c := range map[string]struct {
		events []stream.Envelope
		want   string
	}{
		"as it is written": {
			[]stream.Envelope{to(coder), at(5, "r1", stream.RunStarted{Agent: "coder"}), chunk(6, "m", "One test fails:"), chunk(7, "m", "\nTestRefund."), done("One test fails:\nTestRefund.")},
			"coder  One test fails:\n       TestRefund.\n",
		},
		"two messages, and one while it works": {
			[]stream.Envelope{to(coder), chunk(6, "m1", "I look."), at(7, "r1", stream.Said{Agent: "coder", Text: "Still at it."}), chunk(8, "m2", "All is well."), done("All is well.")},
			"coder  I look.\ncoder  Still at it.\ncoder  All is well.\n",
		},
		"an answer that was never written on the way": {[]stream.Envelope{to(coder), done("Yes.")}, "coder  Yes.\n"},
		"a question": {[]stream.Envelope{to(coder), at(6, "r1", stream.Asked{Agent: "coder", Question: "Which branch?"}), at(7, "r1", stream.RunWaiting{Reason: "question"})}, "coder  Which branch?\n"},
		"a file":     {[]stream.Envelope{to(coder), at(6, "r1", stream.FileSent{File: stream.File{Filename: "log.txt"}, Caption: "The log."}), done("")}, "coder  Here is log.txt: open it on the dashboard. The log.\n"},
		"one it hands on to": {
			[]stream.Envelope{to(coder), done("Ops has it."), at(100, "r2", stream.RunStarted{Agent: "ops"}), at(101, "r2", stream.RunFinished{Status: stream.StatusSucceeded, Output: "Done."})},
			"coder  Ops has it.\nops  Done.\n",
		},
		"one that does a part for it": {
			[]stream.Envelope{
				to(coder), at(5, "r1", stream.RunStarted{Agent: "coder"}), at(6, "p1", stream.RunStarted{Agent: "research", ParentRunID: "r1"}),
				at(7, "p1", stream.TextMessageChunk{MessageID: "x", Delta: "raw notes"}), at(8, "p1", stream.Said{Agent: "research", Text: "Reading 40 pages."}),
				at(9, "p1", stream.RunFinished{Status: stream.StatusSucceeded, Output: "raw notes"}), chunk(10, "m", "Three bugs."), done("Three bugs."),
			},
			"research  Reading 40 pages.\ncoder  Three bugs.\n",
		},
		"nobody knows whose": {[]stream.Envelope{to(coder), at(9, "r9", stream.RunFinished{Status: stream.StatusSucceeded, Output: "Hello."})}, "An agent  Hello.\n"},
		"nobody":             {[]stream.Envelope{to(`{"agent":"coder","unanswered":"your role may not start runs"}`)}, "coder  does not answer: your role may not start runs\n"},
		"a failure":          {[]stream.Envelope{to(coder), at(9, "r1", stream.RunFinished{Status: stream.StatusFailed, Error: "the model is down"})}, "coder  could not finish: the model is down\n"},
		"a stop":             {[]stream.Envelope{to(coder), at(9, "r1", stream.RunFinished{Status: stream.StatusCancelled})}, "coder  stopped.\n"},
		"no tricks":          {[]stream.Envelope{to(coder), chunk(6, "m", "a\x1b[2J\x07b\u202ec"), done("a\x1b[2J\x07b\u202ec")}, "coder  a[2Jbc\n"},
		"other news":         {[]stream.Envelope{to(coder), at(5, "", stream.Custom{Name: "typing"}), done("Yes.")}, "coder  Yes.\n"},
	} {
		s.events["say"] = c.events
		out, err := types(t, "", "say", "why", "is", "it", "red?")
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if out != c.want {
			t.Errorf("%s wrote:\n%s\nwant:\n%s", name, out, c.want)
		}
	}
}

//nolint:paralleltest // the key store is the process's
func TestAnAgentThatMayNotAsksThem(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.events["say"] = []stream.Envelope{
		to(`{"agent":"coder","run_id":"r1"}`), at(5, "r1", stream.ApprovalRequested{ApprovalID: "a1", Tool: "merge", Summary: "merge #12\ninto main"}),
		at(6, "r1", stream.RunWaiting{Reason: "approval", Said: "I need a yes."}),
	}
	s.events["approvals"] = []stream.Envelope{
		at(6, "", stream.Custom{Name: "decided"}), at(6, "", stream.Custom{Name: "at_work", Value: []byte(`{"runs":[{"run_id":"r1","agent":"coder"}]}`)}),
		at(7, "r1", stream.ApprovalDecided{ApprovalID: "a1", Decision: "approved"}), at(8, "r1", stream.RunFinished{Status: stream.StatusSucceeded, Output: "Merged."}),
	}
	const asks = "coder  May I? merge: merge #12 into main\n"
	for _, c := range []struct{ typed, want, yes string }{
		{"yes\n", asks + "       yes or no: coder  Merged.\n", "[true]"},
		{" N \n", asks + "       yes or no: coder  Merged.\n", "[false]"},
		{"maybe\n", asks + "       yes or no:        Not answered. It waits, here or on the dashboard.\n", "[]"},
		{"", asks + "       It waits for a yes on the dashboard.\n", "[]"}, // nobody to ask, as in a script
	} {
		s.yes = nil
		out, err := types(t, c.typed, "say", "merge it")
		if err != nil || out != c.want || fmt.Sprint(s.yes) != c.yes {
			t.Errorf("they type %q: %v, answered %v, wrote:\n%s\nwant %s:\n%s", c.typed, err, s.yes, out, c.yes, c.want)
		}
		if c.yes != "[]" && s.after != "6" { // or what came in between is lost
			t.Errorf("answered after %q, want what they heard last", s.after)
		}
	}
}

// What comes with nothing asked is written as it comes, until they stop it.
//
//nolint:paralleltest // the key store is the process's
func TestListeningGoesOnUntilTheyStopIt(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.open = true
	s.events["events"] = []stream.Envelope{
		at(4, "", stream.Custom{Name: "at_work", Value: []byte(`{"runs":[{"run_id":"r1","agent":"coder"}]}`)}),
		at(5, "r1", stream.RunFinished{Status: stream.StatusSucceeded, Output: "The build is green."}),
	}
	ctx, stop := context.WithCancel(t.Context())
	out := &until{says: "green.\n", then: stop}
	if err := (terminal{out: out, system: dana{t}}).run(ctx, []string{"listen"}); err != nil {
		t.Errorf("they stopped it: %v", err)
	}
	wrote(t, out.String(), "coder  The build is green.\n")
}

// until is what a command writes, and what is done once it says something.
type until struct {
	strings.Builder
	says string
	then func()
}

func (u *until) Write(p []byte) (int, error) {
	n, err := u.Builder.Write(p)
	if strings.HasSuffix(u.String(), u.says) {
		u.then()
	}
	return n, err
}

// Someone lost this Mac, and it was signed out from another. It says so once,
// and forgets a key that opens nothing.
//
//nolint:paralleltest // the key store is the process's
func TestASignedOutMacSaysWhenAndByWhom(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	then := time.Now().Add(-time.Second)
	s.key, s.out = "", `{"signed_out_at":"`+then.UTC().Format(time.RFC3339)+`","signed_out_by":"Asha"}`
	_, err := types(t, "", "say", "good morning")
	want := "refused  This Mac was signed out of Acme " + on(time.Now(), then) + " by Asha. Link it again: openarity link " + s.URL
	if err == nil || err.Error() != want {
		t.Errorf("say: %v\nwant %s", err, want)
	}
	if _, err := types(t, "", "listen"); err == nil || err.Error() != "this Mac is not linked yet: openarity link <your server>" {
		t.Errorf("listen: %v", err)
	}
}

func TestWhenIsSaidAsAPersonSaysIt(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	if got := on(now, now.Add(-55*time.Minute)); got != "today at 14:05" {
		t.Errorf("got %q", got)
	}
	if got := on(now, now.Add(-24*time.Hour)); got != "on 23 December at 15:00" {
		t.Errorf("got %q", got)
	}
}

func TestWhoAnswersIsSaidInASentence(t *testing.T) {
	t.Parallel()

	bot := func(agent, word string) agents.Bot { return agents.Bot{Agent: agent, Word: word} }
	for _, c := range []struct {
		bots []agents.Bot
		want string
	}{
		{nil, "Nobody answers there yet: an admin adds agents to the app's channel."},
		{[]agents.Bot{bot("Helper", "")}, "Just talk, and Helper answers."},
		{[]agents.Bot{bot("coder", "Coder")}, "Say “Coder” first to turn to them."},
		{[]agents.Bot{bot("coder", "Coder"), bot("Helper", ""), bot("r", "Research"), bot("o", "Ops")}, "Just talk, and Helper answers. Say “Coder”, “Research” or “Ops” first to turn to them, and “Helper” to come back."},
	} {
		if got := whoAnswers(c.bots); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
}

func TestACommandThatIsNoneShowsWhatThereIs(t *testing.T) {
	t.Parallel()

	for _, args := range [][]string{{"say"}, {"link"}, {"listen", "now"}, {"dance"}} {
		if out, err := types(t, "", args...); err == nil || !strings.Contains(err.Error(), "openarity say <words>") || out != "" {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	for _, args := range [][]string{nil, {"help"}, {"--help"}} {
		if out, err := types(t, "", args...); err != nil || !strings.Contains(out, "openarity say <words>") {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	if _, err := types(t, "", "link", "http://openarity.acme.dev"); err == nil || !strings.Contains(err.Error(), "has to be https") {
		t.Errorf("a server with no lock: %v", err)
	}
}
