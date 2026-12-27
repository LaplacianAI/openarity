package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/sdk/stream"
)

// answersPriya is a whole job, written in one go, and what is said once it is done.
func answersPriya(r *run) {
	r.writes("a", "\n On it.")
	r.does(`press "Priya Nair"`, `press "Reply"`, `type "Message" "Friday works."`, `press "Send"`)
	if got := r.sees(); got.Problem == "" {
		r.writes("b", "Priya has ")
		r.writes("b", "your reply.")
		return
	}
	r.writes("b", "It did not go out.")
}

// They link their computer, say what they want, let agents use their mail, see each
// step, and say yes to the one that sends. All of it over a pipe, as a window has it.
//
//nolint:paralleltest // the key store is the process's
func TestAWholeJobFromAWindow(t *testing.T) {
	s := newTeam(t, answersPriya)
	mail := pretend.NewMail(pretend.Letter{From: "Priya Nair", Subject: "Friday", At: "10:12", Text: "Does Friday still work for you?"})
	in, does := io.Pipe()
	shows, out := io.Pipe()
	over := make(chan error, 1)
	go func() {
		over <- Serve(t.Context(), Options{System: &dana{}, Hands: pretend.New(&mail.Program), Called: "Mac", Folder: t.TempDir(), Version: "1"}, in, out)
	}()
	read, write := json.NewDecoder(shows), json.NewEncoder(does)
	until := func(what string, is func(Shows) bool) Shows {
		t.Helper()
		for {
			var now Shows
			if err := read.Decode(&now); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
			if is(now) {
				return now
			}
		}
	}
	do := func(d Does) {
		t.Helper()
		if err := write.Encode(d); err != nil {
			t.Fatal(err)
		}
	}
	if now := until("it begins", func(Shows) bool { return true }); now.Linked != nil || !now.May || !now.Allowed {
		t.Errorf("it begins with %+v", now)
	}
	do(Does{Do: DoLink, Text: s.URL})
	linked := until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Linked.Person != "" }).Linked
	if *linked != (Linked{Server: s.URL, Team: "Acme", Person: "Dana", Answers: "Just talk, and Max answers."}) {
		t.Errorf("it is linked to %+v", linked)
	}
	do(Does{Do: DoSay, Text: "Reply to Priya that Friday works"})
	ask := until("they are asked for the app", func(now Shows) bool { return now.Ask != nil }).Ask
	if ask.Title != "Let agents use Mail?" || ask.App != "Mail" || ask.Yes != "Allow Mail" || ask.No != "Not now" || !strings.HasPrefix(ask.Body[0].Text, "Max wants to work there.") {
		t.Errorf("asked %+v", ask)
	}
	do(Does{Do: DoAnswer, Ask: ask.ID, Yes: true, MS: 900})
	now := until("they are asked before it goes out", func(now Shows) bool { return now.Ask != nil && now.Ask.App == "" })
	if ask := now.Ask; ask.Title != "“Friday works.” Send it to Priya Nair?" || ask.Yes != "Send" || ask.No != "No" || !slices.Equal(ask.Body, []Part{{Text: "Everyone in the company: off"}}) || ask.Ring == nil {
		t.Errorf("asked %+v", ask)
	}
	if got := now.Apps; len(got) != 1 || got[0].Name != "Mail" || !got[0].May || got[0].Since != time.Now().Format(time.DateOnly) {
		t.Errorf("the apps are %+v", got)
	}
	do(Does{Do: DoAnswer, Ask: now.Ask.ID, Yes: true, MS: 900})
	now = until("it is done", func(now Shows) bool { return !now.Busy && says("Priya has your reply.")(now) })
	equal(t, "it shows", lines(now), []string{
		"said Reply to Priya that Friday works", "agent Max: On it.", "step Max: Pressed “Priya Nair, Friday, 10:12”", "step Max: Pressed “Reply”",
		"step Max: Typed “Friday works.”", "step Max: Pressed “Send”: “Friday works.” has gone out to Priya Nair", "agent Max: Priya has your reply.",
	})
	if len(mail.Sent) != 1 || now.Ask != nil {
		t.Errorf("sent %+v, and asked %+v", mail.Sent, now.Ask)
	}
	if e := now.Talk[3]; e.In != "Mail" || e.MS <= 0 || e.MS > 2000 {
		t.Errorf("a step is %+v", e)
	}
	_ = does.Close() // the window is gone
	if err := <-over; err != nil {
		t.Errorf("it ends with %v", err)
	}
}

