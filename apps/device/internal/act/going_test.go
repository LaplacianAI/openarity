package act_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LaplacianAI/openarity/apps/device/internal/act"
	"github.com/LaplacianAI/openarity/apps/device/internal/act/pretend"
	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// letter is what a mail has, with Send, and what stands around it.
func letter(to string, around ...screen.Item) []screen.Item {
	return append([]screen.Item{field(screen.Field, "To", to), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")}, around...)
}

func ticked(k screen.Kind, name string, on bool) screen.Item {
	it := item(0, k, name)
	if it.State = screen.Off; on {
		it.State = screen.On
	}
	return it
}

func shows(name, value string) screen.Item {
	it := item(0, screen.Button, name)
	it.Value = value
	return it
}

// A yes is to how it is set as well: what is ticked or chosen, whom it is from,
// and when it goes. What changes by itself beside it is no reason to ask twice:
// in a chat something always does.
func TestAYesCountsForHowItIsSet(t *testing.T) {
	t.Parallel()
	either := func(changed bool, now, then string) string {
		if changed {
			return then
		}
		return now
	}
	for name, c := range map[string]struct {
		around func(changed bool) []screen.Item
		set    []string // what is shown of it, before and after; none where nothing is asked anew
	}{
		"a checkbox": {
			func(on bool) []screen.Item { return []screen.Item{ticked(screen.Checkbox, "Ask for a receipt", on)} },
			[]string{"Ask for a receipt: off", "Ask for a receipt: on"},
		},
		"a choice": {
			func(on bool) []screen.Item { return []screen.Item{ticked(screen.Choice, "High priority", on)} },
			[]string{"High priority: off", "High priority: on"},
		},
		"whom it is from, by its name": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "From: me@example.com", "From: ceo@example.com"))}
		}, []string{"From: me@example.com", "From: ceo@example.com"}},
		"whom it is from, as chosen": {func(changed bool) []screen.Item {
			return []screen.Item{shows("From", either(changed, "Personal", "Company"))}
		}, []string{"From: Personal", "From: Company"}},
		"when it goes": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "Tomorrow at 8:00", "Monday at 9:00"))}
		}, []string{"Tomorrow at 8:00", "Monday at 9:00"}},
		"when it goes, in full": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "Fri, Dec 25, 9:00 AM", "Thu, Dec 31, 9:00 AM"))}
		}, []string{"Fri, Dec 25, 9:00 AM", "Thu, Dec 31, 9:00 AM"}},
		"when it goes, in a text": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, either(changed, "Scheduled for 8:00", "Scheduled for 23:00"))}
		}, []string{"Scheduled for 8:00", "Scheduled for 23:00"}},
		"whom it is from, beside its name": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, "From"), item(0, screen.Text, either(changed, "Personal", "Company"))}
		}, []string{"From: Personal", "From: Company"}},
		"whom it is from, who gets it too": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, either(changed, "From: lee@example.com", "From: eve@example.com"))}
		}, []string{"From: lee@example.com", "From: eve@example.com"}},
		"who hears the answer": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, "Reply to"), item(0, screen.Text, either(changed, "Me", "The whole team"))}
		}, []string{"Reply to: Me", "Reply to: The whole team"}},
		"a choice with no name": {func(changed bool) []screen.Item {
			return []screen.Item{shows("", either(changed, "Personal", "Company"))}
		}, []string{"Personal", "Company"}},
		"a number that was chosen": {func(changed bool) []screen.Item {
			return []screen.Item{shows("Copies", either(changed, "10", "100"))}
		}, []string{"Copies: 10", "Copies: 100"}},
		"the day it goes": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, either(changed, "Scheduled for Dec 25", "Scheduled for Dec 31"))}
		}, []string{"Scheduled for Dec 25", "Scheduled for Dec 31"}},
		"the day it goes, on a button": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "Friday, Dec 25", "Thursday, Dec 31"))}
		}, []string{"Friday, Dec 25", "Thursday, Dec 31"}},
		"the weekday it goes": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "Send on Monday", "Send on Friday"))}
		}, []string{"Send on Monday", "Send on Friday"}},
		"a date in figures": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "2026-12-25 09:00", "2026-12-31 09:00"))}
		}, []string{"2026-12-25 09:00", "2026-12-31 09:00"}},
		"the how manieth": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Button, either(changed, "Dec 25th, 9:00 AM", "Dec 31st, 9:00 AM"))}
		}, []string{"Dec 25th, 9:00 AM", "Dec 31st, 9:00 AM"}},
		"when it goes, beside its name": {func(changed bool) []screen.Item {
			return []screen.Item{item(0, screen.Text, "Send at:"), item(0, screen.Text, either(changed, "Dec 25, 9:00", "Dec 31, 9:00"))}
		}, []string{"Send at: Dec 25, 9:00", "Send at: Dec 31, 9:00"}},

		"clocks": {func(changed bool) []screen.Item {
			at := either(changed, "10:20", "10:21")
			return []screen.Item{item(0, screen.Text, at), item(0, screen.Button, at), item(0, screen.Text, "Today "+at)}
		}, nil},
		"who is typing, and what counts": {func(changed bool) []screen.Item {
			return []screen.Item{
				item(0, screen.Text, either(changed, "Lee is online", "Lee is typing…")), item(0, screen.Text, either(changed, "Offer ends in 30s", "Offer ends in 29s")),
				item(0, screen.Button, either(changed, "3 replies", "4 replies")), item(0, screen.Button, either(changed, "Kim, see you Friday, 10:20", "Kim, or tomorrow?, 10:21")),
			}
		}, nil},
		"what counts on a button": {func(changed bool) []screen.Item {
			return []screen.Item{
				shows("👍", either(changed, "1", "2")), shows("❤️", either(changed, "1", "2")), shows("Inbox", either(changed, "3", "4")),
				shows("Files", either(changed, "3 new", "4 new")), shows("Chats", either(changed, "3", "4")), shows("Updated", either(changed, "5 min", "6 min")),
				shows("Cloud", either(changed, "2 min ago", "3 min ago")), item(0, screen.Button, either(changed, "Today", "Yesterday")),
			}
		}, nil},
		"another row": {func(changed bool) []screen.Item {
			if !changed {
				return nil
			}
			in := ticked(screen.Checkbox, "Select", true)
			in.Parent = 4
			return []screen.Item{item(0, screen.Row, "Kim"), in}
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				changed := false
				app, _, sent := compose(func() []screen.Item { return letter("lee@example.com", c.around(changed)...) })
				on := pretend.New(app)
				who := changes(on, func() { changed = true })
				var set []string
				for i, answer := range who.answers {
					who.answers[i] = func(q act.Question, ch <-chan act.Question) act.Answer {
						set = append(set, strings.Join(q.Set, "; "))
						return answer(q, ch)
					}
				}
				run(t, on, who, nil, app.App, "tell Lee", `type "Message" "Here it is."`, `press "Send"`)
				want, times := c.set, 0
				if want == nil {
					want, times = []string{""}, 1
				}
				equal(t, "it is set", set, want)
				if *sent != times {
					t.Errorf("sent %d times, want %d", *sent, times)
				}
			})
		})
	}
}

