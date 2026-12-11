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

// Every code NewCode draws is one IsCode takes, and they differ.
func TestANewCodeIsACode(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for range 1000 {
		c, err := NewCode()
		if err != nil {
			t.Fatal(err)
		}
		if !IsCode(c) {
			t.Fatalf("NewCode drew %q, which IsCode refuses", c)
		}
		seen[c] = true
	}
	// 32^4 codes: a thousand draws repeat a few at most.
	if len(seen) < 900 {
		t.Errorf("%d distinct codes in 1000 draws", len(seen))
	}
}
