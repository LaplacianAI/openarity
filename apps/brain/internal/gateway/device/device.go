// Package device is the team's app: one channel for the computers its people
// linked, each with a key of its own. What is said on one arrives on
// /device/say (internal/api/device) and is answered there as it is written,
// so this adapter takes no webhook, keeps no secret and posts nothing. Its
// bots are the names people say.
package device

import (
	"errors"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/store/db"
)

type provider struct{}

var (
	_ gateway.Live     = provider{}
	_ gateway.Worded   = provider{}
	_ gateway.Handover = provider{}
)

func New() gateway.Provider { return provider{} }

func (provider) Name() string            { return db.DeviceProvider }
func (provider) Routes() []gateway.Route { return nil }
func (provider) Keys() []string          { return nil }
func (provider) ReadLive()               {}
func (provider) CalledByWord()           {}

var errNoWebhook = errors.New("device: what is said arrives on /device/say, never by webhook")

func (provider) Verify(gateway.WebhookRequest, gateway.Credentials) error { return errNoWebhook }

func (provider) Parse(gateway.WebhookRequest, gateway.Credentials) (gateway.Result, error) {
	return gateway.Result{}, errNoWebhook
}

// CanHandTo is the app's rule: whoever has a name on the channel can answer
// in any of its chats, direct ones too, since a person's one chat is with all
// of them. One with no name could not be called back.
func (provider) CanHandTo(_ gateway.SessionKind, bot *gateway.HandoverBot) (bool, string) {
	if bot == nil {
		return false, "it has no name on the team's app"
	}
	return true, ""
}

// Mention is the plain name: the app has none of its own to draw.
func (provider) Mention(m gateway.OutMention) string { return m.Plain() }