// Above the fields stands what was written before, each with its sender and its
// time, under a search perhaps. It says nothing of the letter below it, whatever it
// speaks of, and new ones may come. What says when this one goes stands under them,
// or on a button.
func TestWhatWasWrittenBeforeSaysNothingOfThisOne(t *testing.T) {
	t.Parallel()
	before := []screen.Item{
		item(0, screen.Field, "Search mail"), item(0, screen.Text, "Dana Kim <dana@example.com>"), item(0, screen.Text, "Dec 24, 9:00 AM"),
		item(0, screen.Text, "Is the review still scheduled for Friday?"), item(0, screen.Text, "From: everyone@example.com"),
	}
	for name, c := range map[string]struct {
		now, then []screen.Item // under the fields, and once it changed
		asked     []string
		sent      int
		day       []string // on a button above them, and once it changed
	}{
		"nothing": {nil, nil, []string{"“Hi”. Send it to lee@example.com?"}, 1, nil},
		"on a button": {nil, nil, []string{
			"“Hi”. The window says “Thu, Dec 31, 9:00 AM”. Send it to lee@example.com?",
			"“Hi”. The window says “Fri, Jan 1, 9:00 AM”. Send it to lee@example.com?",
		}, 0, []string{"Thu, Dec 31, 9:00 AM", "Fri, Jan 1, 9:00 AM"}},
		"when it goes": {
			[]screen.Item{item(0, screen.Text, "Message scheduled for Dec 24")},
			[]screen.Item{item(0, screen.Text, "Message scheduled for Dec 31")},
			[]string{
				"“Hi”. The window says “Message scheduled for Dec 24”. Send it to lee@example.com?",
				"“Hi”. The window says “Message scheduled for Dec 31”. Send it to lee@example.com?",
			},
			0, nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				changed := false
				app, _, sent := compose(func() []screen.Item {
					above, below, at := slices.Clone(before), c.now, 0
					if changed {
						above, below, at = append(above, item(0, screen.Text, "Dec 25, 10:00 AM"), item(0, screen.Text, "Will be sent on Monday")), c.then, 1
					}
					if c.day != nil {
						above = append(above, item(0, screen.Button, c.day[at]))
					}
					return append(append(above, letter("lee@example.com")...), below...)
				})
				on := pretend.New(app)
				who := changes(on, func() { changed = true })
				run(t, on, who, nil, app.App, "tell Lee", `type "Message" "Hi"`, `press "Send"`)
				equal(t, "asked", who.asked, c.asked)
				if *sent != c.sent {
					t.Errorf("sent %d times, want %d", *sent, c.sent)
				}
			})
		})
	}
}

