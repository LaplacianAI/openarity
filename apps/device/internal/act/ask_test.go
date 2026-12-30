package act_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
	askeys "github.com/LaplacianAI/openarity/apps/device/internal/steps"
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
		"from the subject":    {[]string{forward, to, body, `type "Subject" "Friday"`, `key cmd+return`}, "Subject “Friday”, Message “See below.” Send it to lee@example.com?"},
		"the address last":    {[]string{forward, body, to, `press "Send"`}, asked},
		"with a subject":      {[]string{forward, to, body, `type "Subject" "Friday"`, `press "Send"`}, "Subject “Friday”, Message “See below.” Send it to lee@example.com?"},
		"no words":            {[]string{forward, to, `press "Send"`}, "Send to lee@example.com, with no message?"},
		"no words, by keys":   {[]string{forward, to, `key cmd+return`}, "Send to lee@example.com, with no message?"},
		"an empty answer":     {[]string{`press "Reply"`, `key cmd+return`}, "Send to Priya Nair, with no message?"},
		"nobody to be seen":   {[]string{forward, body, `press "Send"`}, "“See below.” I cannot see who gets it. Send it?"},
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
				equal(t, "asked", who.asked, []string{"“Friday is fine by me.” I cannot see who gets it. Send it?"})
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
		"Message":            "“Hello”. I cannot see who gets it. Send it?",
		"Message NAME":       "“Hello”. Send it to Lee Wong?",
		"Message this group": "“Hello”. I cannot see who gets it. Send it?",
	} {
		t.Run(box, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, sent := chat(box)
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, "say hi to them",
					`press "Dana Kim"`, `type "Message" "Hi"`, `press "Save and send"`, `press "Lee Wong"`, `type "Message" "Hello"`, `press "Save and send"`)
				equal(t, "asked", who.asked, []string{"“Hi”. Send it to Dana Kim?", "Press “Lee Wong”?", last})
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
				equal(t, "asked", who.asked, []string{"“Yes”. Send it as a reply to Dana Kim?"})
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

// compose is a window where something is written: its items as the test has
// them, whatever is typed kept, and a count of what went out.
func compose(items func() []screen.Item) (*pretend.Program, map[string]string, *int) {
	holds, sent := map[string]string{}, 0
	p := window(act.App{Name: "Post"}, "New message", func() []screen.Item {
		out := items()
		for i := range out {
			if v, ok := holds[out[i].Name]; ok && out[i].Kind.TakesText() {
				out[i].Value, out[i].Lines = v, v
			}
		}
		return append(out, item(0, screen.Text, strings.Repeat("Sent. ", sent)))
	})
	p.Write = func(f screen.Item, text string) { holds[f.Name] = text }
	p.Press = func(screen.Item) { sent++ }
	return p, holds, &sent
}

// changes is a person who says yes to what they first saw, while something
// changes, and no to what they are asked then.
func changes(on *pretend.Computer, change func()) *person {
	return &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
		on.Change(change)
		return act.Answer{Yes: true, Of: q}
	}, no}}
}

