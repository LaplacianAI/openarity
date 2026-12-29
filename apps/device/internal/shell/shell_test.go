package shell

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/agents"
	"github.com/LaplacianAI/openarity/apps/device/internal/keys"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	"github.com/LaplacianAI/openarity/apps/device/internal/session"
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
	if ask := now.Ask; ask.Title != "“Friday works.” Send it to Priya Nair?" || ask.Yes != "Send" || ask.No != "No" || !slices.Equal(ask.Body, []Part{{What: "also", Text: "Everyone in the company: off"}}) || ask.Ring == nil {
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
			if got, err := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send", Holds: "Friday"}, changes); err == nil {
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

	answered, changes = ask() // the same with a line they type
	a.asked("“Friday”")
	changes <- act.Question{Text: "Send “Saturday”?", Yes: "Send", Holds: "Saturday"}
	a.does(Does{Do: DoSay, Text: "yes", Ask: a.asked("“Saturday”").ID, MS: 100})
	if got := <-answered; !got.Yes || got.Of.Holds != "Friday" {
		t.Errorf("a yes begun as it changed is %+v, want one for what it was", got)
	}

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
	go func() { _, _ = (person{a.Shell, t.Context()}).Ask(t.Context(), at(100, 20), changes) }()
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
			if got, err := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil); err == nil {
				answered <- got
			}
		}()
		ask := a.asked("“Friday”")
		a.does(Does{Do: DoSay, Text: "hold on", Ask: ask.ID, MS: 900})
		a.does(Does{Do: DoSay, Text: "scroll down", Ask: ask.ID, MS: 900})
		a.does(Does{Do: DoSay, Text: "What is new?"}) // begun before they were asked
		a.until("that is said", says("What is new?"))
		s.until(t, "it reached them", func() bool { return len(s.said) == 1 })
		a.does(Does{Do: DoSay, Text: "Call Dana", Ask: ask.ID, MS: 100}) // or as they were
		a.until("that is said", says("Call Dana"))
		if now := a.until("they are asked still", func(now Shows) bool { return now.Ask != nil }); now.Ask.ID != ask.ID {
			t.Errorf("they are asked %+v", now.Ask)
		}
		a.does(Does{Do: DoSay, Text: text, Ask: ask.ID, MS: 900})
		if got := <-answered; got.Yes != want.Yes || got.Said != want.Said || got.Of.Text != "Send “Friday”?" {
			t.Errorf("%q is %+v, want %+v", text, got, want)
		}
		s.until(t, "two things are said to the agents", func() bool {
			return len(s.said) == 2 && s.said[0].Text == "What is new?" && s.said[1].Text == "Call Dana"
		})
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
			may, err := (person{a.Shell, t.Context()}).MayUse(t.Context(), who, act.App{PID: 1, Name: "Mail"})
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
		_, _ = (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send"}, nil)
	}()
	a.asked("“Friday”")
	ctx, late := context.WithTimeout(t.Context(), 2*time.Second)
	defer late()
	if may, err := (person{a.Shell, t.Context()}).MayUse(ctx, "Kim", act.App{PID: 1, Name: "Mail"}); !may || err != nil {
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
		may, _ := (person{a.Shell, t.Context()}).MayUse(t.Context(), "Max", act.App{PID: 1, Name: "Mail"})
		got <- may
	}()
	a.does(Does{Do: DoSay, Text: "read me the first one", Ask: a.asked("Let agents use Mail?").ID, MS: 900})
	if <-got {
		t.Error("that is a yes")
	}
	s.until(t, "it is said", func() bool { return len(s.said) == 1 && s.said[0].Text == "read me the first one" })
	if now := a.until("it is said", says("read me the first one")); len(now.Apps) != 0 {
		t.Errorf("the apps are %+v", now.Apps)
	}
}

// A window that hears it is linked to nobody has them link it, in front of what they do.
//
//nolint:paralleltest // the key store is the process's
func TestALinkedComputerIsNeverShownAsNone(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	a.seen.Lock()
	defer a.seen.Unlock()
	if first := a.all[0]; first.Linked == nil || first.Linked.Team != "Acme" {
		t.Errorf("it begins with %+v", first)
	}
}

