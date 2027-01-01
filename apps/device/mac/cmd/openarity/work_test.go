package main

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	view "github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/shell"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// atMac is Dana with apps that hands can work.
type atMac struct {
	dana
	on act.Computer
}

func (atMac) Allowed() bool                   { return true }
func (d atMac) Hands() (act.Computer, func()) { return d.on, func() {} }

// talk is a terminal whose person does something once it shows a text. Each is waited
// for in turn.
type talk struct {
	mu   sync.Mutex
	all  strings.Builder
	from int
	turn []then
}

type then struct {
	shows string
	do    func()
}

func (w *talk) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.all.Write(p)
	for len(w.turn) > 0 {
		at := strings.Index(w.all.String()[w.from:], w.turn[0].shows)
		if at < 0 {
			break
		}
		w.from += at + len(w.turn[0].shows)
		go w.turn[0].do()
		w.turn = w.turn[1:]
	}
	return n, err
}

func (w *talk) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.all.String()
}

func does(seq int64, step string) stream.Envelope {
	is, _ := json.Marshal(agents.Asked{DeviceID: "d1", Do: step})
	return at(seq, "r1", stream.Custom{Name: "device", Value: is})
}

// reads is how long they take for a question: nobody answers one sooner.
const reads = 450 * time.Millisecond

func notes() *pretend.Program {
	return &pretend.Program{App: act.App{Name: "Terminal"}, Draw: func() []view.Item {
		return []view.Item{{Kind: view.Window, Name: "zsh", Parent: -1, Enabled: true, W: 500, H: 300}}
	}}
}

