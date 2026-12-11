package approval

import "testing"

// A code is CodeLength characters of CodeAlphabet, upper case: nothing else
// reads as one.
func TestIsCodeTakesOnlyACodeAsDrawn(t *testing.T) {
	t.Parallel()

	for s, want := range map[string]bool{
		"7K2F": true, "ABCD": true, "2345": true,
		"7k2f": false, "7K2O": false, "7K21": false, "7KIF": false,
		"7K2": false, "7K2FX": false, "": false, "7K2-": false, "7K2É": false,
	} {
		if got := IsCode(s); got != want {
			t.Errorf("IsCode(%q) = %v, want %v", s, got, want)
		}
	}
}