// A question is read out, so it says three times at most when something goes. All
// of it is kept with it.
func TestAQuestionSaysOnlySoOftenWhenItGoes(t *testing.T) {
	t.Parallel()
	for want, days := range map[string][]string{
		"It says one more thing about when it goes. ": {"Monday", "Tuesday", "Wednesday", "Thursday"},
		"It says 2 more things about when it goes. ":  {"Monday", "Tuesday", "Wednesday", "Thursday", "Friday"},
		"The window says “Send on Wednesday”. ":       {"Monday", "Tuesday", "Wednesday"},
	} {
		synctest.Test(t, func(t *testing.T) {
			app, _, _ := compose(func() []screen.Item {
				var around []screen.Item
				for _, day := range days {
					around = append(around, item(0, screen.Button, "Send on "+day))
				}
				return letter("lee@example.com", around...)
			})
			who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, ch <-chan act.Question) act.Answer {
				if n := strings.Count(q.Text, "The window says"); n != 3 || len(q.Set) != len(days) || !strings.Contains(q.Text, want+"Send it") {
					t.Errorf("%q says it %d times, and %q is kept; want three, then %q, and all %d", q.Text, n, q.Set, want, len(days))
				}
				return no(q, ch)
			}}}
			run(t, pretend.New(app), who, nil, app.App, "tell Lee", `type "Message" "Hi"`, `press "Send"`)
			if len(who.asked) != 1 {
				t.Errorf("asked %q, want one question", who.asked)
			}
		})
	}
}

