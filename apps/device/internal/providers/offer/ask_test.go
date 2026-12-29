package offer

import (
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
