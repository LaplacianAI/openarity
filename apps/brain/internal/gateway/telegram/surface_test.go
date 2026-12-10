package telegram_test

import (
	"reflect"
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// Telegram draws no surface yet: a step that shows one is sent as its text,
// exactly as one that does not.
func TestASurfaceIsSentAsItsText(t *testing.T) {
	t.Parallel()

	words := outbound("4242", "Pause Digest?\n1. Yes\n2. No\nReply with a number.")
	words.Kind, words.InReplyTo = "event", ""
	shown := words
	shown.Surface = &gateway.Shown{Message: []byte(`{"version":"1.0"}`)}
	want, err := replier().Reply(gateway.Channel{}, words, creds(), receivedAt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := replier().Reply(gateway.Channel{}, shown, creds(), receivedAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || !reflect.DeepEqual(got[0].Body, want[0].Body) {
		t.Errorf("a shown surface was sent as %s, want its text: %s", got[0].Body, want[0].Body)
	}
}
