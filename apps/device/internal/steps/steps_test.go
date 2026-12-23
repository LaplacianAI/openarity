package steps

import (
	"errors"
	"strings"
	"testing"
)

func item(n int) Target         { return Target{Item: n} }
func name(s string) Target      { return Target{Name: s} }
func point(x, y float64) Target { return Target{Point: true, X: x, Y: y} }

func TestAStepIsReadHoweverAModelWritesIt(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]Step{
		`press 12`:                        {Verb: Press, On: item(12)},
		`press #12`:                       {Verb: Press, On: item(12)},
		`press item 12 of the list`:       {Verb: Press, On: item(12)},
		`press "Reply"`:                   {Verb: Press, On: name("Reply")},
		`- press “Reply”`:                 {Verb: Press, On: name("Reply")},
		"`press 4`":                       {Verb: Press, On: item(4)},
		`press 4             # open it`:   {Verb: Press, On: item(4)},
		`enter 3`:                         {Verb: Enter, On: item(3)},
		`2. type 14 "Friday works."`:      {Verb: Type, On: item(14), Text: "Friday works."},
		`type "Message" "He said \"hi\""`: {Verb: Type, On: name("Message"), Text: `He said "hi"`},
		`type 3 "one\ntwo"`:               {Verb: Type, On: item(3), Text: "one\ntwo"},
		`type 13 "The build looks great" "Looks good"`: {Verb: Type, On: item(13), Text: "Looks good"},
		`type 13 ""`:                           {Verb: Type, On: item(13)},
		`type 13 "50% \d off"`:                 {Verb: Type, On: item(13), Text: `50% \d off`},
		`type 13 "item 5  #1"`:                 {Verb: Type, On: item(13), Text: "item 5  #1"},
		`add 14 "\nmilk"`:                      {Verb: Add, On: item(14), Text: "\nmilk"},
		`open 12`:                              {Verb: Open, On: item(12)},
		`open "Safari"`:                        {Verb: Open, Text: "Safari"},
		`open Safari`:                          {Verb: Open, Text: "Safari"},
		`open "report.pdf"`:                    {Verb: Open, Text: "report.pdf"},
		`open "2024 plan"`:                     {Verb: Open, Text: "2024 plan"},
		`click 12`:                             {Verb: Click, On: item(12)},
		`double click 12`:                      {Verb: DoubleClick, On: item(12)},
		`right-click "Dana Kim"`:               {Verb: RightClick, On: name("Dana Kim")},
		`click 640,380 "the red circle"`:       {Verb: Click, On: point(640, 380), Text: "the red circle"},
		`click (640, 380)`:                     {Verb: Click, On: point(640, 380)},
		`click 0,0`:                            {Verb: Click, On: point(0, 0)},
		`drag 12 to 15`:                        {Verb: Drag, On: item(12), To: item(15)},
		`drag 200,300 to 480,300 "the slider"`: {Verb: Drag, On: point(200, 300), To: point(480, 300), Text: "the slider"},
		`scroll down`:                          {Verb: Scroll, Text: "down"},
		`menu "View > Zoom In"`:                {Verb: Menu, Text: "View > Zoom In"},
		`key cmd+y`:                            {Verb: Key, Text: "cmd+y"},
		`web "https://example.com/a?b=1#c"`:    {Verb: Web, Text: "https://example.com/a?b=1#c"},
		`look`:                                 {Verb: Look},
		`see`:                                  {Verb: See},
		`say "Done."`:                          {Verb: Say, Text: "Done."},
		`say Done.`:                            {Verb: Say, Text: "Done."},
	} {
		got, err := Parse(line)
		if err != nil || got != want {
			t.Errorf("%s\n  is   %+v, %v\n  want %+v", line, got, err, want)
			continue
		}
		if again, err := Parse(got.String()); err != nil || again != got {
			t.Errorf("%s is written %s, which reads as %+v, %v", line, got, again, err)
		}
	}
}