// They were in their mail and come to the terminal to say what they want. It is done
// in the mail, behind the terminal, and they are asked for the app once, and before
// the mail goes out.
//
//nolint:paralleltest // the key store is the process's
func TestWorkIsDoneInTheAppTheyCameFrom(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // where it keeps what they chose
	s := newTeam(t)
	s.link(t)
	s.brings = []stream.Envelope{
		at(4, "", stream.Custom{Name: agents.Delivered, Value: []byte(`{"message_id":"m1","to":[{"agent":"coder","run_id":"r1"}]}`)}),
		at(5, "r1", stream.MessageConsumed{MessageIDs: []string{"m1"}}), at(6, "r1", stream.RunStarted{Agent: "coder"}),
		at(7, "r1", stream.TextMessageChunk{MessageID: "x", Delta: "On it."}),
		does(8, `press "Priya Nair"`), does(9, `press "Reply"`), does(10, `type "Message" "Friday works."`), does(11, `press "Send"`),
	}
	mail, own := pretend.NewMail(pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday work?"}), notes()
	on := pretend.New(own, &mail.Program)
	they, keys := hands()
	ctx, quit := context.WithTimeout(t.Context(), 20*time.Second)
	defer quit()
	out := &talk{}
	out.turn = []then{
		{"To end this: ctrl+C.\n", func() {
			on.Switch(&mail.Program)
			time.Sleep(500 * time.Millisecond) // it is looked where they are five times a second
			on.Switch(own)
			keys <- "Reply to Priya that Friday works\n"
		}},
		{"? Let agents use Mail?", func() { time.Sleep(reads); keys <- "yes\n" }},
		{"? “Friday works.” Send it to Priya Nair?", func() { time.Sleep(reads); keys <- "send it\n" }},
		{"has gone out to Priya Nair", quit},
	}
	if err := (terminal{out: out, typed: they, system: atMac{dana{t}, on}}).run(ctx, []string{"work"}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	on.Change(func() {
		if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday works."}}; !slices.Equal(mail.Sent, want) {
			t.Errorf("sent %+v, want %+v; it wrote:\n%s", mail.Sent, want, got)
		}
	})
	for _, want := range []string{"coder  On it.\n", "  ✓ Pressed “Reply”\n", "  ✓ Typed “Friday works.”\n", "    also: Everyone in the company: off\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is missing in:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "? Let agents use Mail?"); n != 1 {
		t.Errorf("asked %d times for the app", n)
	}
	if len(s.said) != 1 || !strings.HasSuffix(s.said[0], ": Reply to Priya that Friday works") {
		t.Errorf("said %q", s.said)
	}
}

//nolint:paralleltest // the key store is the process's
func TestWorkNeedsSomeoneAndTheLeaveOfMacOS(t *testing.T) {
	s := newTeam(t)
	s.link(t)
	if _, err := types(t, nil, "work"); err == nil || !strings.Contains(err.Error(), "start it in a terminal") {
		t.Errorf("with nobody there: %v", err)
	}
	they, _ := hands()
	if err := (terminal{out: &talk{}, typed: they, system: dana{t}}).run(t.Context(), []string{"work"}); err == nil || !strings.Contains(err.Error(), "macOS does not let") {
		t.Errorf("with no leave: %v", err)
	}
}

// Somebody signs this Mac out while they work. That ends it, and they are told why.
//
//nolint:paralleltest // the key store is the process's
func TestWorkEndsAsTheMacIsSignedOut(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s := newTeam(t)
	s.link(t)
	s.key, s.out = "", `{"signed_out_by":"Asha"}`
	they, _ := hands()
	err := terminal{out: &talk{}, typed: they, system: atMac{dana{t}, pretend.New(notes())}}.run(t.Context(), []string{"work"})
	if want := "This Mac was signed out of Acme by Asha. Link it again: openarity link " + s.URL; err == nil || err.Error() != want {
		t.Errorf("it ends with %v, want %s", err, want)
	}
	if _, err := keys.Load(); err == nil {
		t.Error("its key is kept")
	}
}

// faceOf is a terminal in place of a window, and what it wrote.
func faceOf(t *testing.T) (*face, *talk) {
	t.Helper()
	they, _ := hands()
	out := &talk{}
	return &face{t: terminal{out: out, typed: they, system: dana{t}}, quit: func() {}, wrote: map[int]int{}}, out
}

// A window shows all of it each time. A terminal writes what is new, once.
func TestWhatIsNewIsWrittenOnce(t *testing.T) {
	t.Parallel()
	f, out := faceOf(t)
	now := shell.Shows{Linked: &shell.Linked{Team: "Acme", Person: "Dana", Answers: "Just talk, and Max answers."}, Busy: true}
	show := func(all ...shell.Entry) { now.Talk = all; f.show(now) }
	said, says := shell.Entry{ID: 1, Kind: shell.Said, Text: "Reply"}, shell.Entry{ID: 2, Kind: shell.Agent, Who: "Max", Text: "On"}
	show(said, says)
	says.Text = "On it.\nWait."
	step := shell.Entry{ID: 4, Kind: shell.Step, Who: "Max", Text: "Pressed “Reply”"}
	show(said, says)
	show(said, says, shell.Entry{ID: 3, Kind: shell.Now, Text: "Presses “Reply”"})
	show(said, says, step)
	says.Text += " Done."
	show(said, says, step, shell.Entry{ID: 5, Kind: shell.Note, Title: "Agents may not use Slack", Text: "You said not now.", Do: shell.DoApp, Of: "Slack"})
	now.Busy, now.Lost, now.Kept = false, true, "And Kim"
	f.show(now)
	f.show(now)
	now.Kept = "And Lee"
	f.show(now)
	show(shell.Entry{ID: 6, Kind: shell.Note, Title: "Here is a.pdf", Text: "Mine.\n? “Hi.” Send it?"}, shell.Entry{ID: 7, Kind: shell.Note, Title: "Agents can’t use this Mac", Text: "It is switched off.", Do: shell.DoMay})
	want := `Just talk, and Max answers.
They may use this Mac for as long as this runs, and ask before anything is sent, deleted or paid for. What you type is about the app you were in before you came here. To stop everything: stop. To end this: ctrl+C.
Max  On it.
     Wait.
  ✓ Pressed “Reply”
Max   Done.
(Agents may not use Slack. You said not now. To let them: allow Slack)
(your team cannot be reached, and is tried again)
(“And Kim” reached nobody. To send it again: again)
(“And Lee” reached nobody. To send it again: again)
(Here is a.pdf. Mine.
 ? “Hi.” Send it?)
(Agents can’t use this Mac. It is switched off. To let them: allow)
`
	if got := out.String(); got != want {
		t.Errorf("it wrote:\n%s\nwant:\n%s", got, want)
	}
}

func TestAllThatGoesAlongStandsBesideTheQuestion(t *testing.T) {
	t.Parallel()
	f, out := faceOf(t)
	f.show(shell.Shows{Ask: &shell.Ask{ID: 1, Title: "“Dear Priya…” Send it?", Body: []shell.Part{{What: "to", Text: "priya@x.io,\nkim@x.io"}, {What: "file", Text: "a.pdf"}, {Text: "Dear Priya,\nto: \x1b[31mall@x.io"}}, Small: "Passwords are never read."}})
	f.show(shell.Shows{Ask: &shell.Ask{ID: 2, Title: "“Dear Kim…” Send it?", Again: true}})
	f.show(shell.Shows{})
	want := "? “Dear Priya…” Send it?\n    to: priya@x.io,\n        kim@x.io\n    file: a.pdf\n    | Dear Priya,\n    | to: [31mall@x.io\n    Passwords are never read.\n  yes, no, or what to change:\n" +
		"? It changed. “Dear Kim…” Send it?\n  yes, no, or what to change:\n(That is not asked any more.)\n"
	if got := out.String(); got != want {
		t.Errorf("it shows:\n%s\nwant:\n%s", got, want)
	}
}

// A line answers the question they had read as they began it.
func TestALineIsForWhatTheyHadRead(t *testing.T) {
	t.Parallel()
	f, _ := faceOf(t)
	began := time.Now()
	if ask, _ := f.saw(began); ask != 0 {
		t.Error("nothing was asked, and a line is an answer")
	}
	f.puts = []put{{1, began}, {2, began.Add(5 * time.Second)}}
	for after, want := range map[time.Duration]struct {
		ask int
		ms  int64
	}{-time.Second: {}, time.Second: {1, 1000}, 5500 * time.Millisecond: {1, 5500}, 7 * time.Second: {2, 2000}} {
		if ask, ms := f.saw(began.Add(after)); ask != want.ask || ms != want.ms {
			t.Errorf("a line that ended after %s is for %d, %d ms on show, want %v", after, ask, ms, want)
		}
	}
}

// Some words are for this app where it said that they are, and else for the agents.
//
//nolint:paralleltest // the key store is the process's
func TestWordsForTheAppItself(t *testing.T) {
	newTeam(t)
	f, out := faceOf(t)
	apps := make(chan shell.Shows, 100)
	on := shell.New(shell.Options{System: atMac{dana{t}, nil}, Hands: pretend.New(notes()), Show: func(now shell.Shows) { apps <- now; f.show(now) }})
	over := make(chan struct{})
	go func() { defer close(over); _ = on.Run(t.Context()) }()
	t.Cleanup(func() { <-over })
	<-apps // it is linked to nobody
	f.mu.Lock()
	f.was.Kept = "And Kim"
	f.mu.Unlock()
	told := make(chan struct{})
	out.turn = []then{{"(Link this computer to your team first.)", func() { close(told) }}}
	f.does(t.Context(), on, "Reply to Lee", time.Now()) // and is no "again", which would say nothing
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Errorf("their words went nowhere:\n%s", out)
	}
	f.does(t.Context(), on, "allow Slack", time.Now())
	f.mu.Lock()
	f.allow = []string{"Slack", ""}
	f.mu.Unlock()
	on.Do(t.Context(), shell.Does{Do: shell.DoMay})
	f.does(t.Context(), on, "Allow slack", time.Now())
	f.does(t.Context(), on, "allow", time.Now())
	for late := time.After(5 * time.Second); ; {
		select {
		case got := <-apps:
			if len(got.Apps) == 1 && got.Apps[0].Name == "Slack" && got.Apps[0].May && got.May {
				return
			}
		case <-late:
			t.Fatal("Slack and this Mac are not allowed")
		}
	}
}

