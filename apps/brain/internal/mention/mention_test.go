package mention

import (
	"slices"
	"testing"
)

var (
	dharshini   = Named{Token: "@55293492875486", Name: "Dharshini", Handle: "@55293492875486"}
	byNumber    = Named{Token: "@919876543210", Name: "Dheekshitha", Handle: "@180204043514073"}
	numberAlone = Named{Token: "@919800000000"}
)

// A mention is shown by name and the handle to name them back by; one with
// no handle by name alone; one with no name by its handle; and a number with
// neither as someone, so no phone number is shown.
func TestAMentionIsShownByWhoItNames(t *testing.T) {
	for name, c := range map[string]struct {
		text  string
		named []Named
		want  string
	}{
		"name and handle":           {"ask @55293492875486 now", []Named{dharshini}, "ask Dharshini (@55293492875486) now"},
		"a number shown by its LID": {"ask @919876543210", []Named{byNumber}, "ask Dheekshitha (@180204043514073)"},
		"name alone":                {"ask @919876543210", []Named{{Token: "@919876543210", Name: "Dheekshitha"}}, "ask Dheekshitha"},
		"handle alone":              {"ask @919876543210", []Named{{Token: "@919876543210", Handle: "@180204043514073"}}, "ask @180204043514073"},
		"a number with neither":     {"ask @919800000000.", []Named{numberAlone}, "ask someone."},
		"both in one message": {
			"@55293492875486 and @919876543210?",
			[]Named{dharshini, byNumber},
			"Dharshini (@55293492875486) and Dheekshitha (@180204043514073)?",
		},
		"none": {"ask @55293492875486", nil, "ask @55293492875486"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := Shown(c.text, c.named); got != c.want {
				t.Errorf("Shown = %q; want %q", got, c.want)
			}
		})
	}
}

// A token is replaced only where it stands whole: never inside a longer
// number, a word or an address.
func TestATokenIsReplacedOnlyWhereItStandsWhole(t *testing.T) {
	short := Named{Token: "@123", Name: "Asha"}
	for _, text := range []string{"@1234", "mail a@123", "@123x", "x@123"} {
		if got := Shown(text, []Named{short}); got != text {
			t.Errorf("Shown(%q) = %q; want it untouched", text, got)
		}
	}
	for text, want := range map[string]string{"@123": "Asha", "(@123)": "(Asha)", "@123, hi": "Asha, hi", "hi @123\n": "hi Asha\n"} {
		if got := Shown(text, []Named{short}); got != want {
			t.Errorf("Shown(%q) = %q; want %q", text, got, want)
		}
	}
}

// Where tokens share a start, the longest is tried first, and what a
// replacement says is never read again: a name holding a token stays as it
// is.
func TestTheLongestTokenWinsAndANameIsNotReadAgain(t *testing.T) {
	named := []Named{{Token: "@12", Name: "Short"}, {Token: "@12-3", Name: "Long"}}
	if got := Shown("@12-3 @12", named); got != "Long Short" {
		t.Errorf("Shown = %q; want the longest token first", got)
	}
	sly := []Named{{Token: "@111", Name: "call @222"}, {Token: "@222", Name: "Ravi"}}
	if got := Shown("@111", sly); got != "call @222" {
		t.Errorf("Shown = %q; want the name as it is, not read again", got)
	}
}

// A mention changes the text only when it is shown otherwise than it was
// sent: one with no name, shown by its own token, does not.
func TestOnlyAMentionShownOtherwiseChangesTheText(t *testing.T) {
	for n, want := range map[Named]bool{
		dharshini: true, byNumber: true, numberAlone: true,
		{Token: "@55293492875486", Handle: "@55293492875486"}: false,
		{Name: "Asha"}: false,
	} {
		if got := n.Changes(); got != want {
			t.Errorf("%+v.Changes() = %v; want %v", n, got, want)
		}
	}
}

// What a message keeps reads back as it was written; none is nil, and what
// does not read, or names no token, is none.
func TestWhatAMessageKeepsReadsBack(t *testing.T) {
	named := []Named{dharshini, byNumber}
	if got := Decode(Encode(named)); !slices.Equal(got, named) {
		t.Errorf("read back %+v; want %+v", got, named)
	}
	if Encode(nil) != nil {
		t.Error("none encodes as something; want nil, which the row keeps as []")
	}
	for _, raw := range []string{"", "{", `{"token":"@1"}`, `[{"name":"x"}]`, "[]"} {
		if got := Decode([]byte(raw)); len(got) != 0 {
			t.Errorf("Decode(%q) = %+v; want none", raw, got)
		}
	}
}
