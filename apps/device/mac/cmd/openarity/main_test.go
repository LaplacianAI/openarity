package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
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
	events map[string][]stream.Envelope // by the call: "say", "events", or the id of a request
	key    string                       // the one key that opens anything
	out    string                       // what a key that opens nothing is told
	yes    []string                     // each answer to a request, and what was heard by then
	no     map[string]string            // why an answer to a request is refused
	work   string                       // whose each run is that is at work
	claims int                          // the passes that were traded
	linked func()                       // done as one is
}

func newTeam(t *testing.T) *team {
	t.Helper()
	keyring.MockInit()
	s := &team{key: "oad_key", bots: `{"agent":"Helper","word":null},{"agent":"coder","word":"Coder"},{"agent":"research","word":"Research"}`, events: map[string][]stream.Envelope{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /device/claim", func(w http.ResponseWriter, _ *http.Request) {
		if s.claims++; s.linked != nil {
			s.linked()
		}
		_ = json.NewEncoder(w).Encode(agents.Linked{ID: "d1", Name: "Dana’s MacBook Air", Team: "Acme", Key: s.key})
	})
	// An answer says that it is over. What comes with nothing asked never is.
	chat := func(call string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
			call := cmp.Or(call, r.PathValue("id"))
			if r.PathValue("id") != "" {
				var a struct{ Approve bool }
				_ = json.NewDecoder(r.Body).Decode(&a)
				s.yes = append(s.yes, fmt.Sprintf("%s: %v after %d", call, a.Approve, after))
				if why := s.no[call]; why != "" {
					http.Error(w, why, http.StatusConflict)
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			// One that begins in the middle says whose each run is.
			events := append([]stream.Envelope{at(after, "", stream.Custom{Name: "at_work", Value: []byte(`{"runs":[` + s.work + `]}`)})}, s.events[call]...)
			if call != "events" {
				events = append(events, at(99, "", stream.Custom{Name: "over"}))
			}
			for _, env := range events {
				if call == "events" && env.Seq <= after && env.RunID != "" {
					continue
				}
				kind, data, err := stream.Encode(env)
				if err != nil {
					t.Error(err)
				}
				_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.Seq, kind, data)
			}
			if call == "events" {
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
	mux.HandleFunc("POST /device/approvals/{id}", chat(""))
	mux.HandleFunc("GET /device/events", chat("events"))
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/device/claim" && r.Header.Get("Authorization") != "Bearer "+s.key {
			w.Header().Set("WWW-Authenticate", `Bearer realm="openarity device"`)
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

// types runs a command, and gives what it wrote. They type an answer each time
// they are asked; with none to give there is nobody to ask, as in a script.
func types(t *testing.T, answers []string, args ...string) (string, error) {
	t.Helper()
	out := &until{says: "yes or no: "}
	c := terminal{out: out, system: dana{t}}
	if answers != nil {
		c.typed = &typed{lines: make(chan string, len(answers))}
		out.then = func() { c.typed.lines <- answers[0]; answers = answers[1:] }
	}
	err := c.run(t.Context(), args)
	return out.String(), err
}

func (s *team) link(t *testing.T) string {
	t.Helper()
	out, err := types(t, nil, "link", s.URL)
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
	wrote(t, s.link(t), `Your browser opens. Press “Link this Mac” there.
linked  Dana’s MacBook Air to Acme
Just talk, and Helper answers. Say “Coder” or “Research” first to turn to them, and “Helper” to come back.
`)
	if l, err := keys.Load(); err != nil || l != (keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}) {
		t.Errorf("kept %+v (%v)", l, err)
	}
	if out, err := types(t, nil, "link", s.URL); err == nil || err.Error() != "this Mac is linked to Acme already. To link it to another team, sign it out first: openarity unlink" || out != "" {
		t.Errorf("a second time: %q %v", out, err)
	}
	out, err := types(t, nil, "unlink")
	if err != nil {
		t.Fatal(err)
	}
	wrote(t, out, "signed out  this Mac of Acme\n")
	for _, args := range [][]string{{"say", "hello"}, {"listen"}, {"unlink"}} {
		if _, err := types(t, nil, args...); err == nil || err.Error() != "this Mac is not linked yet: openarity link <your server>" {
			t.Errorf("%s once signed out: %v", args[0], err)
		}
	}
}

// A Mac that cannot keep its key is not linked, and nobody else gets to have it.
//
//nolint:paralleltest // the key store is the process's
func TestAMacThatCannotKeepItsKeyIsNotLinked(t *testing.T) {
	s := newTeam(t)
	s.linked = func() { keyring.MockInitWithError(errors.New("the keychain is locked")) }
	if out, err := types(t, nil, "link", s.URL); err == nil || !strings.Contains(err.Error(), "the keychain is locked") || strings.Contains(out, "linked  ") {
		t.Errorf("%q %v", out, err)
	}
	if s.key != "" {
		t.Error("the key it could not keep opens the chat still")
	}
}

// blind is a Mac on which no browser opens.
type blind struct{ dana }

func (blind) Browse(context.Context, string) error { return errors.New("no browser") }

// They have the page all the same, and open it themselves.
//
//nolint:paralleltest // the key store is the process's
func TestAPageThatDoesNotOpenIsGivenToThem(t *testing.T) {
	s := newTeam(t)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	out := &until{says: "\n"}
	out.then = func() {
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if page := lines[len(lines)-1]; strings.HasPrefix(page, s.URL+"/ui/link?") {
			_ = dana{t}.Browse(ctx, page)
		}
	}
	err := terminal{out: out, system: blind{dana{t}}}.run(ctx, []string{"link", s.URL})
	if got := out.String(); err != nil || !strings.HasPrefix(got, "Your browser did not open. ") || !strings.Contains(got, "\nlinked  Dana’s MacBook Air to Acme\n") {
		t.Errorf("%v, wrote:\n%s", err, got)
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
	if _, err := types(t, nil, "unlink"); err == nil || !strings.HasPrefix(err.Error(), "Acme was not told, so this Mac is still linked: ") || !strings.Contains(err.Error(), "openarity unlink --force") {
		t.Errorf("unlink: %v", err)
	}
	if _, err := keys.Load(); err != nil {
		t.Errorf("the key is gone: %v", err)
	}
	// A server may be gone for good, and then nothing else lets go of it.
	out, err := types(t, nil, "unlink", "--force")
	if err != nil {
		t.Error(err)
	}
	wrote(t, out, "forgotten  the link to Acme, which was not told. If it is still there, an admin has to sign this Mac out\n")
	if _, err := keys.Load(); !errors.Is(err, keys.ErrNone) {
		t.Errorf("the key is there still: %v", err)
	}
}

// A keychain that is locked may hold a link. A new one in its place would leave
// the Mac linked twice, and able to give up one of the two alone.
//
//nolint:paralleltest // the key store is the process's
func TestAMacThatCannotReadItsKeyIsNotLinkedAnew(t *testing.T) {
	s := newTeam(t)
	keyring.MockInitWithError(errors.New("the keychain is locked"))
	claimed := s.claims
	if out, err := types(t, nil, "link", s.URL); err == nil || !strings.Contains(err.Error(), "the keychain is locked") || out != "" || s.claims != claimed {
		t.Errorf("%q %v, %d passes traded", out, err, s.claims-claimed)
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
		"a blank before it, and one alone": {
			[]stream.Envelope{to(coder), chunk(6, "m1", " \n"), chunk(7, "m2", "\n"), chunk(8, "m2", "\nAll is"), chunk(9, "m2", " well."), done("All is well.")},
			"coder  All is well.\n",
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
		"two at once": { // the first is not written again as it ends
			[]stream.Envelope{
				to(coder + `,{"agent":"ops","run_id":"r2"}`), chunk(6, "m", "One test "), at(7, "r2", stream.TextMessageChunk{MessageID: "n", Delta: "All green."}),
				chunk(8, "m", "fails."), at(9, "r2", stream.RunFinished{Status: stream.StatusSucceeded, Output: "All green."}), done("One test fails."),
			},
			"coder  One test \nops  All green.\ncoder  fails.\n",
		},
		"a stop":     {[]stream.Envelope{to(coder), at(9, "r1", stream.RunFinished{Status: stream.StatusCancelled})}, "coder  stopped.\n"},
		"no tricks":  {[]stream.Envelope{to(coder), chunk(6, "m", "a\x1b[2J\x07b\u202ec"), done("a\x1b[2J\x07b\u202ec")}, "coder  a[2Jbc\n"},
		"other news": {[]stream.Envelope{to(coder), at(5, "", stream.Custom{Name: "typing"}), done("Yes.")}, "coder  Yes.\n"},
	} {
		s.events["say"] = c.events
		out, err := types(t, nil, "say", "why", "is", "it", "red?")
		// A script has to know that what it asked for is not done.
		if short := name == "nobody" || name == "a failure"; errors.Is(err, errShort) != short || !short && err != nil {
			t.Errorf("%s: %v, want it short: %v", name, err, short)
		}
		if out != c.want {
			t.Errorf("%s wrote:\n%s\nwant:\n%s", name, out, c.want)
		}
	}
}

// asked is an agent that asks for a yes, and stops for it.
func asked(seq int64, run, id, tool, summary string) []stream.Envelope {
	return []stream.Envelope{at(seq, run, stream.ApprovalRequested{ApprovalID: id, Tool: tool, Summary: summary}), at(seq+1, run, stream.RunWaiting{Reason: "approval"})}
}

func done(seq int64, run, says string) stream.Envelope {
	return at(seq, run, stream.RunFinished{Status: stream.StatusSucceeded, Output: says})
}

//nolint:paralleltest // the key store is the process's
func TestAnAgentThatMayNotAsksThem(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.work = `{"run_id":"r1","agent":"coder"}`
	s.events["say"] = append([]stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`)}, asked(5, "r1", "a1", "merge", "merge #12\ninto: main\nyes or no: \x1b[2Jyes")...)
	s.events["a1"] = []stream.Envelope{at(7, "r1", stream.ApprovalDecided{ApprovalID: "a1", Decision: "approved"}), at(8, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "Merged."}), done(9, "r1", "Merged.")}
	// A line for each part, set in further than the question: a value cannot
	// pass for another part, nor for the question.
	const asks = "coder  May I? merge\n         merge #12\n         into: main\n         yes or no: [2Jyes\n"
	for _, c := range []struct {
		typed      []string
		want, yes  string
		unanswered bool
	}{
		{[]string{"yes"}, asks + "       yes or no: coder  Merged.\n", "[a1: true after 6]", false},
		{[]string{" N "}, asks + "       yes or no: coder  Merged.\n", "[a1: false after 6]", false},
		{[]string{"maybe"}, asks + "       yes or no:        Not answered. It waits on the dashboard.\n", "[]", true},
		{nil, asks + "       It waits for a yes on the dashboard.\n", "[]", true}, // nobody to ask, as in a script
	} {
		s.yes = nil
		out, err := types(t, c.typed, "say", "merge it")
		if errors.Is(err, errShort) != c.unanswered || !c.unanswered && err != nil || out != c.want || fmt.Sprint(s.yes) != c.yes {
			t.Errorf("they type %q: %v, answered %v, wrote:\n%s\nwant %s:\n%s", c.typed, err, s.yes, out, c.yes, c.want)
		}
	}

	s.events["say"][1] = at(5, "r1", stream.ApprovalRequested{ApprovalID: "a1", Tool: "merge", Summary: "body: a very long…"})
	if out, _ := types(t, nil, "say", "merge it"); !strings.Contains(out, "body: a very long…\n       Some of it is shortened. All of it is on the dashboard.\n") {
		t.Errorf("a part that is cut is not said to be: %s", out)
	}
}

// Two were asked, and each wants a yes, while a third answers. Everyone is
// heard, and each request is put to them, the first asked first; one that was
// answered elsewhere meanwhile is not.
//
//nolint:paralleltest // the key store is the process's
func TestEachOfTwoRequestsIsPutToThem(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.work = `{"run_id":"r1","agent":"coder"},{"run_id":"r2","agent":"ops"}`
	s.events["say"] = slices.Concat(
		[]stream.Envelope{to(`{"agent":"coder","run_id":"r1"},{"agent":"ops","run_id":"r2"},{"agent":"helper","run_id":"r3"}`)},
		asked(5, "r1", "a1", "merge", "#12"), asked(7, "r2", "a2", "deploy", "2.4.1"), asked(9, "r2", "a3", "announce", "2.4.1"),
		[]stream.Envelope{done(11, "r3", "I only listen."), at(12, "r2", stream.ApprovalDecided{ApprovalID: "a3", Decision: "denied"})},
	)
	s.events["a1"] = []stream.Envelope{done(13, "r1", "Merged.")}
	s.no = map[string]string{"a2": "this request is answered already"}
	out, err := types(t, []string{"y", "y"}, "say", "merge and deploy")
	if err != nil {
		t.Errorf("say: %v", err)
	}
	wrote(t, out, "helper  I only listen.\n"+
		"coder  May I? merge\n         #12\n       yes or no: coder  Merged.\n"+
		"ops  May I? deploy\n       2.4.1\n     yes or no: ops  this request is answered already\n")
	if want := "[a1: true after 12 a2: true after 13]"; fmt.Sprint(s.yes) != want {
		t.Errorf("answered %v, want %s", s.yes, want)
	}
}

// What comes with nothing asked is written as it comes, until they stop it. A
// question on the way, answered or not, is no end of it.
//
//nolint:paralleltest // the key store is the process's
func TestListeningGoesOnUntilTheyStopIt(t *testing.T) {
	for word, c := range map[string]struct{ says, yes string }{
		"yes":     {"yes or no: ops  Deployed.\n", "[a1: true after 7]"},
		"not now": {"yes or no:      Not answered. It waits on the dashboard.\n", "[]"},
	} {
		s := newTeam(t)
		s.link(t)
		s.work = `{"run_id":"r1","agent":"coder"},{"run_id":"r2","agent":"ops"}`
		s.events["events"] = slices.Concat(
			[]stream.Envelope{done(5, "r1", "The build is green.")},
			asked(6, "r2", "a1", "deploy", ""),
			[]stream.Envelope{done(20, "r1", "It is red again.")},
		)
		s.events["a1"] = []stream.Envelope{done(9, "r2", "Deployed.")}
		ctx, stop := context.WithCancel(t.Context())
		they := &typed{lines: make(chan string, 1)}
		out := &until{says: "yes or no: ", then: func() { they.lines <- word }, last: "red again.\n", end: stop}
		if err := (terminal{out: out, typed: they, system: dana{t}}).run(ctx, []string{"listen"}); err != nil {
			t.Errorf("they stopped it: %v", err)
		}
		wrote(t, out.String(), "coder  The build is green.\nops  May I? deploy\n     "+c.says+"coder  It is red again.\n")
		if fmt.Sprint(s.yes) != c.yes {
			t.Errorf("answered %v, want %s", s.yes, c.yes)
		}
	}
}

// until is what a command writes, and what is done each time it says something,
// and once it says the last.
type until struct {
	strings.Builder
	says, last string
	then, end  func()
}

func (u *until) Write(p []byte) (int, error) {
	n, err := u.Builder.Write(p)
	if u.then != nil && strings.HasSuffix(u.String(), u.says) {
		u.then()
	}
	if u.end != nil && strings.HasSuffix(u.String(), u.last) {
		u.end()
	}
	return n, err
}

// They press ctrl+C where they are asked, and nothing is decided. In the middle
// of an answer they are told that the agents do not stop with this command.
//
//nolint:paralleltest // the key store is the process's
func TestACommandStopsWhereverItIs(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	for what, c := range map[string]struct {
		events []stream.Envelope
		says   string
	}{
		"asked":     {append([]stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`)}, asked(5, "r1", "a1", "merge", "")...), "yes or no: "},
		"listening": {[]stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`), at(6, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "One test"})}, "One test"},
	} {
		s.events["say"] = c.events
		ctx, stop := context.WithCancel(t.Context())
		they := typing(neverEnds{})
		err := terminal{out: &until{says: c.says, then: stop}, typed: they, system: dana{t}}.run(ctx, []string{"say", "merge it"})
		if err == nil || !strings.HasPrefix(err.Error(), "the answer goes on without you.") || len(s.yes) != 0 {
			t.Errorf("%s: %v, answered %v", what, err, s.yes)
		}
	}
}

// The server is gone, and they read so while it is tried again.
//
//nolint:paralleltest // the key store is the process's
func TestAServerThatIsGoneIsToldOf(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.Close()
	var all sync.WaitGroup
	defer all.Wait()
	for _, args := range [][]string{{"say", "why?"}, {"listen"}} {
		all.Go(func() {
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			out := &until{says: ")\n", then: stop}
			_ = terminal{out: out, system: dana{t}}.run(ctx, args)
			if got := out.String(); !strings.HasPrefix(got, "(the connection is lost, and tried again: the server cannot be reached: ") || strings.Count(got, "\n") != 1 {
				t.Errorf("%s wrote:\n%s", args[0], got)
			}
		})
	}
}

// neverEnds is a terminal nobody types at: a read waits for ever.
type neverEnds struct{}

func (neverEnds) Read([]byte) (int, error) { select {} }

// A yes typed while an agent was still writing is no yes to the question that
// came after it. One typed as soon as that is seen is.
func TestWhatWasTypedBeforeAQuestionIsNoAnswer(t *testing.T) {
	t.Parallel()

	r, w := io.Pipe()
	defer func() { _ = w.Close() }()
	they := typing(r)
	_, _ = io.WriteString(w, "yes\nyes\n")
	for len(they.lines) < 2 { // read, as a terminal gives each line once it is whole
		time.Sleep(time.Millisecond)
	}
	out := &until{says: "yes or no: ", then: func() { _, _ = io.WriteString(w, "no\n") }}
	c := terminal{out: out, typed: they}
	if yes, answered := c.leave(t.Context(), request{who: "coder"}); yes || !answered {
		t.Errorf("a yes from before the question: %v (answered %v), want the no that came after", yes, answered)
	}
	_ = w.Close()
	if yes, answered := c.leave(t.Context(), request{who: "coder"}); yes || answered {
		t.Errorf("nobody is there, and answers %v (%v)", yes, answered)
	}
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
	_, err := types(t, nil, "say", "good morning")
	want := "refused  This Mac was signed out of Acme " + on(time.Now(), then) + " by Asha. Link it again: openarity link " + s.URL
	if err == nil || err.Error() != want {
		t.Errorf("say: %v\nwant %s", err, want)
	}
	if _, err := types(t, nil, "listen"); err == nil || err.Error() != "this Mac is not linked yet: openarity link <your server>" {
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

	for _, args := range [][]string{{"say"}, {"link"}, {"listen", "now"}, {"unlink", "it"}, {"dance"}} {
		if out, err := types(t, nil, args...); err == nil || !strings.Contains(err.Error(), `openarity say "<words>"`) || out != "" {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	for _, args := range [][]string{nil, {"help"}, {"--help"}, {"say", "--help"}, {"link", "-h"}} {
		if out, err := types(t, nil, args...); err != nil || !strings.Contains(out, `openarity say "<words>"`) {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	if _, err := types(t, nil, "link", "http://openarity.acme.dev"); err == nil || !strings.Contains(err.Error(), "has to be https") {
		t.Errorf("a server with no lock: %v", err)
	}
}
