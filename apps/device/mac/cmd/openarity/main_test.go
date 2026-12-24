package main

import (
	"bufio"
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

// team is a server with a team's agents: it links whoever comes, and has one
// chat, which every stream gives from where it was heard.
type team struct {
	*httptest.Server
	bots   string
	key    string            // the one key that opens anything
	out    string            // what a key that opens nothing is told
	claims int               // the passes that were traded
	linked func()            // done as one is
	work   string            // whose each run is that is at work
	chat   []stream.Envelope // what happened in it
	// after is what an answer to each request brings, by its id, and no is why
	// one is refused, with its status.
	after map[string][]stream.Envelope
	no    map[string]refusal
	said  []string // what was said, each time it was
	yes   []string // each answer to a request, and what was heard by then
	from  []string // the last event heard, each time it is listened to
}

type refusal struct {
	status int
	why    string
}

func newTeam(t *testing.T) *team {
	t.Helper()
	keyring.MockInit()
	s := &team{key: "oad_key", bots: `{"agent":"Helper","word":null},{"agent":"coder","word":"Coder"},{"agent":"research","word":"Research"}`}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /device/claim", func(w http.ResponseWriter, _ *http.Request) {
		if s.claims++; s.linked != nil {
			s.linked()
		}
		_ = json.NewEncoder(w).Encode(agents.Linked{ID: "d1", Name: "Dana’s MacBook Air", Team: "Acme", Key: s.key})
	})
	mux.HandleFunc("GET /device", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"name":"Dana’s MacBook Air","person":"dana@acme.dev","team":{"name":"Acme"},"bots":[`+s.bots+`]}`)
	})
	mux.HandleFunc("DELETE /device", func(w http.ResponseWriter, _ *http.Request) { s.key = ""; w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("POST /device/say", func(w http.ResponseWriter, r *http.Request) {
		var a struct{ Key, Text string }
		_ = json.NewDecoder(r.Body).Decode(&a)
		s.said = append(s.said, a.Key+": "+a.Text)
		s.stream(t, w, 0, true)
	})
	mux.HandleFunc("POST /device/approvals/{id}", func(w http.ResponseWriter, r *http.Request) {
		var a struct{ Approve bool }
		_ = json.NewDecoder(r.Body).Decode(&a)
		id, heard := r.PathValue("id"), seq(r)
		s.yes = append(s.yes, fmt.Sprintf("%s: %v after %d", id, a.Approve, heard))
		if no, ok := s.no[id]; ok {
			http.Error(w, no.why, no.status)
			return
		}
		// Once: the same answer again brings nothing new.
		s.chat = append(s.chat, s.after[id]...)
		delete(s.after, id)
		slices.SortStableFunc(s.chat, func(a, b stream.Envelope) int { return cmp.Compare(a.Seq, b.Seq) })
		s.stream(t, w, heard, true)
	})
	mux.HandleFunc("GET /device/events", func(w http.ResponseWriter, r *http.Request) {
		s.from = append(s.from, r.Header.Get("Last-Event-ID"))
		s.stream(t, w, seq(r), false)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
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

// seq is the last event a request says was heard.
func seq(r *http.Request) int64 {
	n, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	return n
}

// stream gives the chat from after an event on. It opens with whose each run
// is, and says that it is over where it is an answer. What comes with nothing
// asked never is.
func (s *team) stream(t *testing.T, w http.ResponseWriter, after int64, answer bool) {
	envs := []stream.Envelope{at(after, "", stream.Custom{Name: "at_work", Value: []byte(`{"runs":[` + s.work + `]}`)})}
	for _, env := range s.chat {
		if env.Seq > after {
			envs = append(envs, env)
		}
	}
	if answer {
		envs = append(envs, at(envs[len(envs)-1].Seq, "", stream.Custom{Name: "over"}))
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, env := range envs {
		kind, data, err := stream.Encode(env)
		if err != nil {
			t.Error(err)
		}
		_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", env.Seq, kind, data)
	}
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
		they, keys := hands()
		c.typed = they
		out.then = func() { keys <- answers[0] + "\n"; answers = answers[1:] }
	}
	err := c.run(t.Context(), args)
	return out.String(), err
}

// keyboard is what someone types: a read waits until there is something.
type keyboard chan string

func (k keyboard) Read(p []byte) (int, error) {
	s, ok := <-k
	if !ok {
		return 0, io.EOF
	}
	return copy(p, s), nil
}

// hands are someone at a terminal, which forgets what they typed as a real one
// does: all that was not read yet.
func hands() (*typed, keyboard) {
	k := make(keyboard, 100)
	return &typed{in: bufio.NewReader(k), flush: func() {
		for len(k) > 0 {
			<-k
		}
	}}, k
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
		s.chat = c.events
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

// asks is a request for a yes, and stands is that its agent stands still for it.
func asks(seq int64, run, id, tool, summary string) stream.Envelope {
	return at(seq, run, stream.ApprovalRequested{ApprovalID: id, Tool: tool, Summary: summary})
}

func stands(seq int64, run string) stream.Envelope {
	return at(seq, run, stream.RunWaiting{Reason: "approval"})
}

func done(seq int64, run, says string) stream.Envelope {
	return at(seq, run, stream.RunFinished{Status: stream.StatusSucceeded, Output: says})
}

//nolint:paralleltest // the key store is the process's
func TestAnAgentThatMayNotAsksThem(t *testing.T) {
	// A line for each part, set in further than the question: a value cannot
	// pass for another part, nor for the question.
	const question = "coder  May I? merge\n         merge #12\n         into: main\n         yes or no: [2Jyes\n"
	for _, c := range []struct {
		typed      []string
		want, yes  string
		unanswered bool
	}{
		{[]string{"yes"}, question + "       yes or no: coder  Merged.\n", "[a1: true after 6]", false},
		{[]string{" N "}, question + "       yes or no: coder  Merged.\n", "[a1: false after 6]", false},
		{[]string{"maybe"}, question + "       yes or no:        Not answered. It waits on the dashboard.\n", "[]", true},
		{nil, question + "       It waits for a yes on the dashboard.\n", "[]", true}, // nobody to ask, as in a script
	} {
		s := newTeam(t)
		s.link(t)
		s.chat = []stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`), asks(5, "r1", "a1", "merge", "merge #12\ninto: main\nyes or no: \x1b[2Jyes"), stands(6, "r1")}
		s.work = `{"run_id":"r1","agent":"coder"}`
		s.after = map[string][]stream.Envelope{"a1": {
			at(7, "r1", stream.ApprovalDecided{ApprovalID: "a1", Decision: "approved"}), at(8, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "Merged."}), done(9, "r1", "Merged."),
		}}
		out, err := types(t, c.typed, "say", "merge it")
		if errors.Is(err, errShort) != c.unanswered || !c.unanswered && err != nil || out != c.want || fmt.Sprint(s.yes) != c.yes {
			t.Errorf("they type %q: %v, answered %v, wrote:\n%s\nwant %s:\n%s", c.typed, err, s.yes, out, c.yes, c.want)
		}
		for _, again := range s.said { // the rest is asked for, and nothing new is said
			if again != s.said[0] {
				t.Errorf("said %q, want one thing under one key", s.said)
			}
		}
	}
}

