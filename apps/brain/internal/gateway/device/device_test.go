package device

import (
	"testing"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway/providertest"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

// The registry is what the rest of the brain asks, so what the app is must
// be true there and not only on its type.
func TestTheAppIsReadLiveAndCalledByName(t *testing.T) {
	t.Parallel()

	reg, err := gateway.NewRegistry(New())
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if !reg.ReadLive(db.DeviceProvider) || !reg.CalledByWord(db.DeviceProvider) {
		t.Errorf("read live %v, called by word %v; want both", reg.ReadLive(db.DeviceProvider), reg.CalledByWord(db.DeviceProvider))
	}
	if _, posts := reg.Replier(db.DeviceProvider); posts || reg.HoldsConnection(db.DeviceProvider) {
		t.Error("the app has a way of its own to post or to be reached")
	}
}

// It declares no route, so nothing should call these; should one be mounted
// one day, it must let nobody in.
func TestNothingReachesTheAppByWebhook(t *testing.T) {
	t.Parallel()

	p := New()
	if err := p.Verify(gateway.WebhookRequest{}, gateway.Credentials{}); err == nil {
		t.Error("Verify let a webhook in")
	}
	if got, err := p.Parse(gateway.WebhookRequest{Body: []byte(`{"text":"hi"}`)}, nil); err == nil || len(got.Messages) != 0 {
		t.Errorf("Parse = %+v, %v; want nothing and an error", got, err)
	}
}

func TestTheAppsHandoverMeetsTheSuite(t *testing.T) {
	t.Parallel()
	providertest.Handover(t, provider{})
}

// A person has one chat with every agent on the app, so one with a name there
// can take work in it, which on Slack or WhatsApp a direct chat never allows.
func TestAnAgentWithANameOnTheAppCanTakeWorkInAnyOfItsChats(t *testing.T) {
	t.Parallel()

	for _, kind := range []gateway.SessionKind{gateway.SessionDirect, gateway.SessionGroup} {
		if ok, why := (provider{}).CanHandTo(kind, &gateway.HandoverBot{Trigger: "Coder"}); !ok {
			t.Errorf("in a %s chat: refused, %q", kind, why)
		}
		if ok, why := (provider{}).CanHandTo(kind, nil); ok || why == "" {
			t.Errorf("in a %s chat, with no name there: %v, %q; want refused, and why", kind, ok, why)
		}
	}
}
