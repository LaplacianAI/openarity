package main

import "testing"

// The chats a run's chart reaches as a picture are the ones that show it:
// Slack, Telegram and WhatsApp. custom's endpoint is the team's own, which
// asked for no picture, so it has the chart's words alone.
func TestPicturesGoToTheChatsThatShowThem(t *testing.T) {
	reg, err := newRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for provider, want := range map[string]bool{"slack": true, "telegram": true, "whatsapp": true, "custom": false} {
		if got := reg.Pictures(provider); got != want {
			t.Errorf("Pictures(%q) = %v, want %v", provider, got, want)
		}
	}
}