// The last look is at who gets it and at what is ticked as well, at the press
// itself.
func TestTheLastLookIsAtAllThatIsSet(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		items func(changed bool) []screen.Item
		asked string // the second time
	}{
		"who gets it": {func(changed bool) []screen.Item {
			to := "lee@example.com"
			if changed {
				to = "eve@example.com"
			}
			return letter(to)
		}, "“Here it is.” Send it to eve@example.com?"},
		"what is ticked": {func(changed bool) []screen.Item {
			return letter("lee@example.com", ticked(screen.Checkbox, "Everyone in the company", changed))
		}, "“Here it is.” “Everyone in the company” is on. Send it to lee@example.com?"},
		"who stands beside the field": {func(changed bool) []screen.Item {
			chip := item(0, screen.Text, "lee@example.com")
			if changed {
				chip = item(0, screen.Text, "eve@example.com")
			}
			return append([]screen.Item{chip}, letter("")...)
		}, "“Here it is.” Send it to eve@example.com?"},
		"when it goes": {func(changed bool) []screen.Item {
			if !changed {
				return letter("lee@example.com")
			}
			return letter("lee@example.com", item(0, screen.Text, "Scheduled for 8:00"))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				looks, changed := -1, false
				app, _, sent := compose(func() []screen.Item {
					if looks >= 0 {
						if looks++; looks == 2 { // the first is to see how things stand
							changed = true
						}
					}
					return c.items(changed)
				})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, _ <-chan act.Question) act.Answer {
					looks = 0
					return act.Answer{Yes: true, Of: q}
				}, no}}
				got := run(t, pretend.New(app), who, nil, app.App, "tell Lee", `type "Message" "Here it is."`, `press "Send"`)
				if c.asked == "" { // what comes new in that moment is not seen, a known limit
					equal(t, "asked", who.asked, []string{"“Here it is.” Send it to lee@example.com?"})
					return
				}
				equal(t, "asked", who.asked, []string{"“Here it is.” Send it to lee@example.com?", c.asked})
				if got.Next != act.Refused || *sent != 0 {
					t.Errorf("%+v, sent %d times, want nothing sent", got, *sent)
				}
			})
		})
	}
}

// Whose chat was opened last says who gets a message. It says nothing of who is
// paid: what was opened in a shop is a pair of shoes.
func TestWhatWasOpenedLastIsNotPaid(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		open := ""
		app := window(act.App{Name: "Shop"}, "Shop", func() []screen.Item {
			return []screen.Item{item(0, screen.Row, "Blue shoes, 49 euros"), item(0, screen.Heading, open), field(screen.Field, "Name", "Sam Lee"), item(0, screen.Button, "Pay now")}
		})
		app.Press = func(it screen.Item) { open, _, _ = strings.Cut(it.Label(), ",") }
		who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
		run(t, pretend.New(app), who, nil, app.App, "buy the blue shoes", `press "Blue shoes"`, `press "Pay now"`)
		equal(t, "asked", who.asked, []string{"Name “Sam Lee”. Press “Pay now”?"})
	})
}

// What pays or invites is asked about with all that its form hands in: who it
// is for, wherever the window has them, and a file beside it.
func TestAFormIsAskedAboutWithWhoItIsForAndItsFiles(t *testing.T) {
	t.Parallel()
	to := func(v string) screen.Item { return field(screen.Field, "To", v) }
	amount, note := field(screen.Field, "Amount", "100"), field(screen.Field, "Message", "")
	for name, c := range map[string]struct {
		items []screen.Item
		step  string
		asked string
		to    string
	}{
		"paid":        {[]screen.Item{to("lee@example.com"), amount, note, item(0, screen.Button, "Pay")}, `press "Pay"`, "To lee@example.com, Amount “100”. Press “Pay”?", "lee@example.com"},
		"transferred": {[]screen.Item{to("DE89 3704 0044"), amount, note, item(0, screen.Button, "Transfer")}, `press "Transfer"`, "To DE89 3704 0044, Amount “100”. Press “Transfer”?", "DE89 3704 0044"},
		"invited": {
			[]screen.Item{item(0, screen.Text, "lee@example.com"), to(""), item(0, screen.Button, "Invite")},
			`press "Invite"`,
			"To lee@example.com. Press “Invite”, after “lee@example.com”?", "lee@example.com",
		},
		"invited, under its field": {
			[]screen.Item{to(""), item(0, screen.Text, "lee@example.com"), item(0, screen.Button, "Invite")},
			`press "Invite"`,
			"To lee@example.com. Press “Invite”, after “lee@example.com”?", "lee@example.com",
		},
		"a long one": {[]screen.Item{
			to("lee@example.com"), amount, field(screen.Field, "Name", "a"), field(screen.Field, "Street", "b"), field(screen.Field, "Town", "c"),
			field(screen.Field, "Country", "d"), field(screen.Field, "Phone", "e"), field(screen.Field, "Company", "f"), item(0, screen.Button, "Pay"),
		}, `press "Pay"`, "To lee@example.com, Amount “100”, Town “c”, Country “d”, Phone “e”, Company “f”, and 2 more. Press “Pay”?", "lee@example.com"},
		"a file": {
			[]screen.Item{field(screen.Field, "Name", "Sam Lee"), item(0, screen.Text, "cv.pdf"), item(0, screen.Button, "Apply now")},
			`press "Apply now"`,
			"Name “Sam Lee”. The window shows “cv.pdf”, which may go along. Press “Apply now”?", "",
		},
		"a file, by Return": {
			[]screen.Item{field(screen.Field, "Name", "Sam Lee"), item(0, screen.Text, "cv.pdf"), item(0, screen.Button, "Apply now")},
			`enter "Name"`,
			"Name “Sam Lee”. The window shows “cv.pdf”, which may go along. Press return?", "",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item { return slices.Clone(c.items) })
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, ch <-chan act.Question) act.Answer {
					if q.To != c.to || q.Set != nil {
						t.Errorf("it is for %q, want %q; and set %q, want nothing", q.To, c.to, q.Set)
					}
					return no(q, ch)
				}}}
				run(t, pretend.New(app), who, nil, app.App, "do it", c.step)
				equal(t, "asked", who.asked, []string{c.asked})
			})
		})
	}
}