// Everything that goes along is asked about, and a yes counts for just that:
// a subject that stood there already, a file, someone far down a long list. Each
// of them changes while the person thinks, and what they said yes to is not what
// would go out now.
func TestAYesCountsForAllThatGoesAlong(t *testing.T) {
	t.Parallel()
	many := make([]string, 30)
	for i := range many {
		many[i] = "colleague" + string(rune('a'+i%26)) + "@example.com"
	}
	for name, c := range map[string]struct {
		items func(changed bool) []screen.Item
		step  string
		asked []string // how what is asked begins
		whole func(q act.Question) bool
	}{
		"a subject that was there": {
			items: func(changed bool) []screen.Item {
				subject := "Offer 100"
				if changed {
					subject = "Offer 999999"
				}
				return []screen.Item{field(screen.Field, "To", "lee@example.com"), field(screen.Field, "Subject", subject), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}
			},
			step:  `press "Send"`,
			asked: []string{"Subject “Offer 100”, Message “Here it is.” Send it to lee@example.com?", "Subject “Offer 999999”, Message “Here it is.” Send it to lee@example.com?"},
		},
		"a file": {
			items: func(changed bool) []screen.Item {
				out := []screen.Item{field(screen.Field, "To", "lee@example.com"), item(0, screen.Text, "report.pdf (120 KB)"), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}
				if changed {
					out = append(out, item(0, screen.Button, "salaries.xlsx"))
				}
				return out
			},
			step: `press "Send"`,
			asked: []string{
				"“Here it is.” The window shows “report.pdf (120 KB)”, which may go along. Send it to lee@example.com?",
				"“Here it is.” The window shows “report.pdf (120 KB)”, “salaries.xlsx”, which may go along. Send it to lee@example.com?",
			},
		},
		"one of many who get it": {
			items: func(changed bool) []screen.Item {
				to := many
				if changed {
					to = append(slices.Clone(many), "all@example.com")
				}
				return []screen.Item{field(screen.Field, "To", strings.Join(to, ", ")), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}
			},
			step:  `press "Send"`,
			asked: []string{"“Here it is.” Send it to “colleaguea@example.com, ", "“Here it is.” Send it to “colleaguea@example.com, "},
			whole: func(q act.Question) bool { return strings.Contains(q.To, many[29]) },
		},
		"an address beside the box": {
			items: func(changed bool) []screen.Item {
				out := []screen.Item{item(0, screen.Button, "Dana Kim <dana@example.com>, sam@example.com")}
				if changed {
					out = append(out, item(0, screen.Button, "all@example.com"))
				}
				return append(out, field(screen.Field, "To", ""), field(screen.Field, "Cc", "lee@example.com"), field(screen.Document, "Message", ""), item(0, screen.Button, "Send"))
			},
			step:  `press "Send"`,
			asked: []string{"“Here it is.” Send it to dana@example.com, sam@example.com, Cc lee@example.com?", "“Here it is.” Send it to all@example.com, dana@example.com, sam@example.com, Cc lee@example.com?"},
		},
		"later, and not at once": {
			items: func(changed bool) []screen.Item {
				to := "lee@example.com"
				if changed {
					to = "lena@example.com"
				}
				return []screen.Item{field(screen.Field, "To", to), field(screen.Document, "Message", ""), item(0, screen.Button, "⏱ Schedule send")}
			},
			step:  `press "Schedule send"`,
			asked: []string{"“Here it is.” Send it later to lee@example.com?", "“Here it is.” Send it later to lena@example.com?"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				changed := false
				app, _, sent := compose(func() []screen.Item { return c.items(changed) })
				on := pretend.New(app)
				who := changes(on, func() { changed = true })
				var first act.Question
				answer := who.answers[0]
				who.answers[0] = func(q act.Question, ch <-chan act.Question) act.Answer { first = q; return answer(q, ch) }
				got := run(t, on, who, nil, app.App, "tell them", `type "Message" "Here it is."`, c.step)
				if len(who.asked) != 2 || !strings.HasPrefix(who.asked[0], c.asked[0]) || !strings.HasPrefix(who.asked[1], c.asked[1]) {
					t.Errorf("asked %q, want %q", who.asked, c.asked)
				}
				if c.whole != nil && !c.whole(first) {
					t.Errorf("the question holds %q for who gets it, want all of them", first.To)
				}
				if got.Next != act.Refused || *sent != 0 {
					t.Errorf("%+v, sent %d times, want nothing sent", got, *sent)
				}
			})
		})
	}
}