// What a server writes for what is too long to show says how long it is. The
// person learns that it is not all there is.
func TestAPartThatIsCutIsSaidToBe(t *testing.T) {
	t.Parallel()

	for summary, cut := range map[string]bool{
		"to: lee@acme.dev\nbody: 318 characters":   true,
		"to: [3 items]":                            true,
		"options: {1 field}":                       true,
		"body: a very long…":                       true,
		"arguments: 12 bytes, not an object":       true,
		"version: 2.4.1\nnotes: 3 characters wide": true, // needless, and harmless
		"version: 2.4.1\ncount: 12":                false,
		"":                                         false,
	} {
		out := &strings.Builder{}
		terminal{out: out}.leave(t.Context(), request{who: "coder", ApprovalRequested: stream.ApprovalRequested{Tool: "send", Summary: summary}})
		if got := strings.Contains(out.String(), "Some of it is shortened. All of it is on the dashboard.\n"); got != cut {
			t.Errorf("%q is said to be shortened: %v, want %v", summary, got, cut)
		}
	}
}

// Two were asked, and want a yes, one of them for two things, while a third
// answers. Each request is put to them as its agent stands still for it, one
// that was answered elsewhere is not, and everyone is heard to the end.
//
//nolint:paralleltest // the key store is the process's
func TestEachRequestIsPutToThem(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	s.work = `{"run_id":"r1","agent":"coder"},{"run_id":"r2","agent":"ops"},{"run_id":"r3","agent":"helper"}`
	s.chat = []stream.Envelope{
		to(`{"agent":"coder","run_id":"r1"},{"agent":"ops","run_id":"r2"},{"agent":"helper","run_id":"r3"}`),
		asks(5, "r1", "a1", "merge", "#12"), stands(6, "r1"),
		asks(7, "r2", "a2", "announce", "2.4.1"), asks(8, "r2", "a3", "deploy", "2.4.1"), asks(9, "r2", "a4", "tag", "v2.4.1"),
		at(10, "r2", stream.ApprovalDecided{ApprovalID: "a2", Decision: "denied"}), stands(11, "r2"),
		done(12, "r3", "I only listen."),
	}
	s.after = map[string][]stream.Envelope{"a1": {done(14, "r1", "Merged.")}, "a4": {done(15, "r2", "Deployed.")}}
	out, err := types(t, []string{"y", "y", "y"}, "say", "merge and deploy")
	if err != nil {
		t.Errorf("say: %v", err)
	}
	wrote(t, out, "coder  May I? merge\n         #12\n       yes or no: "+
		"ops  May I? deploy\n       2.4.1\n     yes or no: "+
		"helper  I only listen.\ncoder  Merged.\n"+
		"ops  May I? tag\n       v2.4.1\n     yes or no: ops  Deployed.\n")
	if want := "[a1: true after 6 a3: true after 11 a4: true after 14 a1: true after 15]"; fmt.Sprint(s.yes) != want {
		t.Errorf("answered %v, want %s: each once, and the first again for the rest", s.yes, want)
	}
}