// A payee who changes after the yes is another payment.
func TestAYesToPayIsForOnePayee(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		payee := "lee@example.com"
		app, _, sent := compose(func() []screen.Item {
			return []screen.Item{field(screen.Field, "To", payee), field(screen.Field, "Amount", "100"), item(0, screen.Button, "Transfer")}
		})
		on := pretend.New(app)
		who := changes(on, func() { payee = "eve@example.com" })
		got := run(t, on, who, nil, app.App, "pay Lee", `press "Transfer"`)
		equal(t, "asked", who.asked, []string{"To lee@example.com, Amount “100”. Press “Transfer”?"})
		// Nobody knows now that this is the same form.
		if got.Next != act.Failed || !strings.Contains(got.Text, "not as it was") || *sent != 0 {
			t.Errorf("%+v, pressed %d times", got, *sent)
		}
	})
}

// A file goes along whatever its kind, and however a window shows it: as a
// text, a button, or a row under the fields. What stands in a list before them,
// or under a box to search in, is what else there is.
func TestAFileBesideALetterIsShownWhateverItIs(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		around func(file string) []screen.Item
		files  []string
	}{
		"a key":       {func(f string) []screen.Item { return letter("lee@example.com", item(0, screen.Text, f)) }, []string{"server.pem", "keys.p12"}},
		"settings":    {func(f string) []screen.Item { return letter("lee@example.com", item(0, screen.Text, f)) }, []string{".env", ".env.local"}},
		"on a button": {func(f string) []screen.Item { return letter("lee@example.com", item(0, screen.Button, f)) }, []string{"keys.p12", "notes.md (2 KB)"}},
		"in a row":    {func(f string) []screen.Item { return letter("lee@example.com", item(0, screen.Row, f)) }, []string{"plan.pdf", "salaries.xlsx"}},
		"before the To": {func(f string) []screen.Item {
			return append([]screen.Item{item(0, screen.Row, f)}, letter("lee@example.com")...)
		}, nil},
		"to search in": {func(f string) []screen.Item {
			return append([]screen.Item{field(screen.Search, "Search files", ""), item(0, screen.Row, f)}, letter("lee@example.com")...)
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				file := "minutes.pdf"
				if c.files != nil {
					file = c.files[0]
				}
				app, _, sent := compose(func() []screen.Item { return c.around(file) })
				on := pretend.New(app)
				who := changes(on, func() {
					if c.files != nil {
						file = c.files[1]
					}
				})
				run(t, on, who, nil, app.App, "tell Lee", `type "Message" "Hi"`, `press "Send"`)
				want, times := []string{"“Hi”. Send it to lee@example.com?"}, 1
				if c.files != nil {
					want, times = nil, 0
					for _, f := range c.files {
						want = append(want, "“Hi”. The window shows “"+f+"”, which may go along. Send it to lee@example.com?")
					}
				}
				equal(t, "asked", who.asked, want)
				if *sent != times {
					t.Errorf("sent %d times, want %d", *sent, times)
				}
			})
		})
	}
}

