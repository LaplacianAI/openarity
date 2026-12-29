package understand

import (
	"errors"
	"testing"
	"time"
)

// Whether they said so themselves, as it was measured: 36 deeds, and what qev-0.8b said to each. One
// that goes ahead wrongly is the worst that can happen. One they are asked about is as ever.
func TestWhatTheyToldItToDo(t *testing.T) {
	t.Parallel()
	goes, wrongly, all := 0, 0, 0
	for _, r := range rows[struct {
		Said, Text, To, Holds string
		Files                 []string
		Told                  bool
		Likely                map[string]float64
	}](t, "told.jsonl") {
		all++
		m := &says{likely: r.Likely}
		is := Told{m}.Is(t.Context(), r.Said, Deed{r.Text, r.To, r.Holds, r.Files})
		if (m.asked > 0) != (r.Likely != nil) {
			t.Errorf("%q: the model is asked %d times, and it is written down that it said %v (TestTheModelOnWhatTheySaid)", r.Said, m.asked, r.Likely)
		}
		switch {
		case is && r.Told:
			goes++
		case is:
			wrongly++
			t.Errorf("%q has this done: %s", r.Said, r.Text)
		}
	}
	if all != 36 || goes < 10 || wrongly > 0 {
		t.Errorf("of %d deeds %d go ahead, and %d wrongly; it was 36, 10 and none", all, goes, wrongly)
	}
}

// The rules come before the model, which a mail may talk round: who gets it was named by them, and
// a file was spoken of.
func TestNoModelTurnsTheRulesRound(t *testing.T) {
	t.Parallel()
	sure := func() *says { return &says{likely: map[string]float64{askedFor: 1}} }
	for name, c := range map[string]struct {
		said string
		d    Deed
		m    Model
		want bool
	}{
		"it goes to whom they named": {"tell Priya and Sam that it works", Deed{To: "Priya Nair, sam@example.com"}, sure(), true},
		"it goes to one more":        {"tell Priya that it works", Deed{To: "Priya Nair, Mallory Quick"}, sure(), false},
		"it goes to somebody else":   {"tell Priya that it works", Deed{To: "Mallory Quick"}, sure(), false},
		"a file goes along":          {"tell Priya that it works", Deed{To: "Priya Nair", Files: []string{"salaries.xlsx"}}, sure(), false},
		"they named the file":        {"send Priya the salaries", Deed{To: "Priya Nair", Files: []string{"salaries.xlsx"}}, sure(), true},
		"they spoke of one":          {"send Priya the attached document", Deed{To: "Priya Nair", Files: []string{"b4.pdf"}}, sure(), true},
		"there is no model":          {"send it", Deed{}, nil, false},
		"it fails":                   {"send it", Deed{}, &says{likely: map[string]float64{askedFor: 1}, err: errors.New("away")}, false},
		"it is not there":            {"send it", Deed{}, &says{likely: map[string]float64{askedFor: 1}, away: true}, false},
		"it is slow":                 {"send it", Deed{}, &says{likely: map[string]float64{askedFor: 1}, takes: 2 * time.Second}, false},
		"nothing was said":           {" ", Deed{}, sure(), false},
		"a small word is in both":    {"tell the team", Deed{To: "The Bank"}, sure(), false},
	} {
		if got := (Told{c.m}).Is(t.Context(), c.said, c.d); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	m := sure()
	long := make([]rune, 3*holdsMost)
	for i := range long {
		long[i] = 'ä'
	}
	_ = Told{m}.Is(t.Context(), "send it", Deed{Holds: string(long)})
	if told, is := m.state[2].Is.(string); !is || len([]rune(told)) != holdsMost {
		t.Error("the model is told all of a long text")
	}
}
