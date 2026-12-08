package whatsapp

import (
	"slices"
	"testing"
)

// A handle is an @ and a LID's or a phone number's digits, standing alone,
// as the model was shown it.
func TestAHandleIsDigitsAfterAnAtStandingAlone(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       []string
	}{
		{"a LID", "@55293492875486 walk?", []string{"55293492875486"}},
		{"two, by comma", "ask @55293492875486, @1802040435", []string{"55293492875486", "1802040435"}},
		{"one twice", "(@1234567) and @1234567 again", []string{"1234567"}},
		{"a line apart", "@55293492875486\n@180204043514073", []string{"55293492875486", "180204043514073"}},
		{"in bold", "*@55293492875486*", []string{"55293492875486"}},
		{"before 's", "@55293492875486's turn", []string{"55293492875486"}},
		{"after @@", "@@55293492875486", []string{"55293492875486"}},
		{"after a letter", "a@55293492875486", nil},
		{"after an accent", "é@55293492875486", nil},
		{"after _", "snake_@55293492875486", nil},
		{"before _", "@55293492875486_x", nil},
		{"before a letter", "@55293492875486x", nil},
		{"before CJK", "@55293492875486你好", nil},
		{"too few digits", "@12 and @123456", nil},
		{"too many digits", "@123456789012345678901", nil},
		{"an address", "x@1234567.com and @1234567.org", nil},
		{"a sentence's end", "ask @1234567.", []string{"1234567"}},
		{"a lone @", "no handle at all, just @", nil},
		{"in a URL", "https://t.me/@1234567 and wa.me/@55293492875486", nil},
		{"in code", "run `@1234567` as is", nil},
		{"further inside code, not parsed", "`run @1234567`", []string{"1234567"}},
		{"two in a span", "`@1234567 @7654321`", []string{"7654321"}},
		{"before a closing backtick", "`x @1234567`", []string{"1234567"}},
		{"after a name and /", "Alice/@1234567", nil},
		{"after a ( or a *", "(@1234567) *@7654321*", []string{"1234567", "7654321"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Handles(c.text); !slices.Equal(got, c.want) {
				t.Errorf("Handles(%q) = %q, want %q", c.text, got, c.want)
			}
		})
	}
}

// Retag writes the handles it is given anew, whole and in one pass, and
// leaves every other one and every longer number as it is.
func TestRetagRewritesOnlyWholeHandlesItIsGiven(t *testing.T) {
	for _, none := range []map[string]string{nil, {}} {
		if got := Retag("@55293492875486 walk?", none); got != "@55293492875486 walk?" {
			t.Errorf("Retag with nothing to retag = %q", got)
		}
	}
	to := map[string]string{"55293492875486": "919876543210", "919876543210": "11111"}
	for _, c := range []struct{ name, text, want string }{
		{"one", "@55293492875486 walk?", "@919876543210 walk?"},
		{"twice", "@55293492875486 @55293492875486", "@919876543210 @919876543210"},
		{"not inside others", "@552934928754860 and a@55293492875486", "@552934928754860 and a@55293492875486"},
		{"not given", "@180204043514073 stays", "@180204043514073 stays"},
		{"not read again", "@919876543210", "@11111"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := Retag(c.text, to); got != c.want {
				t.Errorf("Retag(%q) = %q, want %q", c.text, got, c.want)
			}
		})
	}
}
