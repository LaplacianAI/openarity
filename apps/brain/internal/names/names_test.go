package names

import (
	"strconv"
	"strings"
	"testing"
)

func TestFitsCountsCharactersAndRefusesBreaks(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		"Acme Slack":               true,
		"":                         true,
		strings.Repeat("名", Max):   true,
		strings.Repeat("a", Max):   true,
		strings.Repeat("名", Max+1): false,
		strings.Repeat("a", Max+1): false,
		"Acme\x00Slack":            false,
		"Acme\nSlack":              false,
		"Acme\tSlack":              false,
		"Acme\x7fSlack":            false,
		"Acme Slack":               false,
		"Acme Slack":               false,
		"Acme\xffSlack":            false,
	} {
		if got := Fits(name); got != want {
			t.Errorf("Fits(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestRuleStatesTheLimit(t *testing.T) {
	t.Parallel()
	if !strings.Contains(Rule, " "+strconv.Itoa(Max)+" characters") {
		t.Errorf("Rule %q does not say %d characters", Rule, Max)
	}
}

func TestAMarkIsReadOffAName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{
		"Ledger (person)":  {"Ledger", PersonMark},
		"Ledger  (Person)": {"Ledger", PersonMark},
		"Auditor (bot)":    {"Auditor", BotMark},
		"Ledger":           {"Ledger", ""},
		"Raj (Finance)":    {"Raj (Finance)", ""},
		" (person)":        {" (person)", ""},
		"":                 {"", ""},
	} {
		if plain, mark := Marked(in); plain != want[0] || mark != want[1] {
			t.Errorf("Marked(%q) = %q, %q; want %q", in, plain, mark, want)
		}
	}
}
