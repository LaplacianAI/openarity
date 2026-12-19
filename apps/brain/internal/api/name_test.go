package api

import (
	"strconv"
	"strings"
	"testing"
)

func TestNameCountsCharactersAndRefusesControlCharacters(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]bool{
		"  Acme Slack  ":                    true,
		strings.Repeat("名", MaxNameChars):   true,
		strings.Repeat("a", MaxNameChars):   true,
		strings.Repeat("名", MaxNameChars+1): false,
		strings.Repeat("a", MaxNameChars+1): false,
		"":                                  false,
		" \t ":                              false,
		"Acme\x00Slack":                     false,
		"Acme\nSlack":                       false,
		"Acme\x7fSlack":                     false,
		"Acme\xffSlack":                     false,
	} {
		if _, ok := Name(raw); ok != want {
			t.Errorf("Name(%q) ok = %v, want %v", raw, ok, want)
		}
	}
	if got, _ := Name("  Acme Slack  "); got != "Acme Slack" {
		t.Errorf("Name trimmed to %q, want Acme Slack", got)
	}
}

// The sentence a name is refused with states the limit Name keeps.
func TestNameRuleStatesTheLimit(t *testing.T) {
	t.Parallel()
	if !strings.Contains(NameRule, " "+strconv.Itoa(MaxNameChars)+" characters") {
		t.Errorf("NameRule %q does not say %d characters", NameRule, MaxNameChars)
	}
}