// An agent has another do something in the background, and goes on. That one
// needs a yes: it is asked for at once, though the answer is not over, and not
// when the request has run out.
//
//nolint:paralleltest // the key store is the process's
func TestAnAgentInTheBackgroundAsksThemAtOnce(t *testing.T) {
	const question = "shipper  May I? ship\n           2.4.1\n         "
	prompted := at(7, "r1", stream.Custom{Name: "approval_prompted", Value: []byte(`{"approval_id":"a1","agent":"shipper"}`)})
	for name, c := range map[string]struct {
		typed []string
		no    refusal
		want  string
		short bool
	}{
		"yes":        {[]string{"yes"}, refusal{}, question + "yes or no: coder  Meanwhile, the notes.\ncoder  It is out.\n", false},
		"over first": {[]string{"yes"}, refusal{}, "coder  Meanwhile, the notes.\n" + question + "yes or no: coder  It is out.\n", false},
		"no answer":  {[]string{""}, refusal{}, question + "yes or no:          Not answered. It waits on the dashboard.\ncoder  Meanwhile, the notes.\n", true},
		"a script":   {nil, refusal{}, question + "It waits for a yes on the dashboard.\ncoder  Meanwhile, the notes.\n", true},
		"may not": {
			[]string{"yes"},
			refusal{http.StatusForbidden, "this one waits for an approver, who answers it on the dashboard"},
			question + "yes or no: shipper  this one waits for an approver, who answers it on the dashboard\ncoder  Meanwhile, the notes.\n", true,
		},
		"too late": {
			[]string{"yes"},
			refusal{http.StatusConflict, "this request expired before it was answered"},
			question + "yes or no: shipper  this request expired before it was answered\ncoder  Meanwhile, the notes.\n", true,
		},
	} {
		s := newTeam(t)
		s.link(t)
		s.chat = []stream.Envelope{
			to(`{"agent":"coder","run_id":"r1"}`), at(5, "p1", stream.RunStarted{Agent: "shipper", ParentRunID: "r1"}), asks(6, "p1", "a1", "ship", "2.4.1"),
			prompted, at(8, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "Meanwhile, the notes."}),
		}
		if name == "over first" { // the answer ended before it said that they are asked
			s.chat = slices.DeleteFunc(s.chat, func(e stream.Envelope) bool { return e.Seq == prompted.Seq })
		}
		s.work = `{"run_id":"r1","agent":"coder"},{"run_id":"p1","agent":"shipper","parent_run_id":"r1"}`
		s.after = map[string][]stream.Envelope{"a1": {done(10, "r1", "It is out.")}}
		if c.no.status != 0 {
			s.no = map[string]refusal{"a1": c.no}
		}
		out, err := types(t, c.typed, "say", "ship it")
		if errors.Is(err, errShort) != c.short || !c.short && err != nil {
			t.Errorf("%s: %v, want it short: %v", name, err, c.short)
		}
		if out != c.want {
			t.Errorf("%s wrote:\n%s\nwant:\n%s", name, out, c.want)
		}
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
		s.chat = []stream.Envelope{done(5, "r1", "The build is green."), asks(6, "r2", "a1", "deploy", ""), stands(7, "r2"), done(20, "r1", "It is red again.")}
		s.after = map[string][]stream.Envelope{"a1": {done(9, "r2", "Deployed.")}}
		ctx, stop := context.WithCancel(t.Context())
		they, keys := hands()
		out := &until{says: "yes or no: ", then: func() { keys <- word + "\n" }, last: "red again.\n", end: stop}
		if err := (terminal{out: out, typed: they, system: dana{t}}).run(ctx, []string{"listen"}); err != nil {
			t.Errorf("they stopped it: %v", err)
		}
		wrote(t, out.String(), "coder  The build is green.\nops  May I? deploy\n     "+c.says+"coder  It is red again.\n")
		if fmt.Sprint(s.yes) != c.yes {
			t.Errorf("answered %v, want %s", s.yes, c.yes)
		}
		// From now on, and not all that was ever said there.
		if len(s.from) == 0 || s.from[0] != "" {
			t.Errorf("listened from %q, want what is new", s.from)
		}
	}
}

