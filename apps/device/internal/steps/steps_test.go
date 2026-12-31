package steps

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func item(n int) Target      { return Target{Item: n} }
func name(s string) Target   { return Target{Name: s} }
func at(x, y float64) Target { return Target{Point: true, X: x, Y: y} }

func TestAStepIsReadHoweverAModelWritesIt(t *testing.T) {
	t.Parallel()

	for line, want := range map[string]Step{
		`press 12`:                  {Verb: Press, On: item(12)},
		`press #12`:                 {Verb: Press, On: item(12)},
		`press item 12 of the list`: {Verb: Press, On: item(12)},
		`press "Reply"`:             {Verb: Press, On: name("Reply")},
		`- press “Reply”`:           {Verb: Press, On: name("Reply")},
		"`press 4`":                 {Verb: Press, On: item(4)},
		`Press 3`:                   {Verb: Press, On: item(3)},
		`**press 3**`:               {Verb: Press, On: item(3)},
		`* **Press 3.**`:            {Verb: Press, On: item(3)},
		`**Press 3**.`:              {Verb: Press, On: item(3)},
		"`press 3`.":                {Verb: Press, On: item(3)},
		"**`press 3`**":             {Verb: Press, On: item(3)},
		`**press** 3`:               {Verb: Press, On: item(3)},
		`press 12 "Reply"`:          {Verb: Press, On: Target{Item: 12, Name: "Reply"}},
		`enter 3`:                   {Verb: Enter, On: item(3)},

		`2. type 14 "Friday works."`:                   {Verb: Type, On: item(14), Text: "Friday works."},
		`type "Message" "He said \"hi\""`:              {Verb: Type, On: name("Message"), Text: `He said "hi"`},
		`type 3 "He said “yes” to me"`:                 {Verb: Type, On: item(3), Text: `He said “yes” to me`},
		`type 3 “He said "yes" to me”`:                 {Verb: Type, On: item(3), Text: `He said "yes" to me`},
		`type 3 “He said “yes” to me”`:                 {Verb: Type, On: item(3), Text: `He said “yes” to me`},
		`type 3 "one\ntwo"`:                            {Verb: Type, On: item(3), Text: "one\ntwo"},
		`type 13 "The build looks great" "Looks good"`: {Verb: Type, On: item(13), Text: "Looks good"},
		`**type** 13 "**now**"`:                        {Verb: Type, On: item(13), Text: "**now**"},
		"**type 13 \"a `b`\"**.":                       {Verb: Type, On: item(13), Text: "a `b`"},
		`type 13 "" "new"`:                             {Verb: Type, On: item(13), Text: "new"},
		`type 13 ""`:                                   {Verb: Type, On: item(13)},
		`type 13 "caf\u00e9"`:                          {Verb: Type, On: item(13), Text: "café"},
		`type 13 "50% \d off"`:                         {Verb: Type, On: item(13), Text: `50% \d off`},
		`type 13 "item 5  #1"`:                         {Verb: Type, On: item(13), Text: "item 5  #1"},
		`type 13 “item 5  #1”`:                         {Verb: Type, On: item(13), Text: "item 5  #1"},
		`add 14 "\nmilk"`:                              {Verb: Add, On: item(14), Text: "\nmilk"},
		`type here "Buy milk"`:                         {Verb: Type, On: Target{Here: true}, Text: "Buy milk"},
		`Add here “more”.`:                             {Verb: Add, On: Target{Here: true}, Text: "more"},
		`enter here`:                                   {Verb: Enter, On: Target{Here: true}},
		`type "here" "x"`:                              {Verb: Type, On: name("here"), Text: "x"},

		`open 12`:              {Verb: Open, On: item(12)},
		`open 12 "report.pdf"`: {Verb: Open, On: Target{Item: 12, Name: "report.pdf"}},
		`open "Safari"`:        {Verb: Open, Text: "Safari"},
		`open Safari`:          {Verb: Open, Text: "Safari"},
		`Open System Settings`: {Verb: Open, Text: "System Settings"},
		`open Safari.`:         {Verb: Open, Text: "Safari"},
		`open report.pdf`:      {Verb: Open, Text: "report.pdf"},
		`open "2024 plan"`:     {Verb: Open, Text: "2024 plan"},

		`click 12`:                             {Verb: Click, On: item(12)},
		`double click 12`:                      {Verb: DoubleClick, On: item(12)},
		`right-click "Dana Kim"`:               {Verb: RightClick, On: name("Dana Kim")},
		`click 640,380 "the red circle"`:       {Verb: Click, On: at(640, 380), Text: "the red circle"},
		`click (640, 380)`:                     {Verb: Click, On: at(640, 380)},
		`click 0,0`:                            {Verb: Click, On: at(0, 0)},
		`drag 12 to 15`:                        {Verb: Drag, On: item(12), To: item(15)},
		`drag 200,300 480,300 "onto the cube"`: {Verb: Drag, On: at(200, 300), To: at(480, 300), Text: "onto the cube"},
		`scroll down 412,300`:                  {Verb: Scroll, On: at(412, 300), Text: "down"},
		`key "g" "move it"`:                    {Verb: Key, Text: "g", Why: "move it"},
		`drag 200,300 to 480,300 "the slider"`: {Verb: Drag, On: at(200, 300), To: at(480, 300), Text: "the slider"},

		`drag 10,20 30,40 50,20 "a hill"`:                    {Verb: Drag, On: at(10, 20), To: at(50, 20), Way: "10,20 30,40 50,20", Text: "a hill"},
		`drag 10,20 30,40 / 50,20 60,10 "ears"`:              {Verb: Drag, On: at(10, 20), To: at(60, 10), Way: "10,20 30,40 / 50,20 60,10", Text: "ears"},
		`drag 10,20 30,40 / 50,20 "a brow and an eye"`:       {Verb: Drag, On: at(10, 20), To: at(50, 20), Way: "10,20 30,40 / 50,20 50,20", Text: "a brow and an eye"},
		`drag 50,20 / 10,20 30,40 "an eye and a brow"`:       {Verb: Drag, On: at(50, 20), To: at(30, 40), Way: "50,20 50,20 / 10,20 30,40", Text: "an eye and a brow"},
		`drag 10,20 30,40 / 50,20 50,20 "a brow and an eye"`: {Verb: Drag, On: at(10, 20), To: at(50, 20), Way: "10,20 30,40 / 50,20 50,20", Text: "a brow and an eye"},
		`Drag 10,20 30,40|50,20 60,20.`:                      {Verb: Drag, On: at(10, 20), To: at(60, 20), Way: "10,20 30,40 / 50,20 60,20"},

		`scroll down`:                       {Verb: Scroll, Text: "down"},
		`scroll down.`:                      {Verb: Scroll, Text: "down"},
		`Scroll "Up"`:                       {Verb: Scroll, Text: "up"},
		`menu "View > Zoom In"`:             {Verb: Menu, Text: "View > Zoom In"},
		`menu View > Zoom In`:               {Verb: Menu, Text: "View > Zoom In"},
		`menu "View" > "Zoom In"`:           {Verb: Menu, Text: "View > Zoom In"},
		`menu “File” → “Save As…”.`:         {Verb: Menu, Text: "File → Save As…"},
		`key cmd+y`:                         {Verb: Key, Text: "cmd+y"},
		`key cmd+y.`:                        {Verb: Key, Text: "cmd+y"},
		`key cmd+.`:                         {Verb: Key, Text: "cmd+."},
		"key cmd+`":                         {Verb: Key, Text: "cmd+`"},
		`key "page down"`:                   {Verb: Key, Text: "page down"},
		`web "https://example.com/a?b=1#c"`: {Verb: Web, Text: "https://example.com/a?b=1#c"},
		`web https://example.com`:           {Verb: Web, Text: "https://example.com"},
		`look`:                              {Verb: Look},
		`Look again.`:                       {Verb: Look},
		`see`:                               {Verb: See},
		`say "Done."`:                       {Verb: Say, Text: "Done."},
		`say Done.`:                         {Verb: Say, Text: "Done."},
		`say "Friday" is what she wrote`:    {Verb: Say, Text: `Friday" is what she wrote`},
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

// Words are for the person. A step that cannot be read for certain stops the
// job, as what comes after it may count on it: nothing is made of a part of it.
func TestWordsAndUnclearStepsAreToldApart(t *testing.T) {
	t.Parallel()

	for want, lines := range map[error][]string{
		ErrWords: {
			``, `I will open the mail now.`, `Pressing it`, `look at item 3`, `See you on Friday`, `pressure is high`, `say`, `say ""`, "```",
			`Then look at the third one`, `Next I will press Send`, `First the news`, `**Done**`, `3 are left`, `<b>`, `1.`, `"press 3" is what I would do`,
			`OK, I will open the mail`, `So that is done.`, `"Done."`, `Good news`,
			`Great, open the settings and look around`, `Great, open the settings and let's look around`, `Okay, open Settings first.`, `Yes, look around first`,
			// It tells what comes, and the steps come after it.
			`I'll reply, press Send and tell you`, `If it asks, press OK`, `Let me see, press on it does nothing`, `The mail is open now, press Reply comes next.`, `I will open the mail from Dana, press Reply and type the answer.`,
			`Got it, open the settings and look around`, `Thanks, see you on Friday`, `Got it.`, `Dear Dana,`, `Draw a line under it`, `Dragging is done`,
		},
		ErrUnclear: {
			`press`, `press here`, `type here`, `type here 3 "x"`, `enter here now`, `press 0`, `press the button`, `press ""`, `press " "`, `press 640,380`, `press 99999999999999999999`, `press 3, 4`,
			`press 3 or 4?`, `press 3 - do not`, `press 3 - only if I agree`, `press 3 Reply`, `press "Send" - cancel that`, `press "Send`, `Press 3 when you are ready`,
			`enter 3 twice`, `type 14`, `type 14 Friday works`, `type "Message"`, `type 3 "Yes" no wait`, `type 3 "Yes`,
			`open`, `open questions remain`, `Open questions remain about this`, `open 3 or 4`, `open "Safari" or not`, `open the mail`,
			`scroll left`, `scroll`, `scroll down a bit`, `drag 12`, `drag 12 to`, `drag 12 to 15 maybe`, `click somewhere`, `click 640,380 - do not`, `click 12 hard`,
			`drag 10,20 30`, `drag 10,20 "a dot"`, `drag 10,20 10,20 "a dot"`, `drag 10,20 10,20 10,20 "a dot"`, `drag 10,20 30,40,50 60,70 "x"`, `drag 10,20 30,40 50,60 not yet`, `drag 10,20 / 30,40 "two dots"`, `drag 10,20 / / 30,40 "x"`, `drag 10,20 30,40 / "x"`, `drag 10,20 30,40 -5,3 "x"`, `Then drag 10,20 30,40`,
			// A remark may say not to.
			`press 3  # do NOT, wait for them`, `press 4   # open it`, `type 3 "Yes"  # not yet`, `open Safari  # or not`, `look # at the list`, `look (again)`,
			// To pass over a step and do the next is worse than to stop.
			`Then press 3`, `Next, press 3`, `Step 2: press 3`, `<b>press</b> 3`, `> press 3`, `- [ ] press 3`, `**press 3** and **press 4**`, `**press 3`, `=> type 3 "x"`, `**type 3 "a ** b"`,
			`Then press the Send button`, `Then open the settings and look around`, `Next, scroll a bit`, `Okay, press the Send button`, `Sure, press 'Send'`, `Yes, press it`, `Done. Right-click the file`, `Yes, press 3`, `Done. press 3`, `No, press 3`, `Perfect! Okay, press the "Send" button`,
			`Got it, press Send`, `Absolutely, click the Delete button`, `Of course! Now press 'Send'`, `On it - press the button`, `Sure thing: type "Yes"`, `Got it, "press 3"`, `I see. press 3`,
			`Sure, open 'System Settings'`, `Sure, open ‘System Settings’`,
			`OK press 3`, `Okay press 3`, `Sure press 3`, `Yes press 3`, `No press 3`,
			`OK, press 3`, `So press 3`, `Sure! press "Send"`, `"press 3"`, `“press 3”.`, `Then "press 3"`,
			// Quotes that are doubled, or one too many. Read as two texts, the second would clear the field.
			`type 3 "He wrote ""yes"""`, `type 3 "Hello" ""`, `type 3 """yes"" he wrote"`, `type 3 “a”“b”`,
			// Letters that only look like others.
			`preſs 3`, `ſee`, `ſay hi`,
			`menu "File" > "Save" or not`, `menu "File" "Save"`, `menu "File" >`,
			`menu`, `menu Zoom In`, `menu "View > Zoom" or not`, `key`, `key press y`, `web ""`, `web the news`, `web "a" "b"`,
		},
	} {
		for _, line := range lines {
			if got, err := Parse(line); !errors.Is(err, want) || got != (Step{}) {
				t.Errorf("%q is %+v, %v; want %v", line, got, err, want)
			}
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

// Whatever a line is, it is read as a step, as talk or as unclear; and a step
// that was read says the same when it is written out and read again.
func FuzzParseNeverFails(f *testing.F) {
	for _, s := range []string{`press 12`, `type "a" "b\"c"`, `drag 1,2 to 3,4 "x"`, `drag 1,2 3,4 / 5,6 7,8 "x"`, `say "\u00e9"`, `preſs 3`, `**look**. `, "`__**type", `Then <b>`, "press \"\\", `web "%zz"`, `add 3 “a "b" c”`, `open 1Password`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, err := Parse(s)
		if err != nil && !errors.Is(err, ErrWords) && !errors.Is(err, ErrUnclear) {
			t.Fatalf("%q: %v is neither of the two", s, err)
		}
		if err != nil {
			return
		}
		if strings.ContainsAny(got.Text, "\x1b\x03\r") {
			t.Fatalf("%q lets a key through: %q", s, got.Text)
		}
		if again, err := Parse(got.String()); err != nil || again != got {
			t.Fatalf("%q is %+v, written %q, which reads as %+v, %v", s, got, got.String(), again, err)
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

// What moves about in one app may do more in another, so each is named with
// what may be held down with it.
func TestOnlySomeKeysJustMoveAbout(t *testing.T) {
	t.Parallel()

	for want, all := range map[bool][]string{
		true: {"esc", "tab", "shift+tab", "page down", "shift+end", "down", "shift+left", "opt+right", "opt+shift+right", "ctrl+left", "ctrl+up"},
		false: {
			"cmd+tab", "ctrl+tab", "opt+tab", "cmd+esc", "cmd+opt+esc", "cmd+down", "cmd+left", "cmd+ctrl+left", "ctrl+shift+left", "ctrl+page down",
			"return", "space", "delete", "y",
		},
	} {
		for _, s := range all {
			if k, ok := ParseKeys(s); !ok || k.Moves() != want {
				t.Errorf("%s moves about: %v, want %v", s, k.Moves(), want)
			}
		}
	}
}

// Text that is typed with real keys presses none that does something: a line break
// would send a message in a chat, and run a command in a terminal.
func TestLettersPressNothing(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]string{
		"Friday works.\nSam": "Friday works. Sam", "one\r\ntwo\rthree": "one two three", "name\tplace": "name place",
		"rm\u2028x\u2029y\u0085z": "rm x y z", "a\x1b[2Jb\x00c\x7f": "a[2Jbc", "சரி 👍🏽 “hi”": "சரி 👍🏽 “hi”", "": "",
	} {
		if got := Letters(s); got != want {
			t.Errorf("%q is typed as %q, want %q", s, got, want)
		}
	}
}

func TestTheLinesOfADrag(t *testing.T) {
	t.Parallel()
	s, err := Parse(`drag 10,20 30,40 / 50,20 60,20 "ears"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Lines(); len(got) != 2 || !slices.Equal(got[0], []Target{at(10, 20), at(30, 40)}) || !slices.Equal(got[1], []Target{at(50, 20), at(60, 20)}) {
		t.Errorf("the lines are %+v", got)
	}
	if got := (Step{Verb: Drag, On: at(1, 2), To: at(3, 4)}).Lines(); len(got) != 1 || !slices.Equal(got[0], []Target{at(1, 2), at(3, 4)}) {
		t.Errorf("from one place to another it goes along %+v", got)
	}
	most := strings.Repeat("1,2 3,4 ", pointsMost/2)
	if _, err := Parse("drag " + most); err != nil {
		t.Errorf("so many places are refused: %v", err)
	}
	if _, err := Parse("drag " + most + "3,4"); !errors.Is(err, ErrUnclear) {
		t.Errorf("more are read, %v", err)
	}
}