//nolint:paralleltest // the key store is the process's
func TestAWindowThatMakesNoSenseIsAnError(t *testing.T) {
	keyring.MockInit()
	if err := Serve(t.Context(), Options{System: &dana{}, Hands: desk()}, strings.NewReader("{\"do\":\"say\"}\nhello"), io.Discard); err == nil {
		t.Error("nobody is told")
	}
}

// A button counts for what was on show for a while: what they pressed as it came up
// beneath their pointer was something else.
//
//nolint:paralleltest // the key store is the process's
func TestAPressIsForWhatTheySaw(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	ask := func() (answered chan act.Answer, changes chan act.Question) {
		answered, changes = make(chan act.Answer, 1), make(chan act.Question)
		go func() {
			if got, err := (person{a.Shell}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send", Holds: "Friday"}, changes); err == nil {
				answered <- got
			}
		}()
		return answered, changes
	}
	answered, changes := ask()
	first := a.asked("“Friday”")
	a.does(Does{Do: DoAnswer, Ask: first.ID, Yes: true, MS: 100}) // too soon
	changes <- act.Question{Text: "Send “Saturday”?", Yes: "Send", Holds: "Saturday"}
	second := a.asked("“Saturday”")
	if !second.Again || second.ID == first.ID {
		t.Errorf("it changed, and is shown as %+v", second)
	}
	a.does(Does{Do: DoAnswer, Ask: second.ID, Yes: true, MS: 100}) // they pressed for the first
	if got := <-answered; !got.Yes || got.Of.Holds != "Friday" {
		t.Errorf("a press as it changed is %+v, want one for what it was", got)
	}
	a.until("nobody is asked any more", func(now Shows) bool { return now.Ask == nil })
	a.does(Does{Do: DoAnswer, Ask: second.ID, Yes: true, MS: 900}) // a question that is over

	answered, changes = ask()
	a.asked("“Friday”")
	changes <- act.Question{Text: "Send “Saturday”?", Yes: "Send", Holds: "Saturday"}
	a.does(Does{Do: DoAnswer, Ask: a.asked("“Saturday”").ID, Yes: false, MS: 900})
	if got := <-answered; got.Yes || got.Of.Holds != "Saturday" {
		t.Errorf("a no a while later is %+v, want one for what it is", got)
	}
}

// The ring goes where the button does, and is gone behind another app. The question stays
// the same one, so a press on it counts at once.
//
//nolint:paralleltest // the key store is the process's
func TestARingFollowsItsButton(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	at := func(x, w float64) act.Question {
		return act.Question{Text: "Send “Friday”?", Yes: "Send", Item: screen.Item{Kind: screen.Button, X: x, Y: 10, W: w, H: w}}
	}
	changes := make(chan act.Question)
	go func() { _, _ = (person{a.Shell}).Ask(t.Context(), at(100, 20), changes) }()
	first := a.asked("“Friday”")
	if first.Ring == nil || *first.Ring != (Box{100, 10, 20, 20}) {
		t.Errorf("the ring is %+v", first.Ring)
	}
	changes <- at(300, 20)
	now := a.until("it moves", func(now Shows) bool { return now.Ask != nil && now.Ask.Ring != nil && now.Ask.Ring.X == 300 })
	changes <- at(300, 0)
	if gone := a.until("it is gone", func(now Shows) bool { return now.Ask != nil && now.Ask.Ring == nil }); gone.Ask.ID != first.ID || now.Ask.ID != first.ID || gone.Ask.Again {
		t.Errorf("it is another question: %+v", gone.Ask)
	}
}

