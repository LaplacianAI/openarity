package sessions

import "testing"

// A session's last line is whichever was said last, a person's message or
// an agent's post; a message the stream never numbered is older than any
// post, and nothing said is none.
func TestTheLastLineIsWhicheverWasSaidLast(t *testing.T) {
	str := func(s string) *string { return &s }
	seq := func(n int64) *int64 { return &n }
	cases := []struct {
		name string
		row  listed
		want *string
	}{
		{"a post after the message", listed{LastMessage: str("is it late?"), LastMessageSeq: seq(1), LastPost: "yes", LastPostSeq: seq(2)}, str("yes")},
		{"a message after the post", listed{LastMessage: str("thanks"), LastMessageSeq: seq(3), LastPost: "yes", LastPostSeq: seq(2)}, str("thanks")},
		{"an unnumbered message", listed{LastMessage: str("old"), LastPost: "yes", LastPostSeq: seq(2)}, str("yes")},
		{"only a message", listed{LastMessage: str("hello"), LastMessageSeq: seq(1)}, str("hello")},
		{"only a post", listed{LastPost: "scheduled report", LastPostSeq: seq(4)}, str("scheduled report")},
		{"nothing", listed{}, nil},
	}
	for _, c := range cases {
		got := lastSaid(c.row)
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%s: lastSaid = %v; want %v", c.name, got, c.want)
		}
	}
}