// The window stays where this app ends and is started again. It knows what they read, and
// which question they saw, by numbers.
func TestNumbersGoOnInTheNextApp(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		most := 0
		for range 3 {
			var now Shows
			s := New(Options{System: &dana{}, Show: func(is Shows) { now = is }})
			for i := range 40 {
				if s.note(Entry{Text: "x"}); i == 0 && now.Talk[0].ID <= most {
					t.Errorf("its first number is %d, and the one before had %d", now.Talk[0].ID, most)
				}
			}
			most = now.Talk[len(now.Talk)-1].ID
			time.Sleep(time.Second) // the window waits for as long
		}
	})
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
		"switched off":          {false, "Agents can’t use this Mac. It is switched off. They still answer what they can.", DoMay},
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
	on, _, _ := a.session()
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

// Who waits goes on by itself once that comes, so stop is for them as well. What does a
// part of another's work ends with that one, which is the one that waits.
//
//nolint:paralleltest // the key store is the process's
func TestStopIsForThoseWhoWait(t *testing.T) {
	s := newTeam(t, func(*run) {})
	a := starts(t, s, nil)
	s.change(func() {
		s.put("a", stream.RunStarted{Agent: "Max"})
		s.put("a", stream.RunWaiting{Reason: "approval"})
		s.put("b", stream.RunStarted{Agent: "Kim"})
		s.put("b", stream.RunWaiting{Reason: "delegates"})
		s.put("part of b", stream.RunStarted{Agent: "Lee", ParentRunID: "b"})
		s.put("c", stream.RunStarted{Agent: "Max"})
		s.put("c", stream.RunWaiting{Reason: "question"})
		s.put("c", stream.RunFinished{Status: stream.StatusCancelled})
	})
	a.until("a part is at work, and one is over", func(now Shows) bool { return now.Busy && says("Max stopped")(now) })
	a.does(Does{Do: DoStop})
	s.until(t, "both are asked to end", func() bool { return len(s.stopped) > 1 })
	time.Sleep(50 * time.Millisecond)
	s.change(func() {
		if slices.Sort(s.stopped); !slices.Equal(s.stopped, []string{"a", "b"}) {
			t.Errorf("%q are asked to end, want a and b", s.stopped)
		}
		s.put("part of b", stream.RunFinished{Status: stream.StatusCancelled})
	})
	a.until("nobody is at work", func(now Shows) bool { return !now.Busy })
}

// An answer has one that waited go on, and it is at work before it says a word.
//
//nolint:paralleltest // the key store is the process's
func TestWhoWaitedIsAtWorkOnceAnswered(t *testing.T) {
	s := newTeam(t, func(r *run) {})
	a := starts(t, s, nil)
	who := person{a.Shell, t.Context()}
	hears := func(seq int64, run string, e stream.Event) {
		who.Hears(agents.Event{Envelope: stream.Envelope{Seq: seq, RunID: run, Event: e}, Whole: run, Own: run == ""})
	}
	reached := stream.Custom{Name: agents.Delivered, Value: []byte(`{"to":[{"agent":"Max","run_id":"a","steered":true}]}`)}
	busy := func(what string, want bool) {
		t.Helper()
		a.seen.Lock()
		defer a.seen.Unlock()
		if a.now.Busy != want {
			t.Errorf("%s: at work %v, want %v", what, a.now.Busy, want)
		}
	}
	hears(101, "a", stream.RunStarted{Agent: "Max"})
	busy("it began", true)
	hears(103, "a", stream.RunWaiting{Reason: "question"})
	busy("it waits", false)
	hears(102, "", reached) // from before it asked
	busy("what was said before that has reached it", false)
	hears(103, "", reached)
	busy("the answer has reached it", true)
	hears(104, "a", stream.RunWaiting{Reason: "question"})
	hears(105, "a", stream.TextMessageChunk{MessageID: "1", Delta: "Fine."})
	busy("it goes on", true)
}

