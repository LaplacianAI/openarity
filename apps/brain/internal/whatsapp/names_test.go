package whatsapp

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"go.mau.fi/whatsmeow/types"

	"github.com/LaplacianAI/openarity/apps/brain/internal/gateway"
	"github.com/LaplacianAI/openarity/apps/brain/internal/mention"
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
	before := slices.Clone(ms)
	got := nameMentions(t.Context(), dir, ms, slog.New(slog.NewTextHandler(&log, nil)))
	if !slices.Equal(ms, before) {
		t.Errorf("the mentions given were changed: %+v; want them left as they were", ms)
	}
	return got, log.String()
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
	if strings.Count(log, "could not be named") != 1 || !strings.Contains(log, "lookups_failed=4") {
		t.Errorf("log %q; want the failures said once, counted", log)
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

// The account itself, which Map named "you", is not looked up, and no more
// mentions are looked up than a message keeps.
func TestTheAccountAndMentionsPastTheCapAreNotLookedUp(t *testing.T) {
	asked := &countingPeople{}
	us := gateway.Mention{SenderRef: dharshiniLID.String(), Token: "@55293492875486", IsUs: true, DisplayName: "you"}
	if got, _ := named(t, asked, us); got[0].DisplayName != "you" || asked.n != 0 {
		t.Errorf("%+v after %d lookups; want it left as you, none looked up", got[0], asked.n)
	}

	var many []gateway.Mention
	for i := range mention.KeptMax + 10 {
		many = append(many, mentionOf(types.NewJID(fmt.Sprint(10000+i), types.HiddenUserServer)))
	}
	asked.n = 0
	named(t, asked, many...)
	if want := mention.KeptMax * 2; asked.n != want {
		t.Errorf("%d lookups; want %d, two for each mention a message keeps", asked.n, want)
	}
}

// countingPeople counts the lookups made of it, and knows nobody.
type countingPeople struct{ n int }

func (c *countingPeople) GetContact(context.Context, types.JID) (types.ContactInfo, error) {
	c.n++
	return types.ContactInfo{}, nil
}

func (c *countingPeople) GetPNForLID(context.Context, types.JID) (types.JID, error) {
	c.n++
	return types.JID{}, nil
}

func (c *countingPeople) GetLIDForPN(context.Context, types.JID) (types.JID, error) {
	c.n++
	return types.JID{}, nil
}