// This Mac was asleep, and hears of the night: a request that waits for nobody
// any more is told of, and holds nothing up. One with time left is asked.
//
//nolint:paralleltest // the key store is the process's
func TestARequestWhoseTimeIsOverIsOnlyToldOf(t *testing.T) {
	const question = "coder  May I? merge\n       yes or no: "
	for left, want := range map[time.Duration]string{
		-time.Second: "coder  asked for a yes to merge. The time to answer is over: what became of it is on the dashboard.\n",
		time.Hour:    question + "coder  Merged.\n",
	} {
		s := newTeam(t)
		s.link(t)
		s.chat = []stream.Envelope{
			to(`{"agent":"coder","run_id":"r1"}`),
			at(5, "r1", stream.ApprovalRequested{ApprovalID: "a1", Tool: "merge", ExpiresAt: time.Now().Add(left)}), stands(6, "r1"),
		}
		s.work = `{"run_id":"r1","agent":"coder"}`
		s.after = map[string][]stream.Envelope{"a1": {done(9, "r1", "Merged.")}}
		out, err := types(t, []string{"yes"}, "say", "merge it")
		if errors.Is(err, errShort) != (left < 0) || left > 0 && err != nil {
			t.Errorf("%v left: %v", left, err)
		}
		wrote(t, out, want)
	}
}