// What they type goes to the question that was there as they began, and else to the
// agents. What is quick is done, and the question stands.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerCanBeTyped(t *testing.T) {
	for text, want := range map[string]act.Answer{"send it": {Yes: true}, "no": {}, "make it Saturday": {Said: "make it Saturday"}} {
		s := newTeam(t, func(*run) {})
		a := starts(t, s, nil)
		answered := make(chan act.Answer, 1)
		go func() {
			if got, err := (person{a.Shell}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil); err == nil {
				answered <- got
			}
		}()
		ask := a.asked("“Friday”")
		a.does(Does{Do: DoSay, Text: "hold on", Ask: ask.ID})
		a.does(Does{Do: DoSay, Text: "scroll down", Ask: ask.ID})
		a.does(Does{Do: DoSay, Text: "What is new?"}) // begun before they were asked
		a.until("that is said", says("What is new?"))
		if now := a.until("they are asked still", func(now Shows) bool { return now.Ask != nil }); now.Ask.ID != ask.ID {
			t.Errorf("they are asked %+v", now.Ask)
		}
		a.does(Does{Do: DoSay, Text: text, Ask: ask.ID})
		if got := <-answered; got.Yes != want.Yes || got.Said != want.Said || got.Of.Text != "Send “Friday”?" {
			t.Errorf("%q is %+v, want %+v", text, got, want)
		}
		s.until(t, "one thing is said to the agents", func() bool { return len(s.said) == 1 && s.said[0].Text == "What is new?" })
		s.until(t, "the window is scrolled", func() bool { return slices.Contains(a.on.Did(), "Mail: scroll up false") })
	}
}