// "Forget it anyway" is for a server that cannot be told. What was asked for over the link
// is still open there, and does nothing here any more.
//
//nolint:paralleltest // the key store is the process's
func TestNothingIsDoneOnceItIsForgotten(t *testing.T) {
	goes, told := make(chan struct{}), make(chan struct{})
	s := newTeam(t, func(r *run) {
		r.does(`press "Priya Nair"`)
		<-goes
		r.does(`press "Reply"`)
		r.writes("1", "I pressed Reply.")
		close(told)
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "Reply to Priya"})
	a.does(Does{Do: DoAnswer, Ask: a.asked("Let agents use Mail?").ID, Yes: true, MS: 900})
	a.until("the first step is done", says("Pressed “Priya Nair, Friday, 10:12”"))
	s.change(func() { s.keeps = true })
	a.does(Does{Do: DoForget})
	a.until("it is forgotten", func(now Shows) bool { return now.Linked == nil })
	close(goes)
	<-told
	time.Sleep(200 * time.Millisecond)
	link, over := context.WithCancel(t.Context())
	over()
	late := person{a.Shell, link} // what was heard already, and is told only now
	late.Hears(agents.Event{Envelope: stream.Envelope{Seq: 9, RunID: "r1", Event: stream.TextMessageChunk{MessageID: "1", Delta: "I pressed Reply."}}, Whole: "r1"})
	late.Did(session.Step{Agent: "Max", App: "Mail", What: "Pressed “Reply”"})
	late.NotDone("Max", "it was stopped")
	a.seen.Lock()
	defer a.seen.Unlock()
	if len(a.now.Talk) != 0 || a.now.Busy || a.now.Ask != nil {
		t.Errorf("it shows %q, busy %v, asks %+v", lines(a.now), a.now.Busy, a.now.Ask)
	}
	if did := a.on.Did(); len(did) != 1 {
		t.Errorf("did %q, want the first step alone", did)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listens != 0 {
		t.Errorf("%d streams of it are open still", s.listens)
	}
}

// Whoever says no as a question comes up may think that this was an answer. It is none, and
// neither is it something for an agent: they hear that, and are asked once more.
//
//nolint:paralleltest // the key store is the process's
func TestAnAnswerThatCameTooSoon(t *testing.T) {
	for name, c := range map[string]struct {
		says  string
		again bool
	}{"no": {"no", true}, "yes": {"yes", true}, "something else": {"Kim, what is the time?", false}, "stop": {"stop", false}} {
		s := newTeam(t, func(*run) {})
		a := starts(t, s, nil)
		got := make(chan act.Answer, 1)
		go func() {
			is, _ := (person{a.Shell, t.Context()}).Ask(t.Context(), act.Question{Text: "Send “Friday”?", Yes: "Send", Holds: "Friday, 24 characters"}, nil)
			got <- is
		}()
		first := a.asked("Send “Friday”?")
		a.does(Does{Do: DoSay, Text: c.says, Ask: first.ID, MS: 399})
		if !c.again {
			time.Sleep(50 * time.Millisecond)
			s.mu.Lock()
			said := len(s.said)
			s.mu.Unlock()
			if now := a.asked("Send “Friday”?"); now.ID != first.ID || said != 1 && c.says != "stop" {
				t.Errorf("%s: %d things are said to them, and they are asked %+v", name, said, now)
			}
			continue
		}
		next := a.until(name+": they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != first.ID }).Ask
		if next.Title != first.Title || len(next.Body) != len(first.Body) || !strings.HasPrefix(next.Small, "That came before you can have read this. Say it once more.") {
			t.Errorf("%s: they are asked %+v", name, next)
		}
		a.does(Does{Do: DoSay, Text: c.says, Ask: next.ID, MS: 100}) // they saw it by now
		if is := <-got; is.Yes != (name == "yes") || is.Of.Text != "Send “Friday”?" {
			t.Errorf("%s: it is taken as %+v", name, is)
		}
		s.mu.Lock()
		if len(s.said) != 0 {
			t.Errorf("%s: agents hear %+v", name, s.said)
		}
		s.mu.Unlock()
	}
}

// What a question says of itself stands there still.
//
//nolint:paralleltest // the key store is the process's
func TestWhatIsLeftOutIsSaidAgain(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	go func() {
		_, _ = (person{a.Shell, t.Context()}).MayUse(t.Context(), "Max", act.App{PID: 1, Name: "Mail"})
	}()
	first := a.asked("Let agents use Mail?")
	a.does(Does{Do: DoSay, Text: "no", Ask: first.ID, MS: 100})
	now := a.until("they are asked again", func(now Shows) bool { return now.Ask != nil && now.Ask.ID != first.ID })
	if first.Small == "" || !strings.HasSuffix(now.Ask.Small, " "+first.Small) {
		t.Errorf("it says %q, and said %q", now.Ask.Small, first.Small)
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

	asks.ApprovalID, asks.Summary = "a2", "pull request 7, text: 812 characters"
	goesOn := make(chan struct{})
	s.change(func() { s.goesOn = goesOn; s.put("r9", stream.RunStarted{Agent: "Kim"}); s.put("r9", asks) })
	if ask = a.asked("Kim asks"); ask.Small != "Some of it is shortened. All of it is on the dashboard." {
		t.Errorf("what is left out is told as %q", ask.Small)
	}
	a.does(Does{Do: DoAnswer, Ask: ask.ID, Yes: true, MS: 900})
	s.until(t, "it is answered", func() bool { return slices.Equal(s.decided, []string{"a2: true "}) })
	a.until("nobody waits for it", func(now Shows) bool { return now.Ask == nil })
	time.Sleep(50 * time.Millisecond) // what they allowed goes on, and may do so here
	s.change(func() {
		if close(goesOn); s.cut {
			t.Error("nobody listens to what comes of it")
		}
	})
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
	}{{own, ""}, {mail, "Mail"}, {own, "Mail"}, {slack, "Slack"}, {own, "Slack"}} {
		on.Switch(c.goes)
		if app, err := b.Front(t.Context()); (err == nil) != (c.want != "") || app.Name != c.want {
			t.Errorf("with %s in front it is %q (%v), want %q", c.goes.Name, app.Name, err, c.want)
		}
	}
}

// They speak to it before they were in any other app. No agent is let into the one they say
// yes in.
//
//nolint:paralleltest // the key store is the process's
func TestNoAgentWorksInThisApp(t *testing.T) {
	got := make(chan agents.Answer, 1)
	s := newTeam(t, func(r *run) { r.does(`press "Reply"`); got <- r.sees() })
	a := starts(t, s, func(o *Options) { o.Own = func(app act.App) bool { return app.Name == "Mail" } })
	a.does(Does{Do: DoSay, Text: "Reply to her"})
	if is := <-got; is.Screen != nil || !strings.Contains(is.Problem, "no app is in front to work in") {
		t.Errorf("the agent is told %+v", is)
	}
	if n := a.on.Reads("Mail"); n != 0 || len(a.asks("Let agents use")) != 0 {
		t.Errorf("it was read %d times, and they were asked %v", n, a.asks("Let agents use"))
	}
}

// They switch an app off while an agent works there.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsTakenBack(t *testing.T) {
	got, first := make(chan agents.Answer, 1), make(chan struct{})
	s := newTeam(t, func(r *run) {
		r.does(`press "Priya Nair"`)
		<-first
		r.does(`press "Reply"`)
		got <- r.sees()
	})
	a := starts(t, s, nil)
	a.does(Does{Do: DoSay, Text: "Reply to Priya"})
	a.does(Does{Do: DoAnswer, Ask: a.asked("Let agents use Mail?").ID, Yes: true, MS: 900})
	a.until("the first step is done", says("Pressed “Priya Nair, Friday, 10:12”"))
	a.does(Does{Do: DoApp, Text: "Mail"})
	reads := a.on.Reads("Mail")
	close(first)
	if is := <-got; is.Screen != nil || !strings.Contains(is.Problem, "the person does not want Mail used") {
		t.Errorf("the agent is told %+v", is)
	}
	if n := a.on.Reads("Mail"); n != reads {
		t.Errorf("it was read %d times more", n-reads)
	}
}

// Stop is for all that is on show as going on, also what nobody here asked for and what
// has nothing to do with this computer.
//
//nolint:paralleltest // the key store is the process's
func TestStopIsForAllThatGoesOn(t *testing.T) {
	for name, stop := range map[string]Does{"the button": {Do: DoStop}, "a word": {Do: DoSay, Text: "stop"}} {
		s := newTeam(t, func(*run) {})
		a := starts(t, s, nil)
		s.change(func() {
			s.put("r7", stream.RunStarted{Agent: "Lee"})
			s.put("r7", stream.RunFinished{Status: stream.StatusSucceeded})
			s.put("r8", stream.RunStarted{Agent: "Kim"})
			s.put("r9", stream.RunStarted{Agent: "Max", ParentRunID: "r8"})
			s.put("r9", stream.TextMessageChunk{MessageID: "x", Delta: "for Kim"})
			s.put("r8", stream.TextMessageChunk{MessageID: "y", Delta: "Your morning report"})
		})
		a.until(name+": it goes on", func(now Shows) bool { return now.Busy && says("Your morning report")(now) })
		a.does(stop)
		s.until(t, name+": it is stopped, once, and with it its part", func() bool { return slices.Equal(s.stopped, []string{"r8"}) })
	}
}

// Their computer is linked, and the server was not reached since this app began. What they
// say is kept until it is, and until they have it sent.
//
//nolint:paralleltest // the key store is the process's
func TestWhatTheySayBeforeTheServerIsReachedIsKept(t *testing.T) {
	s := newTeam(t, func(r *run) { r.writes("a", "Here I am.") })
	s.change(func() { s.away = true })
	if err := keys.Save(keys.Link{Server: s.URL, Team: "Acme", Device: "Dana’s MacBook Air", Key: "oad_key"}); err != nil {
		t.Fatal(err)
	}
	a := starts(t, nil, nil)
	a.until("it is away", func(now Shows) bool { return now.Lost })
	a.does(Does{Do: DoSay, Text: "scroll down"})
	a.does(Does{Do: DoSay, Text: "Reply to Priya"})
	a.until("it is kept", func(now Shows) bool { return now.Kept == "Reply to Priya" })
	a.does(Does{Do: DoAgain}) // to nobody yet
	s.change(func() { s.away = false })
	if now := a.until("it is reached", func(now Shows) bool { return now.Linked.Person == "Dana" }); now.Kept != "Reply to Priya" || len(now.Talk) != 0 {
		t.Errorf("kept %q, and it shows %q", now.Kept, lines(now))
	}
	a.does(Does{Do: DoAgain})
	if now := a.until("the agent answers", says("Here I am.")); now.Kept != "" {
		t.Errorf("it is kept still: %q", now.Kept)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.said) != 1 || s.said[0].Text != "Reply to Priya" {
		t.Errorf("%+v was said", s.said)
	}
}

// They sign it out while an agent writes. That is of a team this computer has nothing to do
// with any more.
//
//nolint:paralleltest // the key store is the process's
func TestNothingComesOnceItIsSignedOut(t *testing.T) {
	s := newTeam(t, func(*run) {})
	var none atomic.Int32 // how often it was shown as linked to nobody
	a := starts(t, s, func(o *Options) {
		show := o.Show
		o.Show = func(now Shows) {
			first := now.Linked == nil && none.Add(1) == 1
			if show(now); first {
				time.Sleep(20 * time.Millisecond) // what is heard meanwhile would come right after it
			}
		}
	})
	s.change(func() { s.keeps = true }) // so it goes on writing
	over, written := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(written)
		for i := 0; ; i++ {
			select {
			case <-over:
				return
			case <-time.After(100 * time.Microsecond):
				s.change(func() { s.put("r9", stream.TextMessageChunk{MessageID: strconv.Itoa(i), Delta: "more"}) })
			}
		}
	}()
	a.until("it writes", says("more"))
	a.does(Does{Do: DoForget})
	a.until("it is signed out, and waits to be linked", func(Shows) bool { return none.Load() > 1 })
	close(over)
	<-written
	a.seen.Lock()
	defer a.seen.Unlock()
	since := slices.IndexFunc(a.all, func(now Shows) bool { return now.Linked == nil })
	for _, now := range a.all[since:] {
		if len(now.Talk) != 0 || now.Busy {
			t.Fatalf("it shows %q, busy %v", lines(now), now.Busy)
		}
	}
}

