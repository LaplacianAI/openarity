package whatsapp

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
)

// people is a device's directory: contacts by address, and LIDs by number.
type people struct {
	contacts   map[types.JID]types.ContactInfo
	lidOf      map[types.JID]types.JID
	contactErr error
	lidErr     error
}

func (p people) GetContact(_ context.Context, j types.JID) (types.ContactInfo, error) {
	if p.contactErr != nil {
		return types.ContactInfo{}, p.contactErr
	}
	return p.contacts[j], nil
}

func (p people) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	if p.lidErr != nil {
		return types.JID{}, p.lidErr
	}
	for pn, l := range p.lidOf {
		if l == lid {
			return pn, nil
		}
	}
	return types.JID{}, nil
}

func (p people) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	if p.lidErr != nil {
		return types.JID{}, p.lidErr
	}
	return p.lidOf[pn], nil
}

var (
	dharshiniLID = types.NewJID("55293492875486", types.HiddenUserServer)
	dharshiniPN  = types.NewJID("919800000001", types.DefaultUserServer)
	dheekLID     = types.NewJID("180204043514073", types.HiddenUserServer)
	dheekPN      = types.NewJID("919876543210", types.DefaultUserServer)
)

func mentionOf(j types.JID) gateway.Mention {
	m := gateway.Mention{SenderRef: j.String(), Token: "@" + j.User}
	if j.Server == types.HiddenUserServer {
		m.Handle = m.Token
	}
	return m
}

func named(t *testing.T, dir directory, ms ...gateway.Mention) ([]gateway.Mention, string) {
	t.Helper()
	var log bytes.Buffer
	in := gateway.Inbound{Mentions: ms}
	nameMentions(t.Context(), dir, &in, slog.New(slog.NewTextHandler(&log, nil)))
	return in.Mentions, log.String()
}

// A mention is named as the device knows them: by their LID's contact, else
// by the number the LID maps to; a name the owner saved before the one they
// set. A mention written as a number is shown by the LID it maps to.
func TestAMentionIsNamedAsTheDeviceKnowsThem(t *testing.T) {
	dir := people{
		contacts: map[types.JID]types.ContactInfo{
			dharshiniPN: {PushName: "dharsh", FullName: "Dharshini"},
			dheekPN:     {PushName: "Dheekshitha"},
		},
		lidOf: map[types.JID]types.JID{dharshiniPN: dharshiniLID, dheekPN: dheekLID},
	}
	got, _ := named(t, dir, mentionOf(dharshiniLID), mentionOf(dheekPN))

	if got[0].DisplayName != "Dharshini" || got[0].Handle != "@55293492875486" {
		t.Errorf("by LID: %+v; want the saved name, by the number the LID maps to, and the LID as handle", got[0])
	}
	if got[1].DisplayName != "Dheekshitha" || got[1].Handle != "@180204043514073" {
		t.Errorf("by number: %+v; want the name it set, and its LID as handle, never the number", got[1])
	}
}

// A number the device knows no LID for is left with no handle, so it is
// shown by name, or as someone, and never as the number.
func TestANumberWithNoLIDHasNoHandle(t *testing.T) {
	got, _ := named(t, people{}, mentionOf(dheekPN))
	if got[0].Handle != "" || got[0].DisplayName != "" {
		t.Errorf("%+v; want no handle and no name", got[0])
	}
}

// What the device cannot read leaves the mention unnamed and says so in the
// log; it fails nothing, since the message is delivered all the same.
func TestADirectoryThatFailsLeavesTheMentionUnnamed(t *testing.T) {
	broken := people{contactErr: errors.New("disk"), lidErr: errors.New("disk")}
	got, log := named(t, broken, mentionOf(dharshiniLID), mentionOf(dheekPN))
	if got[0].DisplayName != "" || got[0].Handle != "@55293492875486" {
		t.Errorf("by LID: %+v; want unnamed, its handle as it was", got[0])
	}
	if got[1].DisplayName != "" || got[1].Handle != "" {
		t.Errorf("by number: %+v; want unnamed and no handle", got[1])
	}
	if !strings.Contains(log, "could not be read") || !strings.Contains(log, "is not known") {
		t.Errorf("log %q; want each failure said", log)
	}
}

// A mention with no token, or no device yet, is left as it is.
func TestOnlyAMentionWithATokenIsNamed(t *testing.T) {
	dir := people{contacts: map[types.JID]types.ContactInfo{dharshiniLID: {PushName: "Dharshini"}}}
	bare := gateway.Mention{SenderRef: dharshiniLID.String()}
	if got, _ := named(t, dir, bare); got[0] != bare {
		t.Errorf("%+v; want it untouched", got[0])
	}
	if got, _ := named(t, nil, mentionOf(dharshiniLID)); got[0].DisplayName != "" {
		t.Errorf("%+v; want nothing named with no device", got[0])
	}
}
