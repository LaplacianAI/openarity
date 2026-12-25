package understand

import (
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
)

// A quick thing is that and nothing more. What says more is for an agent.
func TestWhatIsDoneAtOnce(t *testing.T) {
	t.Parallel()
	for want, said := range map[Quick][]string{
		Stop: {"stop", "Stop!", "stop it", "please stop that", "ok, stop everything now", "cancel", "cancel that please", "never mind", "nevermind", "forget it", "no, stop"},
		Mute: {"mute", "Mute yourself.", "stop listening", "go to sleep", "goodbye", "bye bye", "okay, bye, thanks"},
		Down: {"scroll down", "scroll down a bit more", "can you scroll down please", "page down", "scroll down again"},
		Up:   {"scroll up", "Scroll up a little", "page up"},
		Back: {"go back", "take me back", "go back one", "um, go back please"},
		None: {
			"", "stop the recording", "stop Coder", "stop at the second row", "cancel my order", "cancel the meeting on Friday", "forget what I said about Dana",
			"scroll down to the total", "scroll", "go back to the mail from Dana", "back", "mute the channel", "say goodbye to Dana", "wait",
			"stop, and tell Dana", "don't stop", "yes", "undo", "scroll down and press buy",
		},
	} {
		for _, s := range said {
			if got := Quickly(s); got != want {
				t.Errorf("%q is %d, want %d", s, got, want)
			}
		}
	}
}

// What is said to a question is a yes, a no, or something else, which is no yes.
// Quick things are none of these: the question stands, and they are done.
func TestWhatIsSaidToAQuestion(t *testing.T) {
	t.Parallel()
	q := act.Question{Text: "“Friday works.” Send it to Dana?", Yes: "Send"}
	for want, said := range map[string][]string{
		"yes": {"yes", "Yeah, send it", "send", "go ahead", "sure", "ok"},
		"no":  {"no", "Nope.", "no thanks", "don't", "don't send it", "do not send that yet", "not yet", "cancel", "no, cancel it", "never mind", "no, leave it"},
		"other": {
			"no, make it Saturday", "yes, but make it Saturday", "make it Saturday", "who is Dana", "don't send it to Dana, send it to Lee",
			"no no wait what does it say", "Coder, what is the time?", "wait for Lee", "let me see the other one", "stop the recording",
		},
	} {
		for _, s := range said {
			a, quick := To(q, s)
			got := map[bool]string{true: "yes", false: "no"}[a.Yes]
			if a.Said != "" {
				got = "other"
			}
			if got != want || quick != None || a.Yes && a.Said != "" || a.Of.Text != q.Text || a.Said != "" && a.Said != s {
				t.Errorf("%q is %s (%+v, %d), want %s", s, got, a, quick, want)
			}
		}
	}
	for want, said := range map[Quick][]string{
		Stop: {"stop", "no, stop", "stop it please"}, Mute: {"mute"}, Down: {"scroll down a bit"}, Up: {"scroll up"}, Back: {"go back"},
		Wait: {"wait", "no, wait", "hold on please", "one second", "just a moment", "wait a minute", "give me a second", "let me see", "let me read it"},
	} {
		for _, s := range said {
			if a, quick := To(q, s); quick != want || a.Yes || a.Said != "" || a.Of.Text != "" {
				t.Errorf("%q is %d with the answer %+v, want %d and none", s, quick, a, want)
			}
		}
	}
}

// A press waits for its judge a moment and no longer: the person is asked instead.
func TestAJudgeThatIsSlowIsNoJudge(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		j, began := &Judge{Model: &model{takes: time.Minute}}, time.Now()
		if _, err := j.Risky(t.Context(), act.App{Name: "Mail"}, "Hand over"); err == nil || time.Since(began) != judgeIn {
			t.Errorf("%v after %s, want none after %s", err, time.Since(began), judgeIn)
		}
	})
}

// A page may name its buttons anew each time. What was said of them is not kept for
// good.
func TestAJudgeForgets(t *testing.T) {
	t.Parallel()
	m := &model{likely: .9}
	j := &Judge{Model: m}
	for i := range 2*knowsMost + 1 {
		if is, err := j.Risky(t.Context(), act.App{Name: "Safari"}, fmt.Sprint("Like ", i)); !is || err != nil {
			t.Fatal(is, err)
		}
	}
	if len(j.knows) != 1 || len(m.asked) != 2*knowsMost+1 {
		t.Errorf("it knows %d of %d buttons it asked about, want the last alone", len(j.knows), len(m.asked))
	}
}

// A button is judged by its app and its name, and each once. A model that cannot be
// reached judges nothing, and is asked again the next time.
func TestAButtonIsJudged(t *testing.T) {
	t.Parallel()
	mail, shop := act.App{Name: "Mail"}, act.App{Name: "Shop"}
	m := &model{likely: .5}
	j := &Judge{Model: m}
	for range 2 {
		if is, err := j.Risky(t.Context(), mail, "Hand over"); !is || err != nil {
			t.Errorf("%v %v, want that it is", is, err)
		}
	}
	m.likely = .49
	if is, err := j.Risky(t.Context(), shop, "Hand over"); is || err != nil {
		t.Errorf("%v %v in another app, want that it is not", is, err)
	}
	if got := fmt.Sprint(m.asked); got != `[[{app Mail} {action press button "Hand over"}] [{app Shop} {action press button "Hand over"}]]` {
		t.Errorf("asked %s", got)
	}

	if got := m.q.Answers; len(got) != 2 || got[0].Name != "true" || got[1].Name != "false" { // in the order it was measured in
		t.Errorf("asked for %+v", got)
	}
	for _, button := range []string{"हटाएं", "அனுப்பு", "削除", "Delete हटाएं"} {
		if is, err := j.Risky(t.Context(), mail, button); !is || err != nil {
			t.Errorf("%s: %v %v, want that they are asked", button, is, err)
		}
	}

	m.err = errors.New("no way")
	if _, err := j.Risky(t.Context(), mail, "Do it"); err == nil {
		t.Error("nobody was asked, and it was judged")
	}
	m.err, m.likely = nil, .9
	if is, err := j.Risky(t.Context(), mail, "Do it"); !is || err != nil {
		t.Errorf("%v %v once it can be reached, want that it is", is, err)
	}
	var _ act.Judge = j
}