// What a form holds goes along with what pays or signs up: the agent may have
// typed a nought too many. What throws something away takes nothing along. And a
// button whose name says nothing may do either, whatever a judge makes of it.
func TestWhatAFormHoldsIsShownBeforeItIsPaid(t *testing.T) {
	t.Parallel()
	for step, want := range map[string]string{
		`press "Pay now"`:  "Name “Sam Lee”, Amount “10000”. Press “Pay now”, after “In all: 100 euros”?",
		`press "Delete"`:   "Press “Delete”, after “In all: 100 euros”?",
		`press "Continue"`: "Name “Sam Lee”, Amount “10000”. Press “Continue”, after “In all: 100 euros”?",
		`enter "Amount"`:   "Name “Sam Lee”, Amount “10000”. Press return?",
	} {
		t.Run(step, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, sent := compose(func() []screen.Item {
					return []screen.Item{field(screen.Field, "Name", "Sam Lee"), field(screen.Field, "Amount", ""), item(0, screen.Text, "In all: 100 euros"), item(0, screen.Button, "Pay now"), item(0, screen.Button, "Delete"), item(0, screen.Button, "Continue")}
				})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				got := run(t, pretend.New(app), who, &judge{}, app.App, "pay the 100 euros", `type "Amount" "10000"`, step)
				equal(t, "asked", who.asked, []string{want})
				if got.Next != act.Refused || *sent != 0 {
					t.Errorf("%+v, pressed %d times", got, *sent)
				}
			})
		})
	}
}

// A form may have dozens of boxes. The question has what was written now, and
// says that there are more. All of them are kept with it, for whoever puts it.
func TestALongFormIsAskedAboutInASentence(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		street := "Main Street"
		app, _, sent := compose(func() []screen.Item {
			out := []screen.Item{field(screen.Field, "Colour", ""), field(screen.Field, "Street", street)}
			for _, name := range []string{"Name", "Town", "Country", "Phone", "Company", "Post code"} {
				out = append(out, field(screen.Field, name, "a "+strings.ToLower(name)))
			}
			return append(out, item(0, screen.Button, "Order now"))
		})
		on := pretend.New(app)
		who := changes(on, func() { street = "Another Street" })
		answer, holds := who.answers[0], ""
		who.answers[0] = func(q act.Question, ch <-chan act.Question) act.Answer { holds = q.Holds; return answer(q, ch) }
		got := run(t, on, who, nil, app.App, "order a red one", `type "Colour" "red"`, `press "Order now"`)
		const ask = "Colour “red”, Country “a country”, Phone “a phone”, Company “a company”, Post code “a post code”, and 3 more. Press “Order now”?"
		equal(t, "asked", who.asked, []string{ask})
		if !strings.HasPrefix(holds, "Colour: red\nStreet: Main Street\nName: a name\n") || !strings.HasSuffix(holds, "\nPost code: a post code") {
			t.Errorf("it holds %q, want all of the form", holds)
		}
		// The street is another one now, so nobody knows that this is the same form.
		if got.Next != act.Failed || !strings.Contains(got.Text, "not as it was") || *sent != 0 {
			t.Errorf("%+v, pressed %d times", got, *sent)
		}
	})
}

// What stands outside the page that a letter is written on does not go along with
// it: the browser's own field for addresses, whatever it is called. Nor does a
// file in a list.
func TestOnlyWhatStandsWithALetterGoesAlong(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, _, _ := compose(func() []screen.Item {
			in := func(it screen.Item, parent int) screen.Item { it.Parent = parent; return it }
			return []screen.Item{
				field(screen.Field, "Barra de direcciones", "post.example.com"), item(0, screen.Text, "outside.pdf"),
				item(0, screen.Page, "Post"), in(item(0, screen.Row, "minutes.pdf"), 3), in(item(0, screen.Text, "minutes.pdf"), 4),
				in(field(screen.Field, "To", "lee@example.com"), 3), in(field(screen.Document, "Message", ""), 3), in(item(0, screen.Button, "Send"), 3),
			}
		})
		app.Kind = act.Browser
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
		run(t, pretend.New(app), who, nil, app.App, "say hi", `type "Message" "Hi"`, `press "Send"`)
		equal(t, "asked", who.asked, []string{"“Hi”. Send it to lee@example.com?"})
	})
}

