package screen

import (
	"slices"
	"strings"

	"github.com/LaplacianAI/openarity/apps/device/internal/words"
)

// byName is the ways something may go by a name, the surest first: it is the
// whole of it, it starts with it, or it holds it. Only whole words count, so
// that OK is not in "Book flight". Where a script leaves no space between
// words, that is the whole name: 削除 is not in 削除しない, "do not delete".
func byName(name string) []func(label string) bool {
	want, of := plain(name), words.Of(name)
	ways := []func(string) bool{func(l string) bool { return want != "" && plain(l) == want }}
	if raw := words.Fold(name); want == "" && raw != "" { // "…" and the like are names too
		ways[0] = func(l string) bool { return words.Fold(l) == raw }
	}
	if len(of) == 0 {
		return ways
	}
	return append(ways,
		func(l string) bool {
			all := words.Of(l)
			return len(all) >= len(of) && slices.Equal(all[:len(of)], of)
		},
		func(l string) bool {
			all := words.Of(l)
			for i := range len(all) - len(of) + 1 {
				if slices.Equal(all[i:i+len(of)], of) {
					return true
				}
			}
			return false
		},
	)
}

// plain is a name as names are compared: folded, its brackets round, as a list
// shows them, and no signs around it.
func plain(name string) string { return words.Plain(round.Replace(words.Fold(name))) }

// menuName is plain for a menu's command, which may end in dots or be written
// so.
func menuName(name string) string { return strings.TrimSpace(strings.TrimRight(plain(name), ".…")) }