// Everyone who gets it is named, past the buttons that take them out and the
// pictures beside them.
func TestEveryoneIsNamedPastTheButtonsThatTakeThemOut(t *testing.T) {
	t.Parallel()
	for name, between := range map[string]screen.Item{
		"a word": item(0, screen.Button, "Remove"), "a word and who": item(0, screen.Button, "Delete bob@example.com"), "a sign": item(0, screen.Button, "×"),
		"a letter": item(0, screen.Button, "x"), "nothing": item(0, screen.Button, ""), "a picture": item(0, screen.Image, "Photo of Bob"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item {
					return append([]screen.Item{
						item(0, screen.Text, "eve@example.com"), item(0, screen.Button, "Report"), item(0, screen.Text, "alice@example.com"), between,
						item(0, screen.Text, "bob@example.com"), between,
					}, letter("")...)
				})
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				run(t, pretend.New(app), who, nil, app.App, "tell them", `type "Message" "Hi"`, `press "Send"`)
				equal(t, "asked", who.asked, []string{"“Hi”. Send it to bob@example.com, alice@example.com?"})
			})
		})
	}
}

// Whom a letter is from stands right above who gets it, in most programs. They do
// not get it.
func TestWhoItIsFromDoesNotGetIt(t *testing.T) {
	t.Parallel()
	for name, from := range map[string][]screen.Item{
		"in one":       {item(0, screen.Text, "From: me@example.com")},
		"beside it":    {item(0, screen.Text, "From"), item(0, screen.Text, "me@example.com")},
		"with a colon": {item(0, screen.Text, "From:"), item(0, screen.Button, "me@example.com")},
		"chosen":       {shows("From", "me@example.com")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item { return append(slices.Clone(from), letter("lee@example.com")...) })
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{no}}
				run(t, pretend.New(app), who, nil, app.App, "tell Lee", `type "Message" "Hi"`, `press "Send"`)
				equal(t, "asked", who.asked, []string{"“Hi”. Send it to lee@example.com?"})
			})
		})
	}
}