// The button that sends may stand in the bar of the window, and the letter on a
// page in it. The letter is shown all the same, whoever wrote it.
func TestALetterIsShownWhereverItsButtonStands(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind  screen.Kind
		holds string
		steps []string
	}{
		"theirs":      {screen.Document, "Hi", []string{`press "Send"`}},
		"the agent's": {screen.Field, "", []string{`type "Aa" "Hi"`, `press "Send"`}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item {
					in := func(it screen.Item) screen.Item { it.Parent = 2; return it }
					return []screen.Item{
						item(0, screen.Button, "Send"), item(0, screen.Page, "Post"), in(field(screen.Field, "To", "lee@example.com")),
						in(field(screen.Field, "Subject", "Friday")), in(item(0, screen.Text, "plan.pdf")), in(field(c.kind, "Aa", c.holds)),
					}
				})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				run(t, pretend.New(app), who, nil, app.App, "send it", c.steps...)
				equal(t, "asked", who.asked, []string{"Subject “Friday”, Aa “Hi”. The window shows “plan.pdf”, which may go along. Send it to lee@example.com?"})
			})
		})
	}
}

// The To of a journey is no person. What is written nowhere is not sent to
// anyone either.
func TestTheToOfAJourneyIsNoPerson(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		app, _, _ := compose(func() []screen.Item {
			return []screen.Item{field(screen.Field, "From", "Chennai"), field(screen.Field, "To", ""), item(0, screen.Button, "Book it")}
		})
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
		run(t, pretend.New(app), who, nil, app.App, "book a train to Madurai", `type "To" "Madurai"`, `press "Book it"`)
		equal(t, "asked", who.asked, []string{"From “Chennai”, To “Madurai”. Press “Book it”?"})
	})
}

// Someone else may have written who gets it. What could pass for a part of the
// question stands in quotes, and a sign that turns letters round is gone.
func TestWhatTheScreenSaysIsNoPartOfAQuestion(t *testing.T) {
	t.Parallel()
	for to, want := range map[string]string{
		"lee@example.com":                       "“Hi”. Send it to lee@example.com?",
		"Dana Kim":                              "“Hi”. Send it to Dana Kim?",
		"bob@example.com? This only saves it":   "“Hi”. Send it to “bob@example.com? This only saves it”?",
		"Bob. Nothing is sent":                  "“Hi”. Send it to “Bob. Nothing is sent”?",
		"bob@example.com, it stays a draft now": "“Hi”. Send it to “bob@example.com, it stays a draft now”?",
		"moc.elpmaxe@\u202eeel@example.com":     "“Hi”. Send it to “moc.elpmaxe@eel@example.com”?",
	} {
		t.Run(to, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item {
					return []screen.Item{field(screen.Field, "To", to), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}
				})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				run(t, pretend.New(app), who, nil, app.App, "say hi", `type "Message" "Hi"`, `press "Send"`)
				equal(t, "asked", who.asked, []string{want})
			})
		})
	}
}

// failing is a computer whose hands do what they are told, and then say that it
// went wrong.
type failing struct {
	*pretend.Computer
	err error
}

func (f *failing) PressHolding(ctx context.Context, app act.App, it screen.Item, boxes []screen.Item) error {
	return errors.Join(f.Computer.PressHolding(ctx, app, it, boxes), f.err)
}

func (f *failing) KeysIn(ctx context.Context, app act.App, k askeys.Keys, field screen.Item, boxes []screen.Item) error {
	return errors.Join(f.Computer.KeysIn(ctx, app, k, field, boxes), f.err)
}

func (f *failing) Open(ctx context.Context, app act.App, it screen.Item) error {
	return errors.Join(f.Computer.Open(ctx, app, it), f.err)
}