// What one team's agents may use is nothing to another's.
func TestAnotherTeamBeginsAnew(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	c := loadChoices(folder)
	c.goFor("https://a.example.com Acme")
	if err := c.set("Mail", true); err != nil {
		t.Fatal(err)
	}
	if err := c.setOff(true); err != nil {
		t.Fatal(err)
	}
	c = loadChoices(folder)
	if c.goFor("https://a.example.com Acme"); len(c.apps()) != 1 {
		t.Errorf("the same team may use %+v, want Mail", c.apps())
	}
	if c.goFor("https://b.example.com Acme"); len(c.apps()) != 0 || !c.Off {
		t.Errorf("another team may use %+v, want nothing. It is off: %v, want that it stays so", c.apps(), c.Off)
	}
	if may, asked := c.of("Mail"); may || asked {
		t.Errorf("Mail is asked about already: %v, and may be used: %v", asked, may)
	}
}

func TestOnlySoMuchIsKept(t *testing.T) {
	t.Parallel()
	last := Shows{}
	s := New(Options{System: &dana{}, Hands: desk(), Show: func(now Shows) { last = now }})
	s.note(Entry{Text: "x"})
	first := last.Talk[0].ID
	for range 3*talkMost - 1 {
		s.note(Entry{Text: "x"})
	}
	if n := len(last.Talk); n != talkMost || last.Talk[n-1].ID != first+3*talkMost-1 {
		t.Errorf("%d are kept, and the last is %+v", n, last.Talk[n-1])
	}
}

