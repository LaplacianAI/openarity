package whatsapp

import (
	"reflect"
	"testing"
	"time"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// WhatsApp draws no surface yet: a step that shows one is sent as its text,
// exactly as one that does not.
func TestASurfaceIsSentAsItsText(t *testing.T) {
	t.Parallel()

	words := gateway.Outbound{
		ID: "run-1:7", Session: gateway.Session{Ref: "919876543210@s.whatsapp.net", Kind: gateway.SessionDirect},
		Kind: "event", Text: "Pause Digest?\n1. Yes\n2. No\nReply with a number.",
	}
	shown := words
	shown.Surface = &gateway.Shown{Message: []byte(`{"version":"1.0"}`)}
	want, err := replier(t).Reply(gateway.Channel{}, words, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := replier(t).Reply(gateway.Channel{}, shown, nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a shown surface was sent as %+v, want its text: %+v", got, want)
	}
}