// An agent that was stopped waits for nothing more, and one that asked before
// they began to listen is not known here. Neither is put to them, and the chat
// is heard on, on the same stream.
//
//nolint:paralleltest // the key store is the process's
func TestARequestNobodyWaitsForIsNotPutToThem(t *testing.T) {
	stopped := at(7, "r1", stream.RunFinished{Status: stream.StatusCancelled})
	for name, c := range map[string]struct {
		chat []stream.Envelope
		want string
		on   int // how many streams it is heard on
	}{
		"its agent was stopped": {
			[]stream.Envelope{asks(6, "r1", "a1", "merge", ""), stopped, asks(8, "r2", "a2", "deploy", ""), stands(9, "r2")},
			"coder  stopped.\nops  May I? deploy\n     yes or no:      Not answered. It waits on the dashboard.\n", 2,
		},
		"it was asked before": {[]stream.Envelope{stands(7, "r1"), stands(9, "r2")}, "", 1},
	} {
		s := newTeam(t)
		s.link(t)
		s.work = `{"run_id":"r1","agent":"coder"},{"run_id":"r2","agent":"ops"}`
		s.chat = append(slices.Clone(c.chat), done(20, "r2", "All is well."))
		ctx, stop := context.WithCancel(t.Context())
		they, keys := hands()
		out := &until{says: "yes or no: ", then: func() { keys <- "\n" }, last: "All is well.\n", end: stop}
		if err := (terminal{out: out, typed: they, system: dana{t}}).run(ctx, []string{"listen"}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		wrote(t, out.String(), c.want+"ops  All is well.\n")
		if len(s.from) != c.on {
			t.Errorf("%s: heard on %d streams, want %d", name, len(s.from), c.on)
		}
	}

	// Nor when the answer is over with it.
	s := newTeam(t)
	s.link(t)
	s.chat = []stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`), asks(6, "r1", "a1", "merge", ""), stopped}
	if out, err := types(t, []string{"yes"}, "say", "merge it"); err != nil || out != "coder  stopped.\n" || len(s.yes) != 0 {
		t.Errorf("%v, answered %v, wrote:\n%s", err, s.yes, out)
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
		chat []stream.Envelope
		says string
	}{
		"asked":     {[]stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`), asks(5, "r1", "a1", "merge", ""), stands(6, "r1")}, "yes or no: "},
		"listening": {[]stream.Envelope{to(`{"agent":"coder","run_id":"r1"}`), at(6, "r1", stream.TextMessageChunk{MessageID: "m", Delta: "One test"})}, "One test"},
	} {
		s.chat = c.chat
		ctx, stop := context.WithCancel(t.Context())
		they, _ := hands() // and nobody types
		out := &until{says: c.says, then: stop}
		err := terminal{out: out, typed: they, system: dana{t}}.run(ctx, []string{"say", "merge it"})
		if err == nil || !strings.HasPrefix(err.Error(), "the answer goes on without you.") || len(s.yes) != 0 || strings.Contains(out.String(), "Not answered") {
			t.Errorf("%s: %v, answered %v, wrote:\n%s", what, err, s.yes, out)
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

// A yes typed while an agent was still writing is no yes to the question that
// came after it, however many there were, nor is one that was pasted with the
// answer to another question. One typed as soon as the question is seen is.
func TestWhatWasTypedBeforeAQuestionIsNoAnswer(t *testing.T) {
	t.Parallel()

	they, keys := hands()
	for range 90 {
		keys <- "yes\n"
	}
	next := "no\nyes\nyes\n"
	out := &until{says: "yes or no: ", then: func() { keys <- next }}
	c := terminal{out: out, typed: they}
	if yes, answered := c.leave(t.Context(), request{who: "coder"}); yes || !answered {
		t.Errorf("a yes from before the question: %v (answered %v), want the no that came after", yes, answered)
	}
	next = "no\n"
	if yes, answered := c.leave(t.Context(), request{who: "coder"}); yes || !answered {
		t.Errorf("a yes pasted with another answer: %v (answered %v), want the no that came after", yes, answered)
	}
	// They end the input, with ctrl+D: nobody is there any more.
	out.then = func() { close(keys) }
	if yes, answered := c.leave(t.Context(), request{who: "coder"}); yes || answered || !strings.HasSuffix(out.String(), "yes or no: \n       Not answered. It waits on the dashboard.\n") {
		t.Errorf("nobody is there, and answers %v (%v), wrote:\n%s", yes, answered, out)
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

// Further on it is a word like any other.
//
//nolint:paralleltest // the key store is the process's
func TestAWordForHelpInWhatTheySayIsSaid(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	if out, err := types(t, nil, "say", "what", "does", "ls", "-h", "do"); err != nil || out != "" || len(s.said) != 1 || !strings.HasSuffix(s.said[0], ": what does ls -h do") {
		t.Errorf("%q %v, said %q", out, err, s.said)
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
