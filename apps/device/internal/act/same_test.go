package act

import "testing"

// A yes is for what it was given to. Two questions that say nothing of that are not the same one.
func TestAYesIsToTheSameQuestionAlone(t *testing.T) {
	t.Parallel()
	one := Question{Text: "Send it?", about: "one"}
	for name, c := range map[string]struct {
		other Question
		want  bool
	}{
		"the same, in other words": {Question{Text: "Send it now?", about: "one"}, true},
		"another":                  {Question{Text: "Send it?", about: "two"}, false},
		"of nobody knows what":     {Question{Text: "Send it?"}, false},
	} {
		if got := one.Same(c.other); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	if (Question{}).Same(Question{}) {
		t.Error("nobody knows what either is about, and a yes to one is one to the other")
	}
}
