package act

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/screen"
)

// What an agent is about to do is said in words, with the name of what its number is.
func TestWhatIsToComeIsSaidInWords(t *testing.T) {
	t.Parallel()
	list := screen.New([]screen.Item{
		{Kind: screen.Window, Name: "Inbox", Parent: -1, Enabled: true, W: 500, H: 500},
		{Kind: screen.Row, Parent: 0, Enabled: true, W: 90, H: 20},
		{Kind: screen.Text, Value: "Dana Kim", Parent: 1, Enabled: true, W: 90, H: 20},
		{Kind: screen.Text, Value: "Lunch?", Parent: 1, Enabled: true, W: 90, H: 20},
		{Kind: screen.Button, Name: "Reply", Parent: 0, Enabled: true, W: 90, H: 20},
	}).List()
	for line, want := range map[string]string{
		`press 2`: "Presses “Reply”", `press "Send"`: "Presses “Send”", `press 9`: "", `open 1`: "Opens “Dana Kim”", `open "Mail"`: "Opens “Mail”",
		`type "Message" "Friday works."`: "Writes “Friday works.”", `add "Notes" "milk"`: "Writes “milk”", `enter 2`: "Presses return",
		`menu "File > New"`: "Chooses “File > New”", `key "cmd+n"`: "Presses “cmd+n”", `scroll down`: "Scrolls",
		`web "https://www.example.com/a?b=c"`: "Opens example.com", `web "example.com/a"`: "Opens example.com", `look`: "", `say "Done."`: "", "I'll do that": "",
	} {
		if got := Soon(list, line); got != want {
			t.Errorf("%s is %q, want %q; the list is\n%s", line, got, want, list.Text)
		}
	}
}
