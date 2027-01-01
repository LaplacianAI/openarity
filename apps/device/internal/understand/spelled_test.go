package understand

import (
	"slices"
	"testing"
)

// A word that is turned into a name of theirs by mistake is worse than a name that is spelled wrong:
// it reads as if they had said it. So most of this is about what stays.
func TestNamesAreWrittenAsTheyWriteThem(t *testing.T) {
	t.Parallel()
	theirs := []string{"Meenakshi", "Prabhakaran", "Thirunelveli", "Lakshmi", "Suresh", "release-bot", "Dana Kimball", "Ravi", "Harini", "Haripriya", "Planner"}
	for _, c := range []struct {
		heard, want string
		mends       []Mend
	}{
		{"Ask Minakshi whether it is green.", "Ask Meenakshi whether it is green.", []Mend{{4, "Meenakshi", "Minakshi"}}},
		{"Open Minakshi’s and Laxmi's files", "Open Meenakshi’s and Lakshmi's files", []Mend{{5, "Meenakshi", "Minakshi"}, {21, "Lakshmi", "Laxmi"}}},
		{"“¿Dónde?” Ask Prabakaran", "“¿Dónde?” Ask Prabhakaran", []Mend{{14, "Prabhakaran", "Prabakaran"}}}, // At is in letters, not in bytes
		{"A bus to Thiru Nelveli", "A bus to Thirunelveli", []Mend{{9, "Thirunelveli", "Thiru Nelveli"}}},
		{"Ask Relees Bot about it", "Ask release-bot about it", []Mend{{4, "release-bot", "Relees Bot"}}},
		{"Write to Dana Kimbal now", "Write to Dana Kimball now", []Mend{{9, "Dana Kimball", "Dana Kimbal"}}},
		{"Ask Dr. Minakshe I think", "Ask Dr. Meenakshi I think", []Mend{{8, "Meenakshi", "Minakshe"}}}, // no sentence ends there
		{"Ask Sureesh S", "Ask Suresh S", []Mend{{4, "Suresh", "Sureesh"}}},
		{"Minakshi, call me", "Meenakshi, call me", []Mend{{0, "Meenakshi", "Minakshi"}}}, // the same to an ear
		{"It is late.\nMinakshi knows", "It is late.\nMeenakshi knows", []Mend{{12, "Meenakshi", "Minakshi"}}},

		{"Sure, go on", "Sure, go on", nil},                       // every first word is large
		{"It is done. Sure thing", "It is done. Sure thing", nil}, // and of each sentence
		{"He said “no.” Sure thing", "He said “no.” Sure thing", nil},
		{"One\nSure", "One\nSure", nil},         // and of each line
		{"ask minakshi", "ask minakshi", nil},   // no name, as it is written
		{"Ask Meenakshi", "Ask Meenakshi", nil}, // right as it is
		{"Ask MEENAKSHI and MINAKSHI", "Ask MEENAKSHI and MINAKSHI", nil},
		{"Ask Ravee", "Ask Ravee", nil},                                                             // too short
		{"The Planners met", "The Planners met", nil},                                               // many of them
		{"Ask Haripria and Harin", "Ask Haripriya and Harin", []Mend{{4, "Haripriya", "Haripria"}}}, // Harin may be another one
		{"Write to Minakshi@example.com, x_Minakshi", "Write to Minakshi@example.com, x_Minakshi", nil},
		{"Open Minakshi.pdf and example.Minakshi", "Open Minakshi.pdf and example.Minakshi", nil},
		{"Write to Minakshi-rao@example.com", "Write to Minakshi-rao@example.com", nil},
		{"Open Minakshi-notes.txt and #Minakshi", "Open Minakshi-notes.txt and #Minakshi", nil},
		{"Ask A. G. Minakshi.", "Ask A. G. Meenakshi.", []Mend{{10, "Meenakshi", "Minakshi"}}},
		{"Ask Sivakumar", "Ask Sivakumar", nil}, // nobody they know
		{"Ask Dana", "Ask Dana", nil},           // some of a name
		{"Ask Lakshmi I think", "Ask Lakshmi I think", nil},
		{"The Lake Is me", "The Lake Is me", nil},
		{"Call Thiru, Nelveli is far", "Call Thiru, Nelveli is far", nil},
		{"On Sunday", "On Sunday", nil},
		{"… 'S “", "… 'S “", nil},
		{"मीनाक्षी को पूछो", "मीनाक्षी को पूछो", nil},
		{"", "", nil},
	} {
		got, mends := Spell(c.heard, theirs, []string{"Mail"}, "Inbox, 3 unread")
		if got != c.want || !slices.Equal(mends, c.mends) {
			t.Errorf("%q becomes %q with %+v, want %q with %+v", c.heard, got, mends, c.want, c.mends)
		}
	}
}

