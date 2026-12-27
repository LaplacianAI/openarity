//go:build darwin

package hands

import "testing"

func TestTheLastSignOfAText(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]string{
		"Dear Priya,": ",", "a": "a", "": "", "சரி": "ரி", "ok 👍🏽": "👍🏽", "👩\u200d👧": "👩\u200d👧", "e\u0301": "e\u0301", "one\n": "\n",
	} {
		if got := lastSign(s); got != want {
			t.Errorf("of %q it is %q, want %q", s, got, want)
		}
	}
}
