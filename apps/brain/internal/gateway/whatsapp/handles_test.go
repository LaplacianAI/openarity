package whatsapp

import (
	"slices"
	"testing"
)

// A handle is an @ and a LID's or a phone number's digits, standing alone.
func TestAHandleIsDigitsAfterAnAtStandingAlone(t *testing.T) {
	for text, want := range map[string][]string{
		"@55293492875486 walk?":             {"55293492875486"},
		"ask @55293492875486, @1802040435":  {"55293492875486", "1802040435"},
		"(@12345) and @12345 again":         {"12345"},
		"@55293492875486\n@180204043514073": {"55293492875486", "180204043514073"},
		"a@55293492875486":                  nil,
		"é@55293492875486":                  nil,
		"@12 and @1234":                     nil,
		"@55293492875486x":                  nil,
		"@123456789012345678901":            nil,
		"@@55293492875486":                  {"55293492875486"},
		"no handle at all, just @":          nil,
	} {
		if got := Handles(text); !slices.Equal(got, want) {
			t.Errorf("Handles(%q) = %q, want %q", text, got, want)
		}
	}
}

// Retag writes the handles it is given anew, whole and in one pass, and
// leaves every other one and every longer number as it is.
func TestRetagRewritesOnlyWholeHandlesItIsGiven(t *testing.T) {
	to := map[string]string{"55293492875486": "919876543210", "919876543210": "11111"}
	for text, want := range map[string]string{
		"@55293492875486 walk?":                 "@919876543210 walk?",
		"@55293492875486 @55293492875486":       "@919876543210 @919876543210",
		"@552934928754860 and a@55293492875486": "@552934928754860 and a@55293492875486",
		"@180204043514073 stays":                "@180204043514073 stays",
		"@919876543210":                         "@11111",
	} {
		if got := Retag(text, to); got != want {
			t.Errorf("Retag(%q) = %q, want %q", text, got, want)
		}
	}
}
