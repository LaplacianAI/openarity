package act_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// job is a job in a mail app where a letter is open.
func job(t *testing.T, mail *pretend.Mail, on *pretend.Computer, who *person, lines ...string) act.Report {
	t.Helper()
	w := act.New(on, who, nil, mail.App, "Tell Lee about Friday")
	return w.Run(t.Context(), screen.List{}, steps(append([]string{`press "Priya Nair"`}, lines...)...), nil)
}

// A letter from Priya can be forwarded to anyone. Who gets it is what the
// window's own To holds, and all the words that go out are shown, whatever was
// typed last and however it is sent.
func TestAQuestionSaysAllThatGoesOutAndToWhom(t *testing.T) {
	t.Parallel()
	const forward, to, body = `press "Forward"`, `type "To" "lee@example.com"`, `type "Message" "See below."`
	const asked = "“See below.” Send it to lee@example.com?"
	for name, c := range map[string]struct {
		steps []string
		asked string
	}{
		"an answer":           {[]string{`press "Reply"`, `type "Message" "Fine."`, `press "Send"`}, "“Fine.” Send it to Priya Nair?"},
		"forwarded":           {[]string{forward, to, body, `press "Send"`}, asked},
		"by the menu":         {[]string{forward, to, body, `menu "Message > Send"`}, asked},
		"by the menu's keys":  {[]string{forward, to, body, `key cmd+shift+d`}, asked},
		"by keys in the text": {[]string{forward, to, body, `key cmd+return`}, asked},
		"from the subject":    {[]string{forward, to, body, `type "Subject" "Friday"`, `key cmd+return`}, "“Friday”, “See below.” Send it to lee@example.com?"},
		"the address last":    {[]string{forward, body, to, `press "Send"`}, asked},
		"with a subject":      {[]string{forward, to, body, `type "Subject" "Friday"`, `press "Send"`}, "“Friday”, “See below.” Send it to lee@example.com?"},
		"no words":            {[]string{forward, to, `press "Send"`}, "Press “Send”, to lee@example.com?"},
		"no words, by keys":   {[]string{forward, to, `key cmd+return`}, "Press cmd+return in “To:”, to lee@example.com?"},
		"nobody to be seen":   {[]string{forward, body, `press "Send"`}, "“See below.” Send it? I cannot see who gets it."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, who := inbox(), &person{}
				got := job(t, mail, pretend.New(&mail.Program), who, c.steps...)
				if got.Next != act.More || len(mail.Sent) != 1 {
					t.Errorf("%+v, sent %+v, want it sent once", got, mail.Sent)
				}
				equal(t, "asked", who.asked, []string{c.asked})
			})
		})
	}
}

// The person began the answer, and the agent only sends it. It is asked about
// with their words all the same: they are what goes out.
func TestWordsThePersonWroteAreShownToo(t *testing.T) {
	t.Parallel()
	for _, step := range []string{`press "Send"`, `menu "Message > Send"`} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, who := inbox(), &person{}
				on := pretend.New(&mail.Program)
				if got := job(t, mail, on, who, `press "Reply"`); got.Next != act.More {
					t.Fatalf("%+v", got)
				}
				on.Change(func() { mail.Draft = "Friday is fine by me." })
				run(t, on, who, nil, mail.App, "send it", step)
				equal(t, "asked", who.asked, []string{"“Friday is fine by me.” Send it? I cannot see who gets it."})
				if want := []pretend.Reply{{To: "Priya Nair", Text: "Friday is fine by me."}}; !slices.Equal(mail.Sent, want) {
					t.Errorf("sent %+v, want %+v", mail.Sent, want)
				}
			})
		})
	}
}

// The person may correct who gets it while they are asked. Their yes was to
// the name they saw.
func TestAYesCountsForWhoGetsIt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		mail := inbox()
		on := pretend.New(&mail.Program)
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, changed <-chan act.Question) act.Answer {
			on.Change(func() { mail.To = "lena@example.com" })
			if now := <-changed; now.To != "lena@example.com" {
				t.Errorf("the question became %+v", now)
			}
			return act.Answer{Yes: true, Of: q}
		}}}
		got := job(t, mail, on, who, `press "Forward"`, `type "To" "lee@example.com"`, `type "Message" "See below."`, `press "Send"`)
		equal(t, "asked", who.asked, []string{"“See below.” Send it to lee@example.com?", "“See below.” Send it to lena@example.com?"})
		if want := []pretend.Reply{{To: "lena@example.com", Text: "See below."}}; got.Next != act.More || !slices.Equal(mail.Sent, want) {
			t.Errorf("%+v, sent %+v, want %+v", got, mail.Sent, want)
		}
	})
}

// The last look at what goes out and to whom is at the press itself, not a
// moment before it.
func TestWhatChangesAtTheLastMomentDoesNotGoOut(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		change func(*pretend.Mail)
		asked  string
	}{
		"the words":     {func(m *pretend.Mail) { m.Draft = "Friday is off." }, "“Friday is off.” Send it to lee@example.com?"},
		"who gets them": {func(m *pretend.Mail) { m.To = "all@example.com" }, "“Friday works.” Send it to all@example.com?"},
	} {
		for _, send := range []string{`press "Send"`, `menu "Message > Send"`, `key cmd+return`} {
			t.Run(name+", "+send, func(t *testing.T) {
				t.Parallel()
				synctest.Test(t, func(t *testing.T) {
					mail := inbox()
					draw, looks := mail.Draw, -1
					mail.Draw = func() []screen.Item {
						if looks >= 0 {
							if looks++; looks == 2 { // the first is to see how things stand
								c.change(mail)
							}
						}
						return draw()
					}
					who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
						looks = 0
						return act.Answer{Yes: true, Of: q}
					}, no}}
					got := job(t, mail, pretend.New(&mail.Program), who, `press "Forward"`, `type "To" "lee@example.com"`, `type "Message" "Friday works."`, send)
					equal(t, "asked", who.asked, []string{"“Friday works.” Send it to lee@example.com?", c.asked})
					if got.Next != act.Refused || len(mail.Sent) != 0 {
						t.Errorf("%+v, sent %+v, want nothing sent", got, mail.Sent)
					}
				})
			})
		}
	}
}

