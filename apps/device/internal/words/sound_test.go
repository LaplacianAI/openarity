package words

import "testing"

func TestWhichNamesSoundAlike(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a, b  string
		alike bool
	}{
		{"Meenakshi", "Minakshi", true},
		{"Prabhakaran", "Prabakaran", true},
		{"Karthik", "Kartik", true},
		{"Shankar", "Sankar", true},
		{"José", "jose", true},
		{"Philip", "Filip", true},
		{"Lakshmi", "Laxmi", true},
		{"Suresh", "Sure", false},
		{"Andrea", "Andria", true},
		{"Sarah", "Sara", true},
		{"Isabelle", "Isabel", true},
		{"Deborah", "Debora", true},
		{"Julie", "Jules", false},
		{"Andrea", "Andri", false},
		{"Harini", "Harish", false},
	} {
		if a, b := Sound(c.a), Sound(c.b); a == "" || (a == b) != c.alike {
			t.Errorf("%q sounds %q and %q sounds %q", c.a, a, c.b, b)
		}
	}
	for _, name := range []string{"", "—", "மீனாட்சி", "Meenaட்சி", "Agent7"} {
		if got := Sound(name); got != "" {
			t.Errorf("%q sounds %q, and nobody can tell", name, got)
		}
	}
}