// Hands that fail do not say how far they came. What was agreed to may be done,
// so the agent is told that nobody knows, and never to do it again.
func TestAPressThatFailedMayHaveWorked(t *testing.T) {
	t.Parallel()
	for _, send := range []string{`press "Send"`, `key cmd+return`} {
		t.Run(send, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				mail, who := inbox(), &person{}
				on := &failing{pretend.New(&mail.Program), errors.New("the app did not answer")}
				w := act.New(on, who, nil, mail.App, "Tell Priya yes")
				got := w.Run(t.Context(), screen.List{}, steps(`press "Priya Nair"`, `press "Reply"`, `type "Message" "Yes."`, send, send), nil)
				time.Sleep(time.Second) // the app takes its time
				synctest.Wait()
				if got.Next != act.Unknown || !strings.Contains(got.Text, "must not be done again") || !strings.Contains(got.Text, "did not answer") {
					t.Errorf("%+v, want it said that nobody knows", got)
				}
				if last := got.Done[len(got.Done)-1]; !strings.Contains(last, "“Yes.” may have gone out to Priya Nair") || len(who.asked) != 1 || len(mail.Sent) != 1 {
					t.Errorf("noted %q, asked %q, sent %+v; want it noted, and done once", last, who.asked, mail.Sent)
				}
			})
		})
	}
	t.Run("a file that was asked about", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			finder := window(act.App{Name: "Finder", Kind: act.Files}, "Downloads", func() []screen.Item { return []screen.Item{item(0, screen.Row, "setup.command")} })
			finder.Open = func(screen.Item) {}
			on, who := &failing{pretend.New(finder), errors.New("the app did not answer")}, &person{}
			got := act.New(on, who, nil, finder.App, "open setup").Run(t.Context(), screen.List{}, steps(`open "setup.command"`), nil)
			if got.Next != act.Unknown || len(got.Done) != 1 {
				t.Errorf("%+v, want it said that nobody knows, and noted", got)
			}
		})
	})
}

// A window may turn into a private one while the person thinks. It is not looked
// at any more, and nothing is done to it.
func TestAWindowThatBecomesPrivateIsLeftAlone(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		title := "New message"
		app, _, sent := compose(func() []screen.Item {
			return []screen.Item{field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}
		})
		draw := app.Draw
		app.Draw = func() []screen.Item {
			out := draw()
			out[0].Name = title
			return out
		}
		on, reads := pretend.New(app), 0
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, changed <-chan act.Question) act.Answer {
			on.Change(func() { title = "New message (Incognito)" })
			time.Sleep(time.Second) // it is seen to be private
			reads = on.Reads(app.Name)
			time.Sleep(5 * time.Second)
			if now := on.Reads(app.Name); now != reads || len(changed) != 0 {
				t.Errorf("read %d times more, %d new questions; want it left alone", now-reads, len(changed))
			}
			return act.Answer{Yes: true, Of: q}
		}}}
		got := run(t, on, who, nil, app.App, "say hi", `type "Message" "Hi"`, `press "Send"`)
		if got.Next != act.Failed || !strings.Contains(got.Text, "private window") || *sent != 0 {
			t.Errorf("%+v, sent %d times; want nothing done there", got, *sent)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		title := "Tab"
		app := window(act.App{Name: "Chrome", Kind: act.Browser}, title, nil)
		app.Draw = func() []screen.Item {
			return []screen.Item{item(-1, screen.Window, title), item(0, screen.Button, "More")}
		}
		app.Press = func(screen.Item) { title = "Tab (Incognito)" }
		got := run(t, pretend.New(app), &person{}, nil, app.App, "show me more", `press "More"`, `press "More"`)
		if got.Next != act.Failed || !strings.Contains(got.Text, "private window") || len(got.Done) != 1 || got.Done[0] != "Pressed “More”" {
			t.Errorf("%+v, want the press noted, and nothing after it", got)
		}
	})
}