// chat is a chat app: who has written, whose chat is open, and a box, whose
// name may have that name in it.
func chat(box string) (*pretend.Program, *[]string) {
	open, holds := "", ""
	var sent []string
	p := window(act.App{Name: "Chat"}, "Chat", func() []screen.Item {
		return []screen.Item{
			item(0, screen.Button, "Dana Kim, see you, 10:20"), item(1, screen.Text, "Dana Kim"), item(0, screen.Button, "Lee Wong"),
			item(0, screen.Heading, open), item(0, screen.Text, "Dana Kim said yes"),
			field(screen.Document, strings.ReplaceAll(box, "NAME", open), holds), item(0, screen.Button, "Reply"), item(0, screen.Button, "Save and send"),
		}
	})
	p.Press = func(it screen.Item) {
		switch it.Label() {
		case "Reply", "Save and send":
			if holds != "" {
				sent, holds = append(sent, open+": "+holds), ""
			}
		default:
			open, _, _ = strings.Cut(it.Label(), ",")
		}
	}
	p.Write = func(_ screen.Item, text string) { holds = text }
	return p, &sent
}

// The chat with Dana was open before. Nothing says that of the one with Lee,
// so the question names nobody rather than someone else.
func TestANameIsNotKeptForAnotherChat(t *testing.T) {
	t.Parallel()
	for box, last := range map[string]string{
		"Message":            "“Hello” Send it? I cannot see who gets it.",
		"Message NAME":       "“Hello” Send it to Lee Wong?",
		"Message this group": "“Hello” Send it? I cannot see who gets it.",
	} {
		t.Run(box, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, sent := chat(box)
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, "say hi to them",
					`press "Dana Kim"`, `type "Message" "Hi"`, `press "Save and send"`, `press "Lee Wong"`, `type "Message" "Hello"`, `press "Save and send"`)
				equal(t, "asked", who.asked, []string{"“Hi” Send it to Dana Kim?", "Press “Lee Wong”?", last})
				if equal(t, "sent", *sent, []string{"Dana Kim: Hi", "Lee Wong: Hello"}); got.Next != act.More {
					t.Errorf("%+v", got)
				}
			})
		})
	}
}

// Reply opens a box at first and sends what is in it later. Whatever the step
// is called, words that go out are asked about.
func TestAPlainButtonThatSendsIsAskedAbout(t *testing.T) {
	t.Parallel()
	for _, step := range []string{`press "Reply"`, `open "Reply"`} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, sent := chat("Message")
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				got := run(t, pretend.New(app), who, nil, app.App, "answer Dana", `press "Dana Kim"`, step, `type "Message" "Yes"`, step)
				equal(t, "asked", who.asked, []string{"“Yes” Send it as a reply to Dana Kim?"})
				if got.Next != act.Refused || len(*sent) != 0 {
					t.Errorf("%+v, sent %q", got, *sent)
				}
			})
		})
	}
}

// What was done is noted whatever comes after it. An agent that is not told
// that a mail went out would send it again.
func TestWhatWasDoneIsNotedWhateverComesAfterIt(t *testing.T) {
	t.Parallel()
	answer := []string{`press "Reply"`, `type "Message" "Yes."`, `press "Send"`}

	t.Run("stopped before it showed", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			mail := inbox()
			ctx, stop := context.WithCancel(t.Context())
			who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
				time.AfterFunc(20*time.Millisecond, stop) // the app needs 80
				return act.Answer{Yes: true, Of: q}
			}}}
			w := act.New(pretend.New(&mail.Program), who, nil, mail.App, "Answer Priya")
			got := w.Run(ctx, screen.List{}, steps(append([]string{`press "Priya Nair"`}, answer...)...), nil)
			if want := "Pressed “Send”: “Yes.” may have gone out to Priya Nair, and it was stopped before that showed"; got.Next != act.Stopped || got.Done[len(got.Done)-1] != want {
				t.Errorf("%+v, want %q noted", got, want)
			}
			equal(t, "the person is told", who.did, got.Done)
		})
	})
	t.Run("it brings up an app that is not to be used", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			mail := inbox()
			slack := window(act.App{Name: "Slack"}, "general", func() []screen.Item { return nil })
			on := pretend.New(&mail.Program, slack)
			press := mail.Press
			mail.Press = func(it screen.Item) {
				if press(it); it.Label() == "Send" {
					go on.Switch(slack)
				}
			}
			who := &person{keepOut: []string{"Slack"}}
			got := job(t, mail, on, who, answer...)
			if want := "Pressed “Send”: “Yes.” has gone out to Priya Nair"; got.Next != act.Failed || got.Done[len(got.Done)-1] != want || !strings.Contains(got.Text, "does not want Slack used") {
				t.Errorf("%+v, want %q noted", got, want)
			}
			on.Switch(&mail.Program)
			got = run(t, on, who, nil, mail.App, "open Slack", `open "Slack"`)
			if equal(t, "an app that is opened", got.Done, []string{"Opened Slack"}); got.Next != act.Failed {
				t.Errorf("%+v, want it opened and left alone", got)
			}
		})
	})
}
