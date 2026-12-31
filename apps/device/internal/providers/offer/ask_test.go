package offer

import (
	"errors"
	"iter"
	"slices"
	"strings"
	"testing"
)

// What they say goes to whom they chose alone, and to nobody on the way.
func TestWhereAGatewayMayBe(t *testing.T) {
	t.Parallel()
	for written, want := range map[string]string{
		"https://gateway.example.com":       "https://gateway.example.com",
		"\tgateway.example.com/\n":          "https://gateway.example.com",
		"https://gateway.example.com/v1/":   "https://gateway.example.com",
		"https://example.com/llm/v1":        "https://example.com/llm",
		"http://localhost:4000/v1":          "http://localhost:4000",
		"http://127.0.0.1:4000":             "http://127.0.0.1:4000",
		"http://[::1]:4000":                 "http://[::1]:4000",
		"http://gateway.example.com":        "",
		"http://127.0.0.1.example.com":      "",
		"ftp://127.0.0.1":                   "",
		"https://me:secret@example.com":     "",
		"https://example.com/v1?key=secret": "",
		"https://":                          "",
		"":                                  "",
	} {
		got, err := Address(written)
		if got != want || (err == nil) != (want != "") || err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %q, %v, want %q", written, got, err, want)
		}
	}
}

func TestNamesThatItTakes(t *testing.T) {
	t.Parallel()
	names := []string{" Priya ", "", "a<b", "two\nlines", "ப்ரியா நாயர்", "too long for it", "Dana", "Kim"}
	if got := Names(names, 3, 13, "<"); !slices.Equal(got, []string{"Priya", "ப்ரியா நாயர்", "Dana"}) {
		t.Errorf("%q", got)
	}
}

// One that breaks off is not asked to say all of it once more: some of it was heard.
func TestWhatWasHeardIsNotSaidAgain(t *testing.T) {
	t.Parallel()
	no := &Error{Who: "It", Kind: Refused}
	for some, want := range map[bool]int{false: 2, true: 1} {
		asked, p := 0, Plain{}
		for _, err := range p.Say(func(bool) iter.Seq2[[]byte, error] {
			asked++
			return func(yield func([]byte, error) bool) {
				if !some || yield([]byte("Friday"), nil) {
					yield(nil, no)
				}
			}
		}) {
			if err != nil && !errors.Is(err, no) {
				t.Error(err)
			}
		}
		if asked != want {
			t.Errorf("where some was heard (%v) it is asked %d times, want %d", some, asked, want)
		}
	}
}
