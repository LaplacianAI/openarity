package screen

import (
	"slices"
	"testing"
)

// Many a page makes a plain text of what can be pressed. It goes by its words, also where the
// letters that were searched for are set apart, and never in place of what is greyed out.
func TestWhatOnlyShowsSomethingGoesByItsWords(t *testing.T) {
	t.Parallel()
	page := New([]Item{
		it(-1, Window, "Chats"), it(0, Page, "Chats"), // 1
		it(1, Group, ""), says(2, "Lake"), says(2, "House Trip"), says(2, "5:38 PM"), // 2 to 5
		it(1, Group, ""), says(6, "Lake House"), // 6, 7
		it(1, Button, "Mute"), says(8, "Mute"), // what is in a button is that button
		greyed(it(1, Button, "Pay")), says(1, "Pay"),
		it(1, Field, "Name"), it(1, Password, "Password"), it(1, Group, "Photos"), says(1, "Photos"),
		with(says(1, "Far away"), func(t *Item) { t.W = 0 }),
		it(1, Group, "Work"), says(17, "Work"), // the text, and not what is around it
		it(1, Group, "Plan"), it(19, Button, "End it"), says(1, "Your card"), it(21, Button, "Drop it"), // 19 to 22
		greyed(it(1, Button, "Boat settings")), says(1, "Boat"),
	})
	for called, want := range map[string]struct {
		says string
		fit  Fit
	}{
		"Lake House Trip":   {"Lake House Trip", Whole},
		"lake house":        {"Lake House", Whole},
		"House Trip":        {"House Trip", Whole},
		"Trip":              {"House Trip", Within},
		"Lake House Trip 5": {"", None},
		"Mute":              {"", None},
		"Pay":               {"", None},
		"Name":              {"Name", Whole},
		"Password":          {"", None},
		"Photos":            {"Photos|Photos", Whole},
		"Far away":          {"", None},
		"Work":              {"Work", Whole},
		"Plan":              {"", None}, // a click in its middle may be one on what it holds
		"Your card":         {"", None},
		"Boat":              {"Boat", Whole}, // which is no part of what is greyed out
	} {
		got, fit := page.Shown(called)
		if labels(got, fit) != want.says || fit != want.fit {
			t.Errorf("%q is %q (%v), want %q (%v)", called, labels(got, fit), fit, want.says, want.fit)
		}
	}
	if got, _ := page.Shown("Work"); got[0].Kind != Text {
		t.Errorf("of what is in one another it is %+v, want the text", got[0])
	}
}

// Who listens to them is told the names of people and things there, and no times or sentences.
func TestTheNamesThatTheyMaySay(t *testing.T) {
	t.Parallel()
	v := New([]Item{
		it(-1, Window, "Chats"), it(0, Button, "Back"), it(0, Page, "Chats"),
		says(2, "Aruvi Lanigiro"), says(2, "5:38 PM"), says(2, "ok"), says(2, "see you there then"), says(2, "The train is late again today"),
		says(2, "பிரியா"), it(2, Button, "Search"), says(2, "Aruvi Lanigiro"),
		it(2, Row, ""), says(11, "Priya Nair"), says(11, "Friday"), // which goes by both
	})
	want := []string{"Aruvi Lanigiro", "பிரியா", "Search", "Priya Nair, Friday", "Back"}
	if got := v.Spoken(9); !slices.Equal(got, want) {
		t.Errorf("they are %q, want %q", got, want)
	}
	if got := v.Spoken(2); !slices.Equal(got, want[:2]) {
		t.Errorf("two of them are %q", got)
	}
}