// still is a terminal after ctrl+S, until it goes on.
type still struct {
	goesOn chan struct{}
	talk
}

func (s *still) Write(p []byte) (int, error) {
	<-s.goesOn
	return s.talk.Write(p)
}

func TestNobodyWaitsForATerminal(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		on := &still{goesOn: make(chan struct{})}
		p, began := newPaper(on), time.Now()
		for _, line := range []string{"one\n", "two\n", "three\n"} {
			if n, err := p.Write([]byte(line)); n != len(line) || err != nil {
				t.Errorf("%q is %d, %v", line, n, err)
			}
			synctest.Wait()
		}
		if took := time.Since(began); took != 0 || on.String() != "" {
			t.Errorf("it waited %s, and wrote %q", took, on)
		}
		go func() { time.Sleep(500 * time.Millisecond); close(on.goesOn) }()
		p.close()
		if got := on.String(); got != "one\ntwo\nthree\n" {
			t.Errorf("it wrote %q", got)
		}

		on = &still{goesOn: make(chan struct{})} // and this one never goes on
		p, began = newPaper(on), time.Now()
		_, _ = p.Write([]byte("one\n"))
		if p.close(); time.Since(began) > 2*time.Second {
			t.Errorf("it is over after %s", time.Since(began))
		}
		close(on.goesOn)
	})
}