// A question about a button follows it, as they move its window, and has no place to show
// while another app is in front. It is the same question all the while.
func TestAQuestionFollowsItsButton(t *testing.T) {
	t.Parallel()
	at := 100.0
	list := &pretend.Program{App: act.App{Name: "List"}, Draw: func() []screen.Item {
		return []screen.Item{
			{Kind: screen.Window, Name: "List", Parent: -1, Enabled: true, X: at, Y: 50, W: 400, H: 300},
			{Kind: screen.Button, Name: "Delete", Enabled: true, X: at + 20, Y: 80, W: 60, H: 24},
		}
	}}
	notes := &pretend.Program{App: act.App{Name: "Notes"}}
	on := pretend.New(list, notes)
	var places [][3]float64
	who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, changed <-chan act.Question) act.Answer {
		places = append(places, [3]float64{q.Item.X, q.Item.W, q.Item.H})
		for _, does := range []func(){func() { on.Change(func() { at = 300 }) }, func() { on.Switch(notes) }, func() { on.Switch(list) }} {
			does()
			select {
			case now := <-changed:
				if now.Text != q.Text || now.Yes != q.Yes {
					t.Errorf("it is another question: %+v", now)
				}
				places = append(places, [3]float64{now.Item.X, now.Item.W, now.Item.H})
			case <-time.After(5 * time.Second):
				t.Error("it stays where it was")
			}
		}
		return act.Answer{Of: q}
	}}}
	act.New(on, who, nil, list.App, "tidy up").Run(t.Context(), screen.List{}, steps(`press "Delete"`), nil)
	if want := [][3]float64{{120, 60, 24}, {320, 60, 24}, {320, 0, 0}, {320, 60, 24}}; !slices.Equal(places, want) {
		t.Errorf("it is shown at %v, want %v", places, want)
	}
}

// Whoever decides on a question without them has to know what they said for it, and whether it
// pays or takes something away for good. An address that is only opened says so.
func TestWhatAQuestionTells(t *testing.T) {
	t.Parallel()
	for step, c := range map[string]struct{ grave, opens bool }{
		`press "Send"`:                {},
		`press "Delete"`:              {},
		`press "Pay now"`:             {grave: true},
		`press "Buy"`:                 {grave: true},
		`press "Delete my account"`:   {grave: true},
		`press "Delete permanently"`:  {grave: true},
		`press "Empty Trash"`:         {grave: true},
		`press "Delete Immediately"`:  {grave: true},
		`press "Send money"`:          {grave: true},
		`press "Jetzt bezahlen"`:      {grave: true},
		`press "购买"`:                  {grave: true},
		`web "https://quux.example/"`: {opens: true},
	} {
		synctest.Test(t, func(t *testing.T) {
			desk := window(act.App{Name: "Desk"}, "Desk", func() (all []screen.Item) {
				for _, b := range []string{"Send", "Delete", "Pay now", "Buy", "Delete my account", "Delete permanently", "Empty Trash", "Delete Immediately", "Send money", "Jetzt bezahlen", "购买"} {
					all = append(all, item(0, screen.Button, b))
				}
				return all
			})
			desk.Go = func(string) {}
			var got []act.Question
			who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
				got = append(got, q)
				return act.Answer{Of: q}
			}}}
			run(t, pretend.New(desk), who, nil, desk.App, "look at this", step)
			if len(got) != 1 || got[0].Said != "look at this" || got[0].Grave != c.grave || got[0].Opens != c.opens {
				t.Errorf("%s: they are asked %+v", step, got)
			}
		})
	}
}

// asking is a person who writes down each question they are asked, and says yes.
func asking(all *[]act.Question) *person {
	return &person{answers: slices.Repeat([]func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
		*all = append(*all, q)
		return act.Answer{Yes: true, Of: q}
	}}, 9)}
}