// Words are for the person. A step that cannot be read stops the job, as what
// comes after it may count on it.
func TestWordsAndUnclearStepsAreToldApart(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]error{
		``: ErrWords, `I will open the mail now.`: ErrWords, `Pressing it`: ErrWords, `look at item 3`: ErrWords, `see you`: ErrWords,
		`pressure is high`: ErrWords, `say`: ErrWords, "```": ErrWords,
		`press`: ErrUnclear, `press 0`: ErrUnclear, `press the button`: ErrUnclear, `press ""`: ErrUnclear, `type 14`: ErrUnclear,
		`type 14 Friday works`: ErrUnclear, `type "Message"`: ErrUnclear, `scroll left`: ErrUnclear, `drag 12`: ErrUnclear, `drag 12 to`: ErrUnclear,
		`click somewhere`: ErrUnclear, `press 640,380`: ErrUnclear, `menu`: ErrUnclear, `web ""`: ErrUnclear, `press 99999999999999999999`: ErrUnclear,
	} {
		if got, err := Parse(line); !errors.Is(err, want) || got != (Step{}) {
			t.Errorf("%q is %+v, %v; want %v", line, got, err, want)
		}
	}
}

// A model can write any character there is, and one of them could be a key: an
// escape, or the return that sends a message.
func TestATextHoldsNoKeys(t *testing.T) {
	t.Parallel()

	got, err := Parse(`type 3 "one\r\ntwo\x1b[A\x03\tthree"`)
	if err != nil || got.Text != "one\ntwo[A\tthree" {
		t.Errorf("text = %q, %v", got.Text, err)
	}
}

func FuzzParseNeverFails(f *testing.F) {
	for _, s := range []string{`press 12`, `type "a" "b\"c"`, `drag 1,2 to 3,4 "x"`, `say "\u00e9"`, "press \"\\", `web "%zz"`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := Parse(s)
		if err != nil && !errors.Is(err, ErrWords) && !errors.Is(err, ErrUnclear) {
			t.Fatalf("%q: %v is neither of the two", s, err)
		}
		if err == nil && strings.ContainsAny(got.Text, "\x1b\x03\r") {
			t.Fatalf("%q lets a key through: %q", s, got.Text)
		}
	})
}

func TestKeysAreReadHoweverAModelWritesThem(t *testing.T) {
	t.Parallel()

	for s, want := range map[string]Keys{
		"cmd+y": {"y", Main}, "Command-Y": {"y", Main}, "⌘Y": {"y", Main}, "cmd+shift+T": {"t", Main | Shift}, "⇧⌘T": {"t", Main | Shift},
		"ctrl+tab": {"tab", Control}, "esc": {"esc", 0}, "Enter": {"return", 0}, "cmd+[": {"[", Main}, "opt+left arrow": {"left", Option},
		"cmd+-": {"-", Main}, "cmd+delete": {"delete", Main}, "-": {"-", 0}, "page down": {"page down", 0}, "ctrl + right": {"right", Control},
	} {
		got, ok := ParseKeys(s)
		if !ok || got != want {
			t.Errorf("%q is %+v (%v), want %+v", s, got, ok, want)
			continue
		}
		if again, ok := ParseKeys(got.String()); !ok || again != got {
			t.Errorf("%q is written %q, which reads as %+v", s, got, again)
		}
	}
	for _, s := range []string{"", "cmd", "cmd+", "press y", "cmd+yy", "hello", "cmd+a+b", "f13", "é"} {
		if got, ok := ParseKeys(s); ok {
			t.Errorf("%q was read as %+v", s, got)
		}
	}
}

func TestOnlySomeKeysJustMoveAbout(t *testing.T) {
	t.Parallel()

	for s, want := range map[string]bool{
		"esc": true, "tab": true, "shift+tab": true, "page down": true, "cmd+left": true,
		"cmd+tab": false, "ctrl+tab": false, "return": false, "space": false, "delete": false, "y": false,
	} {
		if k, ok := ParseKeys(s); !ok || k.Moves() != want {
			t.Errorf("%s moves about: %v, want %v", s, k.Moves(), want)
		}
	}
}
