package understand

import (
	"slices"
	"testing"
)

// What is offered here is told to an ear from then on, so a word that is no name would be heard
// where nobody said it.
func TestWhichNamesWereHeardOtherwise(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		heard, meant string
		want         []string
	}{
		{"Ask me, Naxi, whether the build is green", "Ask Meenakshi whether the build is green", []string{"Meenakshi"}},
		{"Send it to me now, she's team", "Send it to Meenakshi’s team", []string{"Meenakshi"}},
		{"Write to Priya and Nayar.", "Write to Priya Nair.", []string{"Priya Nair"}},
		{"Is tail scale up?", "Is Tailscale up?", []string{"Tailscale"}},
		{"Ask doctor Kim. Then a rubi.", "Ask Dr. Kim. Then ask Aruvi.", []string{"Dr Kim", "Aruvi"}},
		{"Ask Priya, me now", "Ask Priya, Meenakshi", []string{"Meenakshi"}},
		{"open i term", "open iTerm", []string{"iTerm"}},
		{"us the bank", "Ask the bank. Open it", nil},                   // it begins a sentence
		{"LaplacianAI is up", "laplacian is up", nil},                   // nothing in it is written large
		{"ask meenakshi", "Ask Meenakshi", nil},                         // it was heard so
		{"ask whether he can", "Ask whether I can, and I'll go", nil},   // myself
		{"open the news", "open The Very Long Title Of Something", nil}, // a title
		{"a", "ask Aruvi, Bala, Chitra, Devi", []string{"Aruvi", "Bala", "Chitra", "Devi"}},
		{"a", "ask Bala on Monday in March", []string{"Bala"}},
		{"a", "write “it is done.” Then ask Aruvi", []string{"Aruvi"}},
		{"a", "ask Aruvi and Aruvi", []string{"Aruvi"}},
		{"a", "ask Pat O’Brien Kim", []string{"Pat O'Brien Kim"}},
		{"", "", nil},
		{"a", "— … 'S", nil},
		{"a", "plan B", nil},
	} {
		if got := NewNames(c.heard, c.meant); !slices.Equal(got, c.want) {
			t.Errorf("heard %q, meant %q: %q are new, want %q", c.heard, c.meant, got, c.want)
		}
	}
}

func TestANameComesUp(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		said, name string
		want       bool
	}{
		{"Ask meenakshi, please", "Meenakshi", true},
		{"It is Priya Nair’s", "Priya Nair", true},
		{"Priya said Nair", "Priya Nair", false},
		{"Anna is here", "Ann", false},
		{"anything", "", false},
		{"anything", " ", false},
	} {
		if got := Has(c.said, c.name); got != c.want {
			t.Errorf("%q in %q: %v", c.name, c.said, got)
		}
	}
}
