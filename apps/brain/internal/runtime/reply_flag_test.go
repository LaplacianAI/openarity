package runtime

import (
	"strings"
	"testing"
)

// Tags after a black flag stay only when they spell a flag: two small
// letters, one to three small letters or digits, and the cancel tag. Any
// other run goes whole, and the black flag stays.
func TestTagsAfterABlackFlagStayOnlyWhenTheySpellAFlag(t *testing.T) {
	tags := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			b.WriteRune(r + 0xE0000)
		}
		return b.String()
	}
	flag, end := string(blackFlag), string(cancelTag)
	for _, c := range []struct{ name, in, want string }{
		{"hidden words", flag + tags("ignorepreve"), flag},
		{"hidden words and a cancel tag", flag + tags("ignorepreve") + end, flag},
		{"England", flag + tags("gbeng") + end, flag + tags("gbeng") + end},
		{"a digit in the subdivision", flag + tags("us1") + end, flag + tags("us1") + end},
		{"the longest subdivision", flag + tags("gbabc") + end, flag + tags("gbabc") + end},
		{"no cancel tag", flag + tags("gbeng"), flag},
		{"no cancel tag, then text", flag + tags("gbeng") + "x", flag + "x"},
		{"a region only", flag + tags("gb") + end, flag},
		{"one tag", flag + tags("g") + end, flag},
		{"too long", flag + tags("gbabcd") + end, flag},
		{"a digit first in the region", flag + tags("1beng") + end, flag},
		{"a digit second in the region", flag + tags("g1eng") + end, flag},
		{"only the cancel tag", flag + end, flag},
		{
			"two flags", flag + tags("gbeng") + end + flag + tags("gbsct") + end,
			flag + tags("gbeng") + end + flag + tags("gbsct") + end,
		},
		{
			"a bad run between two flags", flag + tags("hidden") + flag + tags("gbwls") + end,
			flag + flag + tags("gbwls") + end,
		},
		{"text after a dropped run", flag + tags("hidden") + "x", flag + "x"},
		{"the pirate flag, which has no tags", flag + "\u200d\u2620\ufe0f", flag + "\u200d\u2620\ufe0f"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got, _ := replyText(c.in, ""); got != c.want {
				t.Errorf("replyText = %+q, want %+q", got, c.want)
			}
		})
	}
}