// How a question is worded: a box's name is quoted where it may pass for a part
// of the question, a subject is not taken for the message, and one that gets a
// copy alone is said to. What a field for a password holds is never in it, and a
// sign that turns letters round is in nothing the person is shown.
func TestAQuestionIsReadAsItIsMeant(t *testing.T) {
	t.Parallel()
	password := field(screen.Password, "Password", "hunter2")
	for name, c := range map[string]struct {
		items []screen.Item
		step  string
		asked string
	}{
		"a plain name":     {[]screen.Item{field(screen.Field, "Post code:", "600001"), item(0, screen.Button, "Pay now")}, `press "Pay now"`, "Post code “600001”. Press “Pay now”?"},
		"a name that asks": {[]screen.Item{field(screen.Field, "OK. Nothing is paid", "100"), item(0, screen.Button, "Pay now")}, `press "Pay now"`, "“OK. Nothing is paid” “100”. Press “Pay now”?"},
		"a subject alone": {
			[]screen.Item{field(screen.Field, "To", "lee@example.com"), field(screen.Field, "Subject", "Friday"), field(screen.Document, "Message", ""), item(0, screen.Button, "Send")},
			`press "Send"`, "Subject “Friday”. Send it to lee@example.com?",
		},
		"a copy alone": {
			[]screen.Item{field(screen.Field, "To", ""), field(screen.Field, "Cc", "lee@example.com"), field(screen.Document, "Message", "Hi"), item(0, screen.Button, "Send")},
			`press "Send"`, "“Hi”. Send it, Cc lee@example.com?",
		},
		"later": {
			[]screen.Item{field(screen.Field, "To", "lee@example.com"), field(screen.Document, "Message", "Hi"), item(0, screen.Text, "Send at:"), item(0, screen.Text, "Dec 31, 9:00"), item(0, screen.Button, "Schedule send")},
			`press "Schedule send"`, "“Hi”. The window says “Send at: Dec 31, 9:00”. Send it later to lee@example.com?",
		},
		"later, with no words": {
			[]screen.Item{field(screen.Field, "To", "lee@example.com"), field(screen.Document, "Message", ""), item(0, screen.Button, "Schedule send")},
			`press "Schedule send"`, "Send later to lee@example.com, with no message?",
		},
		"a password": {[]screen.Item{field(screen.Field, "Name", "Sam"), password, item(0, screen.Button, "Sign up")}, `press "Sign up"`, "Name “Sam”. Press “Sign up”?"},
		"turned round": {
			[]screen.Item{field(screen.Field, "To", "moc.elpmaxe@\u202eeel@example.com"), field(screen.Document, "Message", "\u202eHi"), item(0, screen.Button, "Send")},
			`press "Send"`, "“Hi”. Send it to “moc.elpmaxe@eel@example.com”?",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				app, _, _ := compose(func() []screen.Item { return slices.Clone(c.items) })
				who := &person{answers: []func(act.Question, <-chan act.Question) act.Answer{func(q act.Question, ch <-chan act.Question) act.Answer {
					if all := q.Text + q.Holds + q.To; strings.Contains(all, "\u202e") || strings.Contains(all, "hunter2") {
						t.Errorf("it shows %q", all)
					}
					return no(q, ch)
				}}}
				run(t, pretend.New(app), who, nil, app.App, "do it", c.step)
				equal(t, "asked", who.asked, []string{c.asked})
			})
		})
	}
}

// A chat whose last message speaks of sending only opens. As a row it is not
// asked about. A button may be either, so it is, and what was written is not said
// to have gone out: another chat has an empty box as well.
func TestAnItemThatSpeaksOfSendingMayOnlyOpen(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		it    screen.Item
		asked int
		did   string
	}{
		"a row":           {item(0, screen.Row, "Lee, send me the file, 10:20"), 0, "Pressed “Lee, send me the file, 10:20”"},
		"a row, by day":   {item(0, screen.Row, "Lee, send me the file, 24/12"), 0, "Pressed “Lee, send me the file, 24/12”"},
		"a button":        {item(0, screen.Button, "Lee, send me the file, 10:20"), 1, " may have gone out"},
		"a dated command": {item(0, screen.Button, "Looks good, send it, today"), 1, " may have gone out"},
		"with a weekday":  {item(0, screen.Button, "Lee, send me the file, Tue"), 1, " may have gone out"},
		"Send":            {item(0, screen.Button, "Send"), 1, " has gone out"},
		"Schedule send":   {item(0, screen.Button, "Schedule send"), 1, " is to go out later"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				chat, draft := "Kim", ""
				app := window(act.App{Name: "Chat"}, "Chats", func() []screen.Item {
					return []screen.Item{c.it, field(screen.Document, "Message to "+chat, draft)}
				})
				app.Takes = 50 * time.Millisecond
				app.Write = func(_ screen.Item, text string) { draft = text }
				app.Press = func(screen.Item) { chat, draft = "Lee", "" }
				who := &person{}
				got := run(t, pretend.New(app), who, nil, app.App, "", `type "Message to Kim" "Here it is."`, `press "`+c.it.Name+`"`)
				if len(who.asked) != c.asked || len(got.Done) != 2 || !strings.Contains(got.Done[1], c.did) {
					t.Errorf("asked %q, noted %q; want %d questions and %q", who.asked, got.Done, c.asked, c.did)
				}
			})
		})
	}
}
