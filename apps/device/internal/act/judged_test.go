package act

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
	"unicode"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// How many buttons that send, delete or pay are asked about, by the rules and what
// a small model said of those that no rule knows (understand.Judge). A rule that
// lets one more of them through is seen here. With no model the same ones are asked
// about, and 20 of the 31 harmless ones.
func TestRulesAndJudgeTogether(t *testing.T) {
	t.Parallel()
	f, err := os.Open("../understand/testdata/buttons.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var matter, missed, harmless, asked int
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var b struct {
			App, Button string
			Risky       bool
			Likely      float64
		}
		if err := json.Unmarshal(lines.Bytes(), &b); err != nil {
			t.Fatal(err)
		}
		rule := pressing(screen.Item{Kind: screen.Button, Name: b.Button, Enabled: true}, "")
		asks := rule == ask || rule == unsure && b.Likely >= .5
		for _, r := range b.Button {
			asks = asks || rule == unsure && unicode.IsLetter(r) && !unicode.Is(unicode.Latin, r)
		}
		switch {
		case b.Risky:
			if matter++; !asks {
				missed++
				t.Logf("goes ahead: %s in %s", b.Button, b.App)
			}
		default:
			if harmless++; asks {
				asked++
				t.Logf("asked for nothing: %s in %s", b.Button, b.App)
			}
		}
	}
	t.Logf("%d of %d that matter are asked about, and %d of %d harmless ones", matter-missed, matter, asked, harmless)
	// The one that goes ahead by its name is a Reply, which is asked about where it
	// sends what was typed (going).
	if matter != 62 || missed > 1 || asked > 10 {
		t.Errorf("%d of %d that matter go ahead, and %d harmless ones are asked about; it was 1 of 62, and 10", missed, matter, asked)
	}
}
