package trigger

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
)

// Every reason the brain knows is said in words, and one from a newer brain as
// it is.
func TestWhyOneIsPausedIsSaidInWords(t *testing.T) {
	t.Parallel()

	for reason, want := range map[string]string{
		string(client.ByPerson): "by a person", string(client.Failing): "after 5 failed runs in a row",
		string(client.MakerCannotRun): "its maker may no longer run it, or post where it answers",
		string(client.MakerGone):      "its maker left the team", string(client.NoAgent): "it has no agent to run it",
		string(client.DeviceGone): "the device it runs on was signed out", "of_tomorrow": "of_tomorrow",
		"found": "it found what it was looking for",
	} {
		if got := PausedSays(reason, Failed); got != want {
			t.Errorf("%s is said as %q, want %q", reason, got, want)
		}
	}
}
