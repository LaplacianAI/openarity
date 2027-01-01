package understand

import (
	"errors"
	"testing"
)

// Whether what changed is what they wait for, as it was measured: 64 changes, and what qev-0.8b said to each. All
// of what they wait for is told. What is told for nothing costs a look of their agent, which then says nothing.
func TestWhatTheyWaitFor(t *testing.T) {
	t.Parallel()
	told, matter, forNothing, all := 0, 0, 0, 0
	for _, r := range rows[struct {
		Wants, Place string
		Came, Went   []string
		Matters      bool
		Likely       map[string]float64
	}](t, "wanted.jsonl") {
		all++
		m := &says{likely: r.Likely}
		is := Wanted{m}.Is(t.Context(), r.Wants, r.Place, r.Came, r.Went)
		if (r.Likely == nil) != (len(m.q.Answers) == 0) {
			t.Errorf("%q: a model is asked, or none, other than as it was measured (TestTheModelOnWhatTheyWaitFor)", r.Came)
		}
		for _, a := range m.q.Answers {
			if _, said := r.Likely[a.Name]; !said {
				t.Fatalf("it is not written down what the model says of %q (TestTheModelOnWhatTheyWaitFor)", a.Name)
			}
		}
		if r.Matters {
			matter++
		}
		switch {
		case is && r.Matters:
			told++
		case is:
			forNothing++
		case r.Matters:
			t.Errorf("%q is held back from who said %q", r.Came, r.Wants)
		}
	}
	if all != 64 || told != matter || matter != 33 || forNothing > 10 {
		t.Errorf("%d of %d are told, and %d of %d for nothing; it was 33 of 33, and 10 of 31", told, matter, forNothing, all-matter)
	}
	no := map[string]float64{otherThing: 1, askedToKnow: 0, goesOn: 0}
	for name, m := range map[string]Model{"none": nil, "one that fails": &says{likely: no, err: errors.New("away")}, "one that is not there": &says{likely: no, away: true}} {
		if !(Wanted{m}).Is(t.Context(), "Tell me when it is done.", "Editor", []string{"Done"}, nil) {
			t.Errorf("with %s it is held back, and they never hear of it", name)
		}
		if (Wanted{m}).Is(t.Context(), "Tell me when it is done.", "Editor", []string{"Film, 14:03:10"}, []string{"Film, 14:03:09"}) {
			t.Errorf("with %s a clock is what they wait for", name)
		}
	}
	for _, c := range []struct {
		came, went []string
		likely     float64
		want       bool
	}{
		{[]string{"4 unread"}, []string{"3 unread"}, .74, false},
		{[]string{"4 unread"}, []string{"3 unread"}, .76, true},
		{nil, []string{"a.pdf"}, .74, false},
		{nil, []string{"a.pdf"}, .76, true},
		{[]string{"a.pdf"}, nil, .49, false},
		{[]string{"a.pdf"}, nil, .51, true},
	} {
		if got := (Wanted{&says{likely: map[string]float64{askedToKnow: c.likely}}}).Is(t.Context(), "x", "y", c.came, c.went); got != c.want {
			t.Errorf("%q for %q at %.2f: %v", c.came, c.went, c.likely, got)
		}
	}
}