// An app is asked for once, whatever they say to it, and that is kept. A no is told of
// when an agent wants to work there, with a way to change it.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsAskedForOnce(t *testing.T) {
	s, folder := newTeam(t, func(r *run) { r.does(`press "Reply"`); _ = r.sees() }), t.TempDir()
	a := starts(t, s, func(o *Options) { o.Folder = folder })
	a.does(Does{Do: DoSay, Text: "Reply to her"})
	a.does(Does{Do: DoAnswer, Ask: a.asked("Let agents use Mail?").ID, MS: 900})
	a.until("that is noted", func(now Shows) bool { return len(now.Apps) == 1 && !now.Apps[0].May })
	a.does(Does{Do: DoSay, Text: "Reply to him"})
	now := a.until("they are told", says("Agents may not use Mail"))
	if now.Ask != nil {
		t.Errorf("they are asked again: %+v", now.Ask)
	}
	note := now.Talk[slices.IndexFunc(now.Talk, func(e Entry) bool { return e.Kind == Note })]
	if note.Do != DoApp || note.Of != "Mail" || note.Who != "Max" {
		t.Errorf("the note is %+v", note)
	}
	a.does(Does{Do: note.Do, Text: note.Of, Yes: true})
	a.until("it is allowed, and the note is gone", func(now Shows) bool { return now.Apps[0].May && !says("Agents may not use Mail")(now) })

	b, err := os.ReadFile(filepath.Join(folder, "choices.json"))
	if err != nil || !strings.Contains(string(b), `"Mail"`) {
		t.Errorf("kept %q (%v)", b, err)
	}
	if info, err := os.Stat(filepath.Join(folder, "choices.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v (%v)", info.Mode(), err)
	}
	if other := loadChoices(folder); len(other.apps()) != 1 || !other.apps()[0].May {
		t.Errorf("the next time it is %+v", other.apps())
	}
	// What cannot be read any more may have been a no.
	if err := os.WriteFile(filepath.Join(folder, "choices.json"), []byte(`{"apps":{"Mail":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if other := loadChoices(folder); len(other.apps()) != 0 || !other.Off {
		t.Errorf("from half a file: %+v, off %v", other.apps(), other.Off)
	}
}

// Two agents want the same app at once. They are asked for it once.
//
//nolint:paralleltest // the key store is the process's
func TestTwoWantTheSameApp(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	got := make(chan bool, 2)
	over, err := a.turns(t.Context()) // both want it before either is asked
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"Max", "Kim"} {
		go func() {
			may, err := (person{a.Shell}).MayUse(t.Context(), who, act.App{PID: 1, Name: "Mail"})
			got <- may && err == nil
		}()
	}
	time.Sleep(50 * time.Millisecond)
	over()
	a.does(Does{Do: DoAnswer, Ask: a.asked("Let agents use Mail?").ID, Yes: true, MS: 900})
	for range 2 {
		if !<-got {
			t.Error("one of them may not")
		}
	}
	if n := len(a.asks("Let agents use Mail?")); n != 1 {
		t.Errorf("asked %d times", n)
	}
}

// While they are asked one thing, agents go on in the apps they may use.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppTheyLetNeedsNoTurn(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	a.does(Does{Do: DoApp, Text: "Mail", Yes: true})
	a.until("it is allowed", func(now Shows) bool { return len(now.Apps) == 1 })
	go func() {
		_, _ = (person{a.Shell}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
	}()
	a.asked("“Friday”")
	ctx, late := context.WithTimeout(t.Context(), 2*time.Second)
	defer late()
	if may, err := (person{a.Shell}).MayUse(ctx, "Kim", act.App{PID: 1, Name: "Mail"}); !may || err != nil {
		t.Errorf("may use it: %v (%v)", may, err)
	}
}

// They say something else in place of a yes or a no. That is for the agents, and no
// answer: they are asked again when one wants to work there.
//
//nolint:paralleltest // the key store is the process's
func TestAnotherWishIsNoAnswerAboutAnApp(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	got := make(chan bool, 1)
	go func() {
		may, _ := (person{a.Shell}).MayUse(t.Context(), "Max", act.App{PID: 1, Name: "Mail"})
		got <- may
	}()
	a.does(Does{Do: DoSay, Text: "read me the first one", Ask: a.asked("Let agents use Mail?").ID})
	if <-got {
		t.Error("that is a yes")
	}
	s.until(t, "it is said", func() bool { return len(s.said) == 1 && s.said[0].Text == "read me the first one" })
	if now := a.until("it is said", says("read me the first one")); len(now.Apps) != 0 {
		t.Errorf("the apps are %+v", now.Apps)
	}
}

// asks is the questions that were on show, by their numbers.
func (a *app) asks(title string) map[int]bool {
	a.seen.Lock()
	defer a.seen.Unlock()
	out := map[int]bool{}
	for _, now := range a.all {
		if now.Ask != nil && strings.Contains(now.Ask.Title, title) {
			out[now.Ask.ID] = true
		}
	}
	return out
}

// They switched it off, or the system does not let the app work others. Agents answer all
// the same, nothing is done here, and they are told once.
//
//nolint:paralleltest // the key store is the process's
func TestAgentsMayNotUseThisComputer(t *testing.T) {
	for name, c := range map[string]struct {
		not  bool
		want string
		do   string
	}{
		"switched off":          {false, "Agents can’t use this Mac. You switched it off. They still answer what they can.", DoMay},
		"the system says no":    {true, "Agents can’t use this Mac yet. The system does not let them. They still answer what they can.", DoAllow},
		"the system says no 2x": {true, "Agents can’t use this Mac yet. The system does not let them. They still answer what they can.", DoAllow},
	} {
		s, sys := newTeam(t, func(r *run) { r.writes(r.id, "I cannot see that.") }), &dana{}
		sys.not.Store(c.not)
		a := starts(t, s, func(o *Options) { o.System = sys })
		if !c.not {
			a.does(Does{Do: DoMay})
			a.until("it is off", func(now Shows) bool { return !now.May })
		}
		a.does(Does{Do: DoSay, Text: "What is this?"})
		now := a.until(name+": the agent answers", func(now Shows) bool { return !now.Busy && says("I cannot see that.")(now) })
		equal(t, name, lines(now), []string{"said What is this?", "note " + c.want, "agent Max: I cannot see that."})
		if now.Talk[1].Do != c.do {
			t.Errorf("%s: it offers %q", name, now.Talk[1].Do)
		}
		s.mu.Lock()
		if s.said[0].Computer != nil {
			t.Errorf("%s: the agent may use it: %+v", name, s.said[0].Computer)
		}
		s.mu.Unlock()
		a.does(Does{Do: DoSay, Text: "And now?"})
		now = a.until(name+": and again", func(now Shows) bool { return !now.Busy && says("And now?")(now) && says("I cannot see that.")(now) })
		equal(t, name+", told once", lines(now), []string{"said And now?", "agent Max: I cannot see that."})
		if c.not {
			a.does(Does{Do: DoAllow})
			sys.not.Store(false)
			a.until("the system lets it", func(now Shows) bool { return now.Allowed })
			if sys.allowed.Load() != 1 {
				t.Error("they are not shown where to allow it")
			}
		} else {
			a.does(Does{Do: DoMay, Yes: true})
		}
		a.does(Does{Do: DoSay, Text: "Look again"})
		a.until("it is said", func(now Shows) bool { return !now.Busy && says("Look again")(now) && says("I cannot see that.")(now) })
		s.mu.Lock()
		if s.said[2].Computer == nil {
			t.Errorf("%s: the agent may not use it once it is on", name)
		}
		s.mu.Unlock()
	}
}

// The server is away. They see that, what they said is kept, and it is said once,
// however often they have it sent.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheySayIsKeptWhileTheServerIsAway(t *testing.T) {
	s := newTeam(t, func(r *run) { r.writes("a", "Here I am.") })
	a := starts(t, s, nil)
	s.change(func() { s.away = true })
	s.CloseClientConnections()
	a.until("it is away", func(now Shows) bool { return now.Lost })
	on := a.session()
	unsaid := make(chan error, 1)
	ctx, giveUp := context.WithTimeout(t.Context(), 3*time.Second)
	defer giveUp()
	go func() { _, err := on.Heard(ctx, "Reply to Priya"); unsaid <- err }()
	a.wentWrong(t.Context(), <-unsaid) // as it is given up after some tries more
	if now := a.until("it is kept", func(now Shows) bool { return now.Kept != "" }); now.Kept != "Reply to Priya" {
		t.Errorf("kept %q", now.Kept)
	}
	s.change(func() { s.away = false })
	a.does(Does{Do: DoAgain})
	a.does(Does{Do: DoAgain})
	now := a.until("the agent answers", says("Here I am."))
	if now.Kept != "" || now.Lost {
		t.Errorf("it shows %q still, and that it is away: %v", now.Kept, now.Lost)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.said) != 1 || s.said[0].Text != "Reply to Priya" || s.posts != 1 {
		t.Errorf("said %+v, sent %d times", s.said, s.posts)
	}
}

// Somebody else signs the computer out. It is linked no more, says so, and can be linked
// again at once.
//
//nolint:paralleltest // the key store is the process's
func TestAComputerThatWasSignedOut(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() { s.key, s.out = "another", `{"signed_out_at":"2026-12-24T14:05:00Z","by":"Priya"}` })
	s.CloseClientConnections()
	now := a.until("it is linked no more", func(now Shows) bool { return now.Linked == nil })
	if !strings.HasPrefix(now.Why, "This Mac was signed out of Acme") {
		t.Errorf("they are told %q", now.Why)
	}
	if _, err := keys.Load(); err == nil {
		t.Error("its key is kept")
	}
	s.change(func() { s.key = "oad_key" })
	a.does(Does{Do: DoLink, Text: s.URL})
	a.until("it is linked again", func(now Shows) bool { return now.Linked != nil && now.Linked.Person == "Dana" && now.Why == "" })
}

//nolint:paralleltest // the key store is the process's
func TestTheySignTheirComputerOut(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() { s.away = true })
	a.does(Does{Do: DoUnlink})
	now := a.until("the server cannot be told", says("so this Mac is still linked"))
	if e := now.Talk[len(now.Talk)-1]; now.Linked == nil || e.Do != DoForget {
		t.Errorf("it offers %+v", e)
	}
	s.change(func() { s.away = false })
	a.does(Does{Do: DoUnlink})
	if now := a.until("it is signed out", func(now Shows) bool { return now.Linked == nil }); now.Why != "" {
		t.Errorf("they are told %q", now.Why)
	}
	s.mu.Lock()
	if s.key != "" {
		t.Error("its key opens the chat still")
	}
	s.mu.Unlock()
	a.does(Does{Do: DoSay, Text: "Hello?"})
	a.until("they are told", says("Link this Mac to your team first."))
}

//nolint:paralleltest // the key store is the process's
func TestForgettingAServerThatIsGone(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() { s.away = true })
	a.does(Does{Do: DoForget})
	a.until("it is forgotten", func(now Shows) bool { return now.Linked == nil })
	if _, err := keys.Load(); err == nil {
		t.Error("its key is kept")
	}
}

// What they do in their browser may take as long as they like, or never come. They can
// try again, or another server, at any time.
//
//nolint:paralleltest // the key store is the process's
func TestLinkingCanBeginAnew(t *testing.T) {
	s, sys := newTeam(t, func(*run) {}), &dana{slow: true, pages: make(chan string, 9)}
	a := starts(t, nil, func(o *Options) { o.System = sys })
	a.does(Does{Do: DoLink, Text: "http://openarity.example.com"})
	if now := a.until("they are told why not", func(now Shows) bool { return now.Why != "" }); now.Browser || !strings.Contains(now.Why, "has to be https") {
		t.Errorf("it shows %+v", now)
	}
	a.does(Does{Do: DoLink, Text: "https://127.0.0.1:1"})
	<-sys.pages
	a.until("the browser is open", func(now Shows) bool { return now.Browser && now.Why == "" })
	a.does(Does{Do: DoLink, Text: s.URL})
	page := <-sys.pages
	if !strings.HasPrefix(page, s.URL) {
		t.Errorf("the page is %s", page)
	}
	go presses(t.Context(), page)
	if now := a.until("it is linked", func(now Shows) bool { return now.Linked != nil && now.Linked.Person == "Dana" }); now.Browser || now.Why != "" {
		t.Errorf("it shows %+v", now)
	}
}

//nolint:paralleltest // the key store is the process's
func TestWithNoBrowserTheyGetThePage(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, nil, func(o *Options) { o.System = &dana{blind: true} })
	a.does(Does{Do: DoLink, Text: s.URL})
	go presses(t.Context(), a.until("the page is there", func(now Shows) bool { return now.Page != "" }).Page)
	if now := a.until("it is linked", func(now Shows) bool { return now.Linked != nil }); now.Page != "" || now.Browser {
		t.Errorf("it shows %+v", now)
	}
}

// Stop ends what goes on here, and each run is asked to end.
//
//nolint:paralleltest // the key store is the process's
func TestStopIsForAllOfIt(t *testing.T) {
	s := newTeam(t, func(r *run) {
		r.does(`press "Priya Nair"`)
		_ = r.sees()
		<-t.Context().Done()
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "Reply to her"})
	a.asked("Let agents use Mail?")
	if now := a.until("an agent is at work", func(now Shows) bool { return now.Busy }); now.Ask == nil {
		t.Error("nobody is asked")
	}
	a.does(Does{Do: DoStop})
	a.until("nobody is asked any more", func(now Shows) bool { return now.Ask == nil })
	s.until(t, "its run is asked to end", func() bool { return slices.Equal(s.stopped, []string{"r1"}) })
	s.runs[0].ends(stream.RunFinished{Status: stream.StatusCancelled})
	now := a.until("it is over", func(now Shows) bool { return !now.Busy })
	if !says("Max stopped")(now) || len(a.on.Did()) != 0 {
		t.Errorf("it shows %q, and did %q", lines(now), a.on.Did())
	}
}

// Agents ask for leave in the team as well. They are asked here until it is answered,
// here or elsewhere, or its run is over.
//
//nolint:paralleltest // the key store is the process's
func TestLeaveInTheTeamIsAskedForHere(t *testing.T) {
	asks := stream.ApprovalRequested{ApprovalID: "a1", Tool: "merge", Summary: "pull request 7"}
	seen := make(chan struct{})
	s := newTeam(t, func(r *run) {
		r.put(asks)
		r.put(stream.RunWaiting{Reason: "approval"})
		<-seen
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "Merge it"})
	ask := a.asked("Max asks: may I? merge")
	if len(ask.Body) != 1 || ask.Body[0].Text != "pull request 7" {
		t.Errorf("asked %+v", ask)
	}
	close(seen)
	a.until("the run is over, and nobody waits", func(now Shows) bool { return now.Ask == nil && !now.Busy })

	asks.ApprovalID = "a2"
	s.change(func() { s.put("r9", stream.RunStarted{Agent: "Kim"}); s.put("r9", asks) })
	a.does(Does{Do: DoAnswer, Ask: a.asked("Kim asks").ID, Yes: true, MS: 900})
	s.until(t, "it is answered", func() bool { return slices.Equal(s.decided, []string{"a2: true "}) })
	asks.ApprovalID = "a3"
	s.change(func() { s.put("r9", asks) })
	a.asked("Kim asks")
	s.change(func() { s.put("r9", stream.ApprovalDecided{ApprovalID: "a3", Decision: "approved"}) }) // on the dashboard
	a.until("it is answered elsewhere", func(now Shows) bool { return now.Ask == nil })
}

// What agents say stands as they say it, what they write for each other does not, and
// how a run ended is said where nothing else tells.
//
//nolint:paralleltest // the key store is the process's
func TestWhatIsHeardIsShown(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	put := func(run string, all ...stream.Event) {
		s.change(func() {
			for _, e := range all {
				s.put(run, e)
			}
		})
	}
	put("p", stream.RunStarted{Agent: "Max"}, stream.TextMessageChunk{MessageID: "1", Delta: "  "}, stream.TextMessageChunk{MessageID: "1", Delta: "Good\x1b[31m "})
	put("q", stream.RunStarted{Agent: "Kim", ParentRunID: "p"}, stream.TextMessageChunk{MessageID: "2", Delta: "for Max alone"})
	put("p", stream.TextMessageChunk{MessageID: "1", Delta: "morning."}, stream.RunFinished{Status: stream.StatusSucceeded, Output: "Good[31m morning."})
	put("q", stream.RunFinished{Status: stream.StatusFailed, Error: "out of ideas"})
	put("u", stream.RunStarted{Agent: "Lee"}, stream.RunFinished{Status: stream.StatusSucceeded, Output: "Said at the end."})
	put("v", stream.RunStarted{Agent: "Lee"}, stream.RunFinished{Status: stream.StatusFailed, Error: "no model"})
	put("w", stream.RunStarted{Agent: "Lee"}, stream.RunWaiting{Reason: "answer"}) // for them, and so is at no work
	put("", stream.Custom{Name: agents.Delivered, Value: []byte(`{"to":[{"agent":"Jo","unanswered":"has no budget left"}]}`)})
	now := a.until("all of it", says("Jo does not answer"))
	equal(t, "it shows", lines(now), []string{
		"agent Max: Good[31m morning.", "agent Lee: Said at the end.", "note Lee: Lee could not finish. no model", "note Jo: Jo does not answer. has no budget left",
	})
	if now.Busy {
		t.Error("somebody is at work still")
	}
}

// What they are at is the app they came from, for as long as it is there.
func TestOurOwnWindowIsNotWhatTheyMean(t *testing.T) {
	t.Parallel()
	program := func(name string) *pretend.Program { return &pretend.Program{App: act.App{Name: name}} }
	mail, slack, own := program("Mail"), program("Slack"), program("Openarity")
	on := pretend.New(own, mail, slack)
	b := &besides{Computer: on, own: func(app act.App) bool { return app.Name == "Openarity" }}
	for _, c := range []struct {
		goes *pretend.Program
		want string
	}{{own, "Openarity"}, {mail, "Mail"}, {own, "Mail"}, {slack, "Slack"}, {own, "Slack"}} {
		on.Switch(c.goes)
		if app, err := b.Front(t.Context()); err != nil || app.Name != c.want {
			t.Errorf("with %s in front it is %s, want %s", c.goes.Name, app.Name, c.want)
		}
	}
}

func TestOnlySoMuchIsKept(t *testing.T) {
	t.Parallel()
	last := Shows{}
	s := New(Options{System: &dana{}, Hands: desk(), Show: func(now Shows) { last = now }})
	for range 3 * talkMost {
		s.note(Entry{Text: "x"})
	}
	if n := len(last.Talk); n != talkMost || last.Talk[n-1].ID != 3*talkMost {
		t.Errorf("%d are kept, and the last is %+v", n, last.Talk[n-1])
	}
}

// What goes wrong away from their eyes is said in their words, and names what it is about.
//
//nolint:paralleltest // the key store is the process's
func TestWhatDidNotComeToAnythingIsSaid(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	who := person{a.Shell}
	who.Lost("Reply to\nPriya", nil)
	who.Lost("Book the room", errors.New("the server said no"))
	who.NotDone("Max", "They stopped all that went on at this computer, so your steps were not done.")
	who.NotDone("Coder", "Mail closed its window")
	now := a.until("all of it is on show", says("closed its window"))
	equal(t, "it shows", lines(now), []string{
		"note That reached nobody. “Reply to Priya” was not told to anyone, and nothing was done.",
		"note That reached nobody. “Book the room” was not told to anyone, and nothing was done. the server said no",
		"note Max: Not all of it was done. You stopped it.",
		"note Coder: Not all of it was done. Mail closed its window",
	})
}

// A choice that cannot be kept holds all the same, and they are told how long.
//
//nolint:paralleltest // the key store is the process's
func TestAChoiceThatCannotBeKeptIsSaid(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(folder, nil, 0o600); err != nil { // where the folder should be
		t.Fatal(err)
	}
	a := starts(t, newTeam(t, func(*run) {}), func(o *Options) { o.Folder = folder })
	a.does(Does{Do: DoApp, Text: "Slack", Yes: true})
	now := a.until("they are told", says("That holds only until this app ends: "))
	if len(now.Apps) != 1 || !now.Apps[0].May {
		t.Errorf("the apps are %+v", now.Apps)
	}
}

// They may end it at any moment, also while the server is asked something. What is seen
// first then is chance, so it is tried often.
//
//nolint:paralleltest // the key store is the process's
func TestEndingItIsNoError(t *testing.T) {
	keyring.MockInit()
	asked := make(chan string)
	s := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- r.Method
		<-r.Context().Done()
	}))
	defer s.Close()
	if err := keys.Save(keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}); err != nil {
		t.Fatal(err)
	}
	for range 40 {
		ctx, quit := context.WithCancel(t.Context())
		over := make(chan error, 1)
		a := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}})
		go func() { over <- a.Run(ctx) }()
		<-asked
		go a.Do(ctx, Does{Do: DoUnlink})
		for m := range asked {
			if m == http.MethodDelete {
				break
			}
		}
		quit()
		if err := <-over; err != nil {
			t.Fatalf("it ends with %v", err)
		}
	}
}