// What goes wrong away from their eyes is said in their words, and names what it is about.
//
//nolint:paralleltest // the key store is the process's
func TestWhatDidNotComeToAnythingIsSaid(t *testing.T) {
	a := starts(t, newTeam(t, func(*run) {}), nil)
	who := person{a.Shell, t.Context()}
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

// A small model comes while they do other things. It begins once this computer is linked,
// and comes once, whatever becomes of the link.
//
//nolint:paralleltest // the key store is the process's
func TestASmallModelComes(t *testing.T) {
	type tells = func(at, of int64, waits error)
	began, next := make(chan tells), make(chan error)
	small := func(o *Options) {
		o.Small = func(_ context.Context, told func(at, of int64, waits error)) error {
			began <- told
			return <-next
		}
	}
	keyring.MockInit()
	a := starts(t, nil, small) // linked to nobody
	a.until("it waits to be linked", func(now Shows) bool { return now.Talk != nil })
	select {
	case <-began:
		t.Error("it comes to a computer that is linked to nobody")
	case <-time.After(50 * time.Millisecond):
	}

	s := newTeam(t, func(*run) {})
	a = starts(t, s, small)
	told := <-began
	is := func(want *Coming) func(Shows) bool {
		return func(now Shows) bool {
			return now.Coming == want || now.Coming != nil && want != nil && *now.Coming == *want
		}
	}
	told(412_300_000, 811_846_944, nil)
	a.until("they see how much of it is there", is(&Coming{Got: 412, Of: 812}))
	told(412_300_000, 811_846_944, errors.New("no such host"))
	a.until("they see that it waits", is(&Coming{Got: 412, Of: 812, Waits: true}))
	a.does(Does{Do: DoUnlink})
	a.until("it comes though this computer was signed out", func(now Shows) bool {
		return now.Linked == nil && is(&Coming{Got: 412, Of: 812, Waits: true})(now)
	})
	a.does(Does{Do: DoLink, Text: s.URL})
	a.until("it is linked again", func(now Shows) bool { return now.Linked != nil })
	told(811_846_944, 811_846_944, nil)
	a.until("it is there", is(nil))
	select {
	case <-began:
		t.Error("it comes once more")
	case <-time.After(50 * time.Millisecond):
	}
	next <- &fs.PathError{Op: "write", Path: "/Users/dana/Library/a.part", Err: errors.New("there is not\nenough room")}
	a.until("they see why it does not come", is(&Coming{Got: 812, Of: 812, Why: "there is not enough room"}))
}

// There may be more room on the disk an hour later. Until then they see why it did not
// come.
func TestASmallModelIsTriedAgain(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		var at []time.Duration
		began := time.Now()
		s := New(Options{System: &dana{}, Hands: desk(), Show: func(Shows) {}, Small: func(ctx context.Context, told func(at, of int64, waits error)) error {
			if at = append(at, time.Since(began)); len(at) < 3 {
				return errors.New("there is not enough room")
			}
			told(812e6, 812e6, nil)
			<-ctx.Done()
			return nil
		}})
		coming := func() *Coming {
			synctest.Wait()
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.now.Coming
		}
		ctx, quit := context.WithCancel(t.Context())
		go s.helps(ctx)
		time.Sleep(comesAgain + time.Minute)
		if got := coming(); got == nil || got.Why != "there is not enough room" {
			t.Errorf("while it waits they see %+v", got)
		}
		time.Sleep(5 * comesAgain)
		if got := coming(); !slices.Equal(at, []time.Duration{0, comesAgain, 2 * comesAgain}) || got != nil {
			t.Errorf("it is tried after %v, and they see %+v, want each hour until it is there", at, got)
		}
		quit()
	})
}

// An engine keeps files of its own while it runs, and nobody else takes them away.
//
//nolint:paralleltest // the key store is the process's
func TestAnAppIsNotGoneBeforeItsEngine(t *testing.T) {
	keyring.MockInit()
	var gone atomic.Bool
	t.Cleanup(func() { // after the app's own, which waits for its end
		if !gone.Load() {
			t.Error("the app is gone, and its engine is not")
		}
	})
	runs := make(chan bool)
	starts(t, newTeam(t, func(*run) {}), func(o *Options) {
		o.Small = func(ctx context.Context, _ func(at, of int64, waits error)) error {
			close(runs)
			<-ctx.Done()
			time.Sleep(50 * time.Millisecond)
			gone.Store(true)
			return nil
		}
	})
	<-runs
}