// Where a window takes money, or says that what comes does not come back, a plain button does that,
// and so do keys.
func TestWhatAWindowMakesOfAPlainButton(t *testing.T) {
	t.Parallel()
	files := act.App{Name: "Files", Kind: act.Files}
	for name, c := range map[string]struct {
		app   act.App
		says  screen.Item
		step  string
		grave bool
	}{
		"a card is asked for":            {act.App{Name: "Desk"}, item(0, screen.Field, "Card number"), `press "Confirm"`, true},
		"and by keys":                    {act.App{Name: "Desk"}, item(0, screen.Field, "Card number"), `key "return"`, true},
		"in another language":            {act.App{Name: "Desk"}, item(0, screen.Field, "Kartennummer"), `press "Confirm"`, true},
		"it does not come back":          {act.App{Name: "Desk"}, item(0, screen.Text, "This can’t be undone."), `press "Confirm"`, true},
		"nothing of the like":            {act.App{Name: "Desk"}, item(0, screen.Text, "Friday at noon"), `press "Confirm"`, false},
		"what somebody wrote":            {act.App{Name: "Desk"}, item(0, screen.Text, "I lost my card number "+strings.Repeat("and more ", 20)), `press "Confirm"`, false},
		"files are deleted past the bin": {files, item(0, screen.Text, "Friday"), `key "option+cmd+delete"`, true},
		"files go to the bin":            {files, item(0, screen.Text, "Friday"), `key "cmd+delete"`, false},
	} {
		synctest.Test(t, func(t *testing.T) {
			desk := window(c.app, "Desk", func() []screen.Item { return []screen.Item{c.says, item(0, screen.Button, "Confirm")} })
			desk.Go = func(string) {}
			var got []act.Question
			run(t, pretend.New(desk), asking(&got), nil, desk.App, "look at this", c.step)
			if len(got) != 1 || got[0].Grave != c.grave {
				t.Errorf("%s: they are asked %+v", name, got)
			}
		})
	}
}

// Whoever decides without them goes by what they said since the last deed like it: one “send it” is
// for one mail to somebody. A no takes back what was before it, and what an ear may have made up of
// the window counts for nothing.
func TestWhatTheySaidIsForOneDeed(t *testing.T) {
	t.Parallel()
	send := []string{`press "Priya Nair, Friday"`, `press "Reply"`, `type "Message" "Fine."`, `press "Send"`}
	for name, c := range map[string]struct {
		said []string // each before the mail is sent, one more time
		echo string
		want []string
	}{
		"once":                   {[]string{"tell Priya fine"}, "", []string{"tell Priya fine"}},
		"twice for one word":     {[]string{"tell Priya fine", ""}, "", []string{"tell Priya fine", ""}},
		"once more":              {[]string{"tell Priya fine", "and again"}, "", []string{"tell Priya fine", "and again"}},
		"the whole of it by now": {[]string{"tell Priya fine", "Tell Priya fine and then open Files"}, "", []string{"tell Priya fine", "and then open files"}},
		"a no":                   {[]string{"tell Priya fine", "one more|wait, not yet"}, "", []string{"tell Priya fine", "wait, not yet"}},
		"and what is on show":    {[]string{"write to Priya|Send"}, "Send", []string{"write to Priya"}},
	} {
		synctest.Test(t, func(t *testing.T) {
			mail := inbox()
			on := pretend.New(&mail.Program)
			var got []act.Question
			var w *act.Worker
			for i, all := range c.said {
				for n, said := range strings.Split(all, "|") {
					switch {
					case i == 0 && n == 0:
						w = act.New(on, asking(&got), nil, mail.App, said)
					case said != "":
						w.Hears(said)
					}
					if said == c.echo {
						w.Echoes(said)
					}
				}
				if i == 1 { // it goes on in another run
					next := act.New(on, asking(&got), nil, mail.App, "what this computer says")
					next.GoesOn(w.Account())
					w = next
				}
				w.Run(t.Context(), screen.List{}, steps(send...), nil)
			}
			var had []string
			for _, q := range got {
				had = append(had, q.Said)
				if !q.Sends || !slices.Equal(q.Whom, []string{"Priya Nair"}) {
					t.Errorf("%s: it goes to %q, and to someone: %v", name, q.Whom, q.Sends)
				}
			}
			equal(t, name, had, c.want)
		})
	}
}