// Whoever stands in the window in front is who they mean, though they know another.
func TestANameInTheWindowStays(t *testing.T) {
	t.Parallel()
	theirs, window := []string{"Meenakshi"}, "App: Mail. Window: \"Inbox\".\n12 row \"Minakshi Rao, Lunch?\""
	for _, heard := range []string{"ask Minakshi", "ask Minakshi Rao", "ask Minakshi’s team"} {
		if got, mends := Spell(heard, theirs, nil, window); got != heard || mends != nil {
			t.Errorf("%q becomes %q", heard, got)
		}
	}
	if got, _ := Spell("ask Minakshee", theirs, nil, window); got != "ask Meenakshi" {
		t.Errorf("one that is nowhere becomes %q", got)
	}
}

func TestWhichOfTwoNamesThatSoundAlike(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		theirs      []string
		heard, want string
	}{
		{[]string{"Meenakshi", "Minakshi"}, "ask Minakshi and Meenakshi", "ask Minakshi and Meenakshi"}, // each as it is
		{[]string{"Meenakshi", "Minakshi"}, "ask Meenakshee", "ask Meenakshee"},                         // nobody can tell
		{[]string{"Sathish", "Satish"}, "ask Satheesh", "ask Satheesh"},
		{[]string{"Priya", "Pria"}, "ask Preeya", "ask Preeya"}, // the short one may be meant
		{[]string{"Pria"}, "ask Preeya", "ask Preeya"},
		{[]string{"Daniela", "Mario", "Julie", "Carly", "Andrei"}, "ask Daniel, Maria, Julia, Carl and Andrea", "ask Daniel, Maria, Julia, Carl and Andrea"},
		{[]string{"Harini", "Harina"}, "ask Harinee", "ask Harini"}, // one sounds the same, the other nearly
		{[]string{"Harina", "Harini"}, "ask Harinee", "ask Harini"},
		{[]string{"Harina", "Harino"}, "ask Harinee", "ask Harinee"},
		{[]string{"Meenakshi", "meenakshi"}, "ask Minakshi", "ask Meenakshi"}, // one name, twice there
		{[]string{"Meenakshi", "Meenakshi Sundaram"}, "ask Minakshi Sundaram", "ask Meenakshi Sundaram"},
		{[]string{"Meenakshi", "Meenakshi Sundaram"}, "ask Meenakshi Sundram", "ask Meenakshi Sundaram"},
		{[]string{"Karthik", "Alice"}, "The Chart is new, and A line too", "The Chart is new, and A line too"},
		{[]string{"Swathi"}, "The Slate. A new one", "The Slate. A new one"},
		{nil, "ask Minakshi", "ask Minakshi"},
	} {
		if got, _ := Spell(c.heard, c.theirs, nil, ""); got != c.want {
			t.Errorf("with %q, %q becomes %q, want %q", c.theirs, c.heard, got, c.want)
		}
	}
}

// What was heard is what they gave leave for, also of a line that they wrote on since.
func TestWhatWasHeardOfAMendedLine(t *testing.T) {
	t.Parallel()
	text, mends := Spell("“Zoë” ask Minakshi and Prabakaran", []string{"Meenakshi", "Prabhakaran"}, nil, "")
	if text != "“Zoë” ask Meenakshi and Prabhakaran" || Heard(text, mends) != "“Zoë” ask Minakshi and Prabakaran" {
		t.Errorf("%q was heard as %q", text, Heard(text, mends))
	}
	for wrote, heard := range map[string]string{
		"é Please ask Meenakshi and Prabhakaran today": "é Please ask Minakshi and Prabakaran today",
		"ask Prabhakaran":                   "ask Prabakaran",
		"ask Minakshi":                      "ask Minakshi",
		"ask nobody at all":                 "ask nobody at all",
		"ask Prabhakaran and Meenakshi":     "ask Prabakaran and Minakshi",
		"ask Meenakshiamma, then Meenakshi": "ask Meenakshiamma, then Minakshi",
	} {
		if got := Heard(wrote, Still(wrote, mends)); got != heard {
			t.Errorf("%q stands for %q, want %q", wrote, got, heard)
		}
	}
}
